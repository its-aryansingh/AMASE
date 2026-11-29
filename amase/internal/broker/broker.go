// Package broker evaluates adapter approval requests and settles escalations.
package broker

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/its-aryansingh/amase/internal/event"
	"github.com/its-aryansingh/amase/internal/hooks"
	"github.com/its-aryansingh/amase/internal/policy"
	"github.com/its-aryansingh/amase/internal/runtime"
)

type Recorder interface {
	Emit(e event.Envelope) bool
	Receipt(v any) bool
}

type Options struct {
	Engine   hooks.Engine
	Recorder Recorder
	Receipts *hooks.ReceiptSet
	Timeout  time.Duration
	Notify   func(Pending) // called once per escalation; must not block
	Now      func() time.Time
}

type Binding struct {
	Repo, Task string
	Workspace  policy.Workspace
	Hooked     bool
}

type Pending struct {
	ID, Repo, Task, Session, CallID, Tool, Command, Reason string
	Turn                                                   int
	Rules                                                  []string
	Deadline                                               time.Time
}

var ErrUnknownApproval = errors.New("broker: approval is no longer pending")

type Broker struct {
	engine   hooks.Engine
	recorder Recorder
	receipts *hooks.ReceiptSet
	timeout  time.Duration
	notify   func(Pending)
	now      func() time.Time

	mu      sync.Mutex
	pending map[string]*approval
	closed  atomic.Bool
}

func New(o Options) (*Broker, error) {
	if o.Engine == nil {
		return nil, errors.New("broker: an engine is required")
	}
	if o.Timeout < 0 {
		return nil, errors.New("broker: approval timeout cannot be negative")
	}
	if o.Timeout == 0 {
		o.Timeout = 10 * time.Minute
	}
	if o.Receipts == nil {
		o.Receipts = hooks.NewReceiptSet()
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	return &Broker{
		engine: o.Engine, recorder: o.Recorder, receipts: o.Receipts,
		timeout: o.Timeout, notify: o.Notify, now: o.Now, pending: make(map[string]*approval),
	}, nil
}

type gate struct {
	broker  *Broker
	binding Binding
}

func (b *Broker) Gate(bd Binding) runtime.Gate {
	return gate{broker: b, binding: bd}
}

// ForgetSession releases receipt deduplication state after the adapter drains.
func (b *Broker) ForgetSession(session string) {
	b.receipts.Forget(session)
}

func (g gate) Decide(ctx context.Context, req runtime.ApprovalRequest) runtime.Decision {
	b := g.broker
	started := time.Now()
	d, action := b.engine.Evaluate(req, g.binding.Workspace)
	if d.DecidedBy == "" {
		d.DecidedBy = "policy"
	}
	switch d.Verdict {
	case runtime.Allow, runtime.Escalate:
		if outsideCwd(req.Input, g.binding.Workspace.Root) {
			d.Verdict = runtime.Escalate
			d.Reason = "the command runs outside the task worktree"
		}
	case runtime.Deny:
	default:
		d.Verdict, d.Reason = runtime.Deny, "the policy returned an unknown verdict"
	}
	if b.closed.Load() {
		d.Verdict, d.DecidedBy, d.Reason = runtime.Deny, "timeout", "broker closed"
	}
	g.emit(req, event.PolicyDecided, event.PolicyDecidedData{
		CallID: event.Clip(req.CallID, 512), Verdict: string(d.Verdict),
		Rules: eventRules(d.Rules), Reason: event.Clip(d.Reason, 3072),
		Fingerprint: event.Clip(d.Fingerprint, 256), Source: event.Clip(req.Source, 256),
		DecidedInNs: time.Since(started).Nanoseconds(),
	})
	if d.Verdict == runtime.Escalate {
		var withdrawn bool
		d, withdrawn = g.escalate(ctx, req, d)
		if withdrawn {
			return d
		}
	}
	if b.recorder != nil && (req.CallID == "" || b.receipts.First(req.SessionID, req.CallID)) {
		b.recorder.Receipt(policy.NewReceipt(req, d, action))
	}
	return d
}

func outsideCwd(input json.RawMessage, root string) bool {
	var value struct {
		Cwd *string `json:"cwd"`
	}
	if len(input) == 0 || json.Unmarshal(input, &value) != nil || value.Cwd == nil {
		return false
	}
	// The adapter supplies the working directory. A relative path has no verified
	// base; for paths lexically inside root, walk only the relative components
	// with os.Lstat so symlinks and junctions escalate without re-walking root's
	// ancestors.
	cwd := *value.Cwd
	if !filepath.IsAbs(root) || !filepath.IsAbs(cwd) {
		return true
	}
	cleanRoot := filepath.Clean(root)
	rel, err := filepath.Rel(cleanRoot, cwd)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return true
	}
	return hasLinkComponent(cleanRoot, rel)
}

func hasLinkComponent(root, rel string) bool {
	if rel == "" || rel == "." {
		return false
	}
	cur := root
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		if part == "" || part == "." {
			continue
		}
		cur = filepath.Join(cur, part)
		fi, err := os.Lstat(cur)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return false
			}
			return true
		}
		if fi.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 {
			return true
		}
	}
	return false
}

func (g gate) emit(req runtime.ApprovalRequest, kind event.Type, data any) {
	if g.broker.recorder == nil {
		return
	}
	e, err := event.New(kind, data)
	if err == nil {
		g.broker.recorder.Emit(e.With(g.binding.Repo, g.binding.Task, req.SessionID, req.Turn))
	}
}

// Leave room for JSON escaping even when an engine returns unusually long rules.
func eventRules(rules []string) []string {
	if len(rules) == 0 {
		return nil
	}
	const maxRules = 32
	rules = rules[:min(len(rules), maxRules)]
	for _, rule := range rules {
		if len(rule) > 64 {
			clipped := make([]string, len(rules))
			for i, r := range rules {
				clipped[i] = event.Clip(r, 64)
			}
			return clipped
		}
	}
	return rules
}
