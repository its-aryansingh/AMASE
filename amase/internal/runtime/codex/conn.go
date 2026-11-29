// Package codex drives Codex app-server over its stdio protocol.
// It deduplicates provider approval attempts per item and uses the item ID
// for runtime events and broker calls, yielding one durable receipt per item.
package codex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"sync"
	"sync/atomic"

	"github.com/its-aryansingh/amase/internal/event"
	"github.com/its-aryansingh/amase/internal/runtime"
)

var (
	// ErrClosed means the app-server stream ended.
	ErrClosed = errors.New("codex: session closed")
	// ErrTurnInProgress means the previous turn is still running.
	ErrTurnInProgress = errors.New("codex: a turn is already running")
)

// Config supplies the workdir, optional model and effort, and approval gate.
// A nil gate declines all approvals. SessionID and EventBuffer default to a
// new AMASE session ID and 256 events, respectively.
type Config struct {
	SessionID   string
	Workdir     string
	Model       string
	Effort      string
	Gate        runtime.Gate
	EventBuffer int
	Logger      *slog.Logger
}

// Conn is a single app-server connection. The caller owns the transport and
// must close it to unblock I/O on cancellation. Run owns the turn state and
// event stream. Gate calls run independently so human approvals can wait.
type Conn struct {
	cfg      Config
	reader   io.Reader
	writer   writer
	events   chan runtime.Event
	done     chan struct{}
	commands chan operation

	started   atomic.Bool
	malformed atomic.Uint64
	provider  atomic.Pointer[threadInfo]
	decisions sync.WaitGroup

	initializing bool
	nextID       int
	pending      map[int]func(frame)
	nextTurn     int
	active       *turnState
	lastTurnID   string
	total        tokenTotal
}

// NewConn binds app-server's stdout and stdin. Start Run before calling Initialize.
func NewConn(r io.Reader, w io.Writer, cfg Config) *Conn {
	if cfg.SessionID == "" {
		cfg.SessionID = event.NewID("ses")
	}
	if cfg.EventBuffer <= 0 {
		cfg.EventBuffer = 256
	}
	if cfg.Effort == "" {
		cfg.Effort = "low"
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.New(slog.DiscardHandler)
	}
	return &Conn{
		cfg:      cfg,
		reader:   r,
		writer:   writer{w: w, failed: make(chan error, 1)},
		events:   make(chan runtime.Event, cfg.EventBuffer),
		done:     make(chan struct{}),
		commands: make(chan operation),
		pending:  make(map[int]func(frame)),
	}
}

// ID returns the AMASE session ID.
func (c *Conn) ID() string { return c.cfg.SessionID }

// ProviderID returns the thread ID once Initialize succeeds.
func (c *Conn) ProviderID() string {
	if p := c.provider.Load(); p != nil {
		return p.id
	}
	return ""
}

// Events returns the normalized event stream.
func (c *Conn) Events() <-chan runtime.Event { return c.events }

// MalformedLines reports the number of skipped frames.
func (c *Conn) MalformedLines() uint64 { return c.malformed.Load() }

// Initialize performs the handshake and starts a governed ephemeral thread.
func (c *Conn) Initialize(ctx context.Context) error {
	return c.call(ctx, opInitialize, "").err
}

// SendTurn writes the prompt and returns its one-based turn number.
func (c *Conn) SendTurn(ctx context.Context, prompt string) (int, error) {
	result := c.call(ctx, opTurn, prompt)
	return result.turn, result.err
}

// Interrupt requests cancellation of the running turn. It is a no-op when idle.
func (c *Conn) Interrupt(ctx context.Context) error {
	return c.call(ctx, opInterrupt, "").err
}

type operationKind int

const (
	opInitialize operationKind = iota
	opTurn
	opInterrupt
)

type operation struct {
	kind   operationKind
	ctx    context.Context
	prompt string
	reply  chan operationResult
}

type operationResult struct {
	turn int
	err  error
}

func (op operation) finish(err error) { op.reply <- operationResult{err: err} }

func (c *Conn) call(ctx context.Context, kind operationKind, prompt string) operationResult {
	if err := ctx.Err(); err != nil {
		return operationResult{err: err}
	}
	op := operation{kind: kind, ctx: ctx, prompt: prompt, reply: make(chan operationResult, 1)}
	select {
	case c.commands <- op:
	case <-c.done:
		return operationResult{err: ErrClosed}
	case <-ctx.Done():
		return operationResult{err: ctx.Err()}
	}
	select {
	case r := <-op.reply:
		return r
	case <-c.done:
		select {
		case r := <-op.reply:
			return r
		default:
			return operationResult{err: ErrClosed}
		}
	case <-ctx.Done():
		return operationResult{err: ctx.Err()}
	}
}

// Run serves the connection until EOF, cancellation or a write failure. A
// Gate must return when its context ends so Run can close the event stream.
func (c *Conn) Run(ctx context.Context) error {
	if !c.started.CompareAndSwap(false, true) {
		return errors.New("codex: Run called twice")
	}
	workCtx, cancelWork := context.WithCancel(ctx)
	frames := make(chan readResult, 64)
	go readFrames(c.reader, frames, c.done, &c.malformed, c.cfg.Logger)
	err := c.serve(workCtx, frames)
	cancelWork()
	close(c.done)
	if c.active != nil {
		why := "Codex app-server output ended mid-turn"
		if err != nil {
			why += ": " + err.Error()
		}
		c.failTurn(ctx, why)
	}
	c.decisions.Wait()
	close(c.events)
	return err
}

func (c *Conn) serve(ctx context.Context, frames <-chan readResult) error {
	for {
		select {
		case err := <-c.writer.failed:
			return err
		case <-ctx.Done():
			return ctx.Err()
		case op := <-c.commands:
			c.operate(ctx, op)
		case r := <-frames:
			if errors.Is(r.err, io.EOF) {
				return nil
			}
			if r.err != nil {
				return r.err
			}
			c.handle(ctx, r.frame)
		}
	}
}

func (c *Conn) operate(ctx context.Context, op operation) {
	if err := op.ctx.Err(); err != nil {
		op.finish(err)
		return
	}
	switch op.kind {
	case opInitialize:
		c.initialize(op)
	case opTurn:
		c.startTurn(ctx, op)
	case opInterrupt:
		c.interrupt(op)
	}
}

func (c *Conn) handle(ctx context.Context, f frame) {
	switch {
	case f.Method == "":
		id, err := strconv.Atoi(string(f.ID))
		if call := c.pending[id]; err == nil && call != nil {
			delete(c.pending, id)
			call(f)
		}
	case f.ID != nil:
		c.approve(ctx, f)
	default:
		c.notify(ctx, f)
	}
}

func (c *Conn) request(method string, params any, receive func(json.RawMessage, error)) error {
	c.nextID++
	if err := c.writer.request(c.nextID, method, params); err != nil {
		return err
	}
	c.pending[c.nextID] = func(f frame) {
		if f.Error != nil {
			if method == "initialize" || method == "thread/start" {
				receive(nil, fmt.Errorf("codex: %s: app-server error code %d", method, f.Error.Code))
				return
			}
			receive(nil, fmt.Errorf("codex: %s: %w", method, f.Error))
			return
		}
		receive(f.Result, nil)
	}
	return nil
}

func (c *Conn) emit(ctx context.Context, ev runtime.Event) {
	select {
	case c.events <- ev:
	case <-ctx.Done():
		c.cfg.Logger.Debug("codex: event dropped after cancellation", "kind", ev.Kind)
	}
}
