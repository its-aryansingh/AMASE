package broker

import (
	"context"
	"slices"
	"sort"
	"time"

	"github.com/its-aryansingh/amase/internal/event"
	"github.com/its-aryansingh/amase/internal/runtime"
)

type approval struct {
	pending Pending
	ctx     context.Context
	expires time.Time
	result  chan resolution
}

type resolution struct {
	allow, withdrawn bool
	reason, by       string
}

var (
	timedOut     = resolution{by: "timeout", reason: "approval timed out"}
	brokerClosed = resolution{by: "timeout", reason: "broker closed"}
	withdrawn    = resolution{by: "policy", reason: "withdrawn", withdrawn: true}
)

func (g gate) escalate(ctx context.Context, req runtime.ApprovalRequest, d runtime.Decision) (runtime.Decision, bool) {
	b := g.broker
	p := Pending{
		ID: event.NewID("apr"), Repo: g.binding.Repo, Task: g.binding.Task, Session: req.SessionID,
		Turn: req.Turn, CallID: req.CallID, Tool: req.Tool, Command: req.Command,
		Reason: d.Reason, Rules: slices.Clone(d.Rules), Deadline: b.now().Add(b.timeout),
	}
	a := &approval{pending: p, ctx: ctx, expires: time.Now().Add(b.timeout), result: make(chan resolution, 1)}

	b.mu.Lock()
	if b.closed.Load() {
		b.mu.Unlock()
		d.Verdict, d.DecidedBy, d.Reason = runtime.Deny, brokerClosed.by, brokerClosed.reason
		return d, false
	}
	b.pending[p.ID] = a
	// Publish while holding the lock so Pending, Resolve, and Close can't
	// observe this approval before its request is recorded.
	g.emit(req, event.ApprovalRequested, event.ApprovalRequestedData{
		ApprovalID: p.ID, CallID: event.Clip(p.CallID, 512), Tool: event.Clip(p.Tool, 512),
		Command: event.Clip(p.Command, 4096), Rules: eventRules(p.Rules),
		Reason: event.Clip(p.Reason, 3072), Deadline: p.Deadline,
	})
	b.mu.Unlock()
	if b.notify != nil {
		b.notify(copyPending(p))
	}

	r := b.wait(a)
	d.Verdict, d.DecidedBy, d.Reason = runtime.Deny, r.by, r.reason
	callID := event.Clip(req.CallID, 512)
	if r.withdrawn {
		g.emit(req, event.ApprovalExpired, event.ApprovalExpiredData{ApprovalID: p.ID, CallID: callID, Reason: r.reason})
		return d, true
	}
	if r.allow {
		d.Verdict = runtime.Allow
	}
	g.emit(req, event.ApprovalResolved, event.ApprovalResolvedData{
		ApprovalID: p.ID, CallID: callID, Decision: string(d.Verdict), By: r.by, Reason: event.Clip(r.reason, 4096),
	})
	return d, false
}

func (b *Broker) wait(a *approval) resolution {
	timer := time.NewTimer(time.Until(a.expires))
	defer timer.Stop()
	select {
	case r := <-a.result:
		return r
	case <-a.ctx.Done():
		b.settle(a.pending.ID, withdrawn)
	case <-timer.C:
		b.settle(a.pending.ID, timedOut)
	}
	return <-a.result
}

func (b *Broker) Resolve(id string, allow bool, reason, by string) error {
	if by == "timeout" {
		allow = false
	} else {
		by = "human"
	}
	if !b.settle(id, resolution{allow: allow, reason: reason, by: by}) {
		return ErrUnknownApproval
	}
	return nil
}

func (b *Broker) settle(id string, r resolution) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	a := b.pending[id]
	if a == nil {
		return false
	}
	switch {
	case a.ctx.Err() != nil:
		b.finish(a, withdrawn)
		return r.withdrawn
	case !time.Now().Before(a.expires):
		b.finish(a, timedOut)
		return false
	default:
		b.finish(a, r)
		return true
	}
}

// finish is called with mu held. Only the caller that removes the approval
// can send an outcome, and the buffered channel lets it do so without waiting.
func (b *Broker) finish(a *approval, r resolution) {
	delete(b.pending, a.pending.ID)
	a.result <- r
}

func (b *Broker) Pending() []Pending {
	b.mu.Lock()
	pending := make([]Pending, 0, len(b.pending))
	for _, a := range b.pending {
		pending = append(pending, copyPending(a.pending))
	}
	b.mu.Unlock()
	sort.Slice(pending, func(i, j int) bool {
		if pending[i].Deadline.Equal(pending[j].Deadline) {
			return pending[i].ID < pending[j].ID
		}
		return pending[i].Deadline.Before(pending[j].Deadline)
	})
	return pending
}

func copyPending(p Pending) Pending {
	p.Rules = slices.Clone(p.Rules)
	return p
}

func (b *Broker) Close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closed.Store(true)
	for _, a := range b.pending {
		b.finish(a, brokerClosed)
	}
}
