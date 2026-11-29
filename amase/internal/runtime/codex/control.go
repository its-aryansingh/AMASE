package codex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime/debug"

	"github.com/its-aryansingh/amase/internal/runtime"
)

const (
	approvalPolicy = "untrusted"
	requestSandbox = "workspace-write"
	resultSandbox  = "workspaceWrite"
)

type clientInfo struct {
	Name    string `json:"name"`
	Title   string `json:"title"`
	Version string `json:"version"`
}

func version() string {
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return "0.1.0-dev"
}

type threadStartParams struct {
	Cwd            string `json:"cwd"`
	ApprovalPolicy string `json:"approvalPolicy"`
	Sandbox        string `json:"sandbox"`
	Ephemeral      bool   `json:"ephemeral"`
	Model          string `json:"model,omitempty"`
}

type threadStartResult struct {
	Thread struct {
		ID string `json:"id"`
	} `json:"thread"`
	Model          string `json:"model"`
	ApprovalPolicy string `json:"approvalPolicy"`
	Sandbox        struct {
		Type string `json:"type"`
	} `json:"sandbox"`
}

type threadInfo struct {
	id    string
	model string
}

func (c *Conn) initialize(op operation) {
	if c.initializing {
		op.finish(errors.New("codex: initialization already attempted"))
		return
	}
	c.initializing = true
	params := struct {
		ClientInfo clientInfo `json:"clientInfo"`
	}{ClientInfo: clientInfo{Name: "amase", Title: "AMASE", Version: version()}}
	if err := c.request("initialize", params, func(raw json.RawMessage, err error) {
		switch {
		case err != nil:
			op.finish(err)
		case len(raw) == 0 || raw[0] != '{':
			op.finish(errors.New("codex: initialize: expected a result object"))
		case op.ctx.Err() != nil:
			op.finish(op.ctx.Err())
		default:
			c.startThread(op)
		}
	}); err != nil {
		op.finish(err)
	}
}

func (c *Conn) startThread(op operation) {
	if err := c.writer.request(0, "initialized", nil); err != nil {
		op.finish(err)
		return
	}
	params := threadStartParams{
		Cwd: c.cfg.Workdir, ApprovalPolicy: approvalPolicy, Sandbox: requestSandbox,
		Ephemeral: true, Model: c.cfg.Model,
	}
	if err := c.request("thread/start", params, func(raw json.RawMessage, err error) {
		if err == nil {
			err = c.setThread(raw)
		}
		op.finish(err)
	}); err != nil {
		op.finish(err)
	}
}

func (c *Conn) setThread(raw json.RawMessage) error {
	var result threadStartResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return errors.New("codex: thread/start: invalid result")
	}
	if result.ApprovalPolicy != approvalPolicy || result.Sandbox.Type != resultSandbox {
		return fmt.Errorf("codex: thread/start: expected approvalPolicy %q and sandbox %q", approvalPolicy, resultSandbox)
	}
	if result.Thread.ID == "" {
		return errors.New("codex: thread/start: missing thread id")
	}
	model := result.Model
	if model == "" {
		model = c.cfg.Model
	}
	c.provider.Store(&threadInfo{id: result.Thread.ID, model: model})
	return nil
}

type turnStartParams struct {
	ThreadID string      `json:"threadId"`
	Input    []textInput `json:"input"`
	Effort   string      `json:"effort"`
	Model    string      `json:"model,omitempty"`
}

type textInput struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type turnState struct {
	number     int
	id         string
	baseline   tokenTotal
	items      map[string]item
	ctx        context.Context
	cancel     context.CancelFunc
	interrupts []operation
	beforeAck  []func()
	approvals  map[string]*approvalCall
	attempts   map[approvalAttempt]struct{}
}

func (c *Conn) startTurn(ctx context.Context, op operation) {
	if c.active != nil {
		op.finish(ErrTurnInProgress)
		return
	}
	if c.ProviderID() == "" {
		op.finish(errors.New("codex: thread is not initialized"))
		return
	}
	c.nextTurn++
	turnCtx, cancel := context.WithCancel(ctx)
	turn := &turnState{
		number: c.nextTurn, baseline: c.total, items: make(map[string]item), ctx: turnCtx, cancel: cancel,
		approvals: make(map[string]*approvalCall), attempts: make(map[approvalAttempt]struct{}),
	}
	c.active = turn
	c.emit(ctx, runtime.Event{Kind: runtime.TurnStarted, Turn: turn.number, Text: op.prompt})
	if err := op.ctx.Err(); err != nil {
		c.failTurn(ctx, err.Error())
		op.finish(err)
		return
	}
	params := turnStartParams{
		ThreadID: c.ProviderID(), Input: []textInput{{Type: "text", Text: op.prompt}},
		Effort: c.cfg.Effort, Model: c.cfg.Model,
	}
	if err := c.request("turn/start", params, func(raw json.RawMessage, err error) {
		c.turnStarted(ctx, turn, raw, err)
	}); err != nil {
		c.failTurn(ctx, err.Error())
		op.finish(err)
		return
	}
	op.reply <- operationResult{turn: turn.number}
}

func (c *Conn) turnStarted(ctx context.Context, turn *turnState, raw json.RawMessage, err error) {
	if c.active != turn {
		return
	}
	if err != nil {
		c.failTurn(ctx, err.Error())
		return
	}
	var result struct {
		Turn wireTurn `json:"turn"`
	}
	if err := json.Unmarshal(raw, &result); err != nil || result.Turn.ID == "" || result.Turn.ID == c.lastTurnID {
		c.failTurn(ctx, "codex: turn/start: invalid turn id in result")
		return
	}
	turn.id = result.Turn.ID
	for _, op := range turn.interrupts {
		c.sendInterrupt(op, turn.id)
	}
	turn.interrupts = nil
	beforeAck := turn.beforeAck
	turn.beforeAck = nil
	for _, deferred := range beforeAck {
		deferred()
	}
}

func (c *Conn) interrupt(op operation) {
	switch {
	case c.active == nil:
		op.finish(nil)
	case c.active.id == "":
		c.active.interrupts = append(c.active.interrupts, op)
	default:
		c.sendInterrupt(op, c.active.id)
	}
}

func (c *Conn) sendInterrupt(op operation, turnID string) {
	if err := op.ctx.Err(); err != nil {
		op.finish(err)
		return
	}
	params := wireScope{ThreadID: c.ProviderID(), TurnID: turnID}
	if err := c.request("turn/interrupt", params, func(_ json.RawMessage, err error) {
		op.finish(err)
	}); err != nil {
		op.finish(err)
	}
}

func (c *Conn) failTurn(ctx context.Context, why string) {
	c.active.cancel()
	c.emit(ctx, runtime.Event{Kind: runtime.SessionError, Turn: c.active.number, IsError: true, Text: why})
	c.finishTurn(ctx, runtime.Event{Status: runtime.StatusError, IsError: true, Text: why})
}

func (c *Conn) finishTurn(ctx context.Context, ev runtime.Event) {
	turn := c.active
	turn.cancel()
	for _, op := range turn.interrupts {
		op.finish(nil)
	}
	if turn.id != "" {
		c.lastTurnID = turn.id
	}
	c.active = nil
	for _, deferred := range turn.beforeAck {
		deferred()
	}
	turn.beforeAck = nil
	ev.Kind = runtime.TurnCompleted
	ev.Turn = turn.number
	c.emit(ctx, ev)
}
