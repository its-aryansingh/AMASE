package telemetry

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/its-aryansingh/amase/internal/store"
)

const (
	maxBatchSpans   = 128
	shutdownTimeout = 5 * time.Second
)

// Run owns the subscription and exporter. A nonpositive batch duration exports each completed span immediately.
func Run(ctx context.Context, sub func(fromSeq uint64) (<-chan store.Committed, func()), b *Builder, ex Exporter, batch time.Duration) error {
	committed, unsubscribe := sub(0)
	q := spanBatch{exporter: ex, options: b.options}
	err := q.consume(ctx, committed, b, batch)
	unsubscribe()
	shutdown, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
	defer cancel()
	if err == nil || ctx.Err() != nil {
		q.pending = append(q.pending, b.Flush(time.Now())...)
		err = errors.Join(err, q.send(shutdown))
	}
	if closeErr := ex.Close(shutdown); closeErr != nil {
		err = errors.Join(err, fmt.Errorf("close telemetry exporter: %w", closeErr))
	}
	return err
}

type spanBatch struct {
	exporter Exporter
	options  Options
	pending  []Span
}

func (q *spanBatch) consume(ctx context.Context, committed <-chan store.Committed, b *Builder, batch time.Duration) error {
	var tick <-chan time.Time
	if batch > 0 {
		ticker := time.NewTicker(batch)
		defer ticker.Stop()
		tick = ticker.C
	}
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return nil
		case <-tick:
			if err := q.send(ctx); err != nil {
				return err
			}
		case c, ok := <-committed:
			if !ok {
				return nil
			}
			q.pending = append(q.pending, b.Observe(c)...)
			if batch <= 0 || len(q.pending) >= maxBatchSpans {
				if err := q.send(ctx); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (q *spanBatch) send(ctx context.Context) error {
	for len(q.pending) > 0 {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		n := min(len(q.pending), maxBatchSpans)
		spans := q.pending[:n:n]
		q.pending = q.pending[n:]
		var err error
		if ex, ok := q.exporter.(configuredExporter); ok {
			err = ex.export(ctx, q.options, spans)
		} else {
			err = q.exporter.Export(ctx, spans)
		}
		if err != nil {
			return fmt.Errorf("export telemetry batch: %w", err)
		}
	}
	q.pending = nil
	return nil
}
