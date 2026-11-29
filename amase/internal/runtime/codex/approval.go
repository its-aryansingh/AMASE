package codex

import (
	"context"
	"encoding/json"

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
	if json.Unmarshal(f.Params, &p) != nil || p.ItemID == "" || !c.matchesTurn(p.wireScope) || c.cfg.Gate == nil {
		_ = c.writer.reply(ctx, f.ID, false)
		return
	}
	turn := c.active
	req := runtime.ApprovalRequest{
		SessionID: c.ID(), CallID: p.ItemID, Turn: turn.number,
		Source: runtime.SourceCodexRPC, Tool: tool, Input: f.Params,
	}
	cached := turn.items[p.ItemID]
	switch tool {
	case "commandExecution":
		if p.ApprovalID != "" {
			req.CallID += ":" + p.ApprovalID
		}
		if p.Command != nil {
			req.Command = *p.Command
		} else if cached.Type == tool {
			req.Command = cached.Command
		}
		if p.Kind == "writeStdin" {
			req.Tool = "commandExecution.writeStdin"
		} else if nonNull(p.NetworkApprovalContext) {
			req.Tool = "commandExecution.network"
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
	c.decisions.Add(1)
	go func() {
		defer c.decisions.Done()
		allow := false
		if turn.ctx.Err() == nil {
			allow = c.cfg.Gate.Decide(turn.ctx, req).Verdict == runtime.Allow
		}
		_ = c.writer.reply(turn.ctx, f.ID, allow)
	}()
}
