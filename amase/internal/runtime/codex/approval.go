package codex

import (
	"context"
	"encoding/json"
	"sync/atomic"

	"github.com/its-aryansingh/amase/internal/runtime"
)

type approvalParams struct {
	wireScope
	ItemID     string `json:"itemId"`
	ApprovalID string `json:"approvalId"`

	Command                *string         `json:"command"`
	Kind                   string          `json:"kind"`
	NetworkApprovalContext json.RawMessage `json:"networkApprovalContext"`
	GrantRoot              json.RawMessage `json:"grantRoot"`
}

type approvalAttempt struct{ itemID, approvalID string }

type approvalCall struct {
	frame  frame
	params approvalParams
	tool   string

	ctx      context.Context
	cancel   context.CancelFunc
	resolved atomic.Bool
}

func nonNull(raw json.RawMessage) bool {
	return len(raw) > 0 && string(raw) != "null"
}

func (c *Conn) approve(ctx context.Context, f frame) {
	var tool string
	switch f.Method {
	case "item/commandExecution/requestApproval":
		tool = "commandExecution"
	case "item/fileChange/requestApproval":
		tool = "fileChange"
	default:
		_ = c.writer.unsupported(f.ID, f.Method)
		return
	}
	var p approvalParams
	turn := c.active
	if json.Unmarshal(f.Params, &p) != nil || p.ItemID == "" || c.cfg.Gate == nil ||
		turn == nil || p.ThreadID == "" || p.ThreadID != c.ProviderID() || p.TurnID == "" || p.TurnID == c.lastTurnID {
		_ = c.writer.reply(ctx, f.ID, false)
		return
	}
	key := requestKey(f.ID)
	if _, exists := turn.approvals[key]; exists {
		return
	}
	gateCtx, cancel := context.WithCancel(turn.ctx)
	call := &approvalCall{frame: f, params: p, tool: tool, ctx: gateCtx, cancel: cancel}
	turn.approvals[key] = call
	if turn.id == "" {
		turn.beforeAck = append(turn.beforeAck, func() { c.dispatchApproval(turn, call) })
		return
	}
	c.dispatchApproval(turn, call)
}

func (c *Conn) dispatchApproval(turn *turnState, call *approvalCall) {
	if call.resolved.Load() {
		return
	}
	p := call.params
	if c.active != turn || p.TurnID != turn.id {
		call.cancel()
		_ = c.writer.reply(call.ctx, call.frame.ID, false)
		return
	}
	if p.ApprovalID != "" {
		attempt := approvalAttempt{p.ItemID, p.ApprovalID}
		if _, duplicate := turn.attempts[attempt]; duplicate {
			call.cancel()
			_ = c.writer.reply(call.ctx, call.frame.ID, false)
			return
		}
		turn.attempts[attempt] = struct{}{}
	}
	req := c.approvalRequest(turn, call)
	c.decisions.Add(1)
	go func() {
		defer c.decisions.Done()
		defer call.cancel()
		allow := false
		if call.ctx.Err() == nil {
			allow = c.cfg.Gate.Decide(call.ctx, req).Verdict == runtime.Allow
		}
		_ = c.writer.replyPending(call.ctx, call.frame.ID, allow, &call.resolved)
	}()
}

func (c *Conn) approvalRequest(turn *turnState, call *approvalCall) runtime.ApprovalRequest {
	p, tool := call.params, call.tool
	req := runtime.ApprovalRequest{
		SessionID: c.ID(), CallID: p.ItemID, Turn: turn.number,
		Source: runtime.SourceCodexRPC, Tool: tool, Input: call.frame.Params,
	}
	cached := turn.items[p.ItemID]
	switch tool {
	case "commandExecution":
		var rendered string
		if p.Command != nil {
			rendered = *p.Command
		} else if cached.Type == tool {
			rendered = cached.Command
		}
		var parsed bool
		req.Command, parsed = approvalCommand(rendered)
		if p.Kind == "writeStdin" {
			req.Tool = "commandExecution.writeStdin"
		} else if nonNull(p.NetworkApprovalContext) {
			req.Tool = "commandExecution.network"
		} else if !parsed {
			req.Tool = "commandExecution.unparsed"
		}
	case "fileChange":
		if cached.Type == tool {
			for _, change := range cached.Changes {
				if change.Path != "" {
					req.Paths = append(req.Paths, change.Path)
				}
				if change.Kind.MovePath != "" {
					req.Paths = append(req.Paths, change.Kind.MovePath)
				}
			}
		}
		if nonNull(p.GrantRoot) {
			req.Tool = "fileChange.grantRoot"
		}
	}
	return req
}

func (c *Conn) resolveApproval(raw json.RawMessage) {
	var p struct {
		ThreadID  string          `json:"threadId"`
		RequestID json.RawMessage `json:"requestId"`
	}
	if c.active == nil || json.Unmarshal(raw, &p) != nil || p.ThreadID != c.ProviderID() {
		return
	}
	if call := c.active.approvals[requestKey(p.RequestID)]; call != nil {
		call.resolved.Store(true)
		call.cancel()
	}
}

func requestKey(id json.RawMessage) string {
	var decoded string
	if len(id) > 0 && id[0] == '"' && json.Unmarshal(id, &decoded) == nil {
		return "s:" + decoded
	}
	return string(id)
}
