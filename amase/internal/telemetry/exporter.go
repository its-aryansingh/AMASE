package telemetry

import (
	"context"
	"fmt"
	"io"
	"os"
	"sync"
)

type Exporter interface {
	Export(ctx context.Context, spans []Span) error
	Close(ctx context.Context) error
}

// Direct calls to a built-in Exporter use default options. Run passes the builder's options through.
type configuredExporter interface {
	export(context.Context, Options, []Span) error
}

type lineExporter struct {
	mu     sync.Mutex
	w      io.Writer
	file   *os.File
	closed bool
}

func NewFile(path string) (Exporter, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return nil, fmt.Errorf("open telemetry file: %w", err)
	}
	return &lineExporter{w: f, file: f}, nil
}

func NewStdout(w io.Writer) Exporter {
	return &lineExporter{w: w}
}

func (e *lineExporter) Export(ctx context.Context, spans []Span) error {
	return e.export(ctx, Options{}, spans)
}

func (e *lineExporter) export(ctx context.Context, o Options, spans []Span) error {
	if len(spans) == 0 {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	payload, err := Encode(o, spans)
	if err != nil {
		return err
	}
	line := append(payload, '\n')
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if e.closed {
		return fmt.Errorf("telemetry exporter is closed: %w", os.ErrClosed)
	}
	if e.w == nil {
		return fmt.Errorf("telemetry writer is nil")
	}
	n, err := e.w.Write(line)
	if err != nil {
		return fmt.Errorf("write telemetry line: %w", err)
	}
	if n != len(line) {
		return fmt.Errorf("write telemetry line: %w", io.ErrShortWrite)
	}
	return nil
}

func (e *lineExporter) Close(_ context.Context) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return nil
	}
	e.closed = true
	if e.file != nil {
		if err := e.file.Close(); err != nil {
			return fmt.Errorf("close telemetry file: %w", err)
		}
	}
	return nil
}
