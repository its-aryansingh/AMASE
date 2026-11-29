package telemetry

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/its-aryansingh/amase/internal/store"
)

const (
	maxBatchSpans    = 128
	shutdownTimeout  = 5 * time.Second
	defaultTurnGrace = 40 * time.Millisecond
	drainIdleTimeout = 15 * time.Millisecond
	drainMaxDuration = 250 * time.Millisecond
	maxDrainEvents   = 4096
)

// Run owns the subscription and exporter. A nonpositive batch duration exports each completed span immediately.
func Run(ctx context.Context, sub func(fromSeq uint64) (<-chan store.Committed, func()), b *Builder, ex Exporter, batch time.Duration) error {
	b.setTurnGrace(defaultTurnGrace)
	committed, unsubscribe := sub(0)
	q := spanBatch{exporter: ex, options: b.options}
	err, closed := q.consume(ctx, committed, b, batch)
	shutdown, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
	defer cancel()
	if !closed && (err == nil || (ctx.Err() != nil && errors.Is(err, ctx.Err()))) {
		if drainErr := q.drain(shutdown, committed, b); drainErr != nil {
			err = errors.Join(err, drainErr)
		}
	}
	unsubscribe()
	if err == nil || (ctx.Err() != nil && errors.Is(err, ctx.Err())) {
		q.pending = append(q.pending, b.Flush(b.currentTime())...)
		err = errors.Join(err, q.send(shutdown))
	}
	if q.partialRejected > 0 {
		err = errors.Join(err, &PartialSuccessError{RejectedSpans: q.partialRejected, Message: q.partialMessage})
	}
	if closeErr := ex.Close(shutdown); closeErr != nil {
		err = errors.Join(err, fmt.Errorf("close telemetry exporter: %w", closeErr))
	}
	return err
}

type spanBatch struct {
	exporter        Exporter
	options         Options
	pending         []Span
	partialRejected int64
	partialMessage  string
}

func (q *spanBatch) consume(ctx context.Context, committed <-chan store.Committed, b *Builder, batch time.Duration) (error, bool) {
	var tick <-chan time.Time
	if batch > 0 {
		ticker := time.NewTicker(batch)
		defer ticker.Stop()
		tick = ticker.C
	}
	var sealTimer *time.Timer
	defer func() {
		if sealTimer != nil {
			sealTimer.Stop()
		}
	}()

	for ctx.Err() == nil {
		select {
		case c, ok := <-committed:
			if !ok {
				return nil, true
			}
			q.pending = append(q.pending, b.Observe(c)...)
			if next := b.nextSealTime(); !next.IsZero() && !b.currentTime().Before(next) {
				q.pending = append(q.pending, b.sealReady(b.currentTime())...)
			}
			if batch <= 0 || len(q.pending) >= maxBatchSpans {
				if err := q.send(ctx); err != nil {
					return err, false
				}
			}
			continue
		default:
		}

		var sealC <-chan time.Time
		if next := b.nextSealTime(); !next.IsZero() {
			d := next.Sub(b.currentTime())
			if d < 0 {
				d = 0
			}
			if sealTimer == nil {
				sealTimer = time.NewTimer(d)
			} else {
				sealTimer.Reset(d)
			}
			sealC = sealTimer.C
		} else if sealTimer != nil {
			sealTimer.Stop()
		}

		select {
		case <-ctx.Done():
			return nil, false
		case <-sealC:
			q.pending = append(q.pending, b.sealReady(b.currentTime())...)
			if batch <= 0 || len(q.pending) >= maxBatchSpans {
				if err := q.send(ctx); err != nil {
					return err, false
				}
			}
		case <-tick:
			q.pending = append(q.pending, b.sealReady(b.currentTime())...)
			if err := q.send(ctx); err != nil {
				return err, false
			}
		case c, ok := <-committed:
			if !ok {
				return nil, true
			}
			q.pending = append(q.pending, b.Observe(c)...)
			if batch <= 0 || len(q.pending) >= maxBatchSpans {
				if err := q.send(ctx); err != nil {
					return err, false
				}
			}
		}
	}
	return nil, false
}

func (q *spanBatch) drain(ctx context.Context, committed <-chan store.Committed, b *Builder) error {
	cutoff := time.NewTimer(drainMaxDuration)
	defer cutoff.Stop()
	idle := time.NewTimer(drainIdleTimeout)
	defer idle.Stop()

	for drained := 0; drained < maxDrainEvents; {
		select {
		case <-cutoff.C:
			return nil
		default:
		}
		select {
		case c, ok := <-committed:
			if !ok {
				return nil
			}
			drained++
			q.pending = append(q.pending, b.Observe(c)...)
			if len(q.pending) >= maxBatchSpans {
				if err := q.send(ctx); err != nil {
					return err
				}
			}
			idle.Reset(drainIdleTimeout)
			continue
		default:
		}

		select {
		case c, ok := <-committed:
			if !ok {
				return nil
			}
			drained++
			q.pending = append(q.pending, b.Observe(c)...)
			if len(q.pending) >= maxBatchSpans {
				if err := q.send(ctx); err != nil {
					return err
				}
			}
			idle.Reset(drainIdleTimeout)
		case <-idle.C:
			return nil
		case <-cutoff.C:
			return nil
		case <-ctx.Done():
			return ctx.Err()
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
			var partial *PartialSuccessError
			if errors.As(err, &partial) {
				q.partialRejected += partial.RejectedSpans
				if q.partialMessage == "" && partial.Message != "" {
					q.partialMessage = partial.Message
				}
				continue
			}
			return fmt.Errorf("export telemetry batch: %w", err)
		}
	}
	q.pending = nil
	return nil
}
