package telemetry

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/its-aryansingh/amase/internal/event"
	"github.com/its-aryansingh/amase/internal/store"
)

type recordingExporter struct {
	batches             [][]Span
	notify              chan struct{}
	exportErr, closeErr error
	closed              bool
}

func (r *recordingExporter) Export(ctx context.Context, spans []Span) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.batches = append(r.batches, spans)
	if r.notify != nil {
		r.notify <- struct{}{}
	}
	return r.exportErr
}

func (r *recordingExporter) Close(ctx context.Context) error {
	r.closed = true
	return errors.Join(ctx.Err(), r.closeErr)
}

func TestRunFlushOnCancel(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	committed := make(chan store.Committed)
	var from uint64
	var stopped bool
	sub := func(seq uint64) (<-chan store.Committed, func()) {
		from = seq
		return committed, func() { stopped = true }
	}
	ex := &recordingExporter{}
	done := make(chan error, 1)
	go func() { done <- Run(ctx, sub, NewBuilder(Options{}), ex, time.Hour) }()
	var records journal
	records.add(1, event.TurnStarted, event.TurnStartedData{})
	records.add(1, event.TurnCompleted, event.TurnCompletedData{Status: event.StatusOK})
	records.add(2, event.TurnStarted, event.TurnStartedData{})
	for _, record := range records {
		select {
		case committed <- record:
		case <-ctx.Done():
			t.Fatal("subscriber did not read event")
		}
	}
	cancel()
	if err := waitRun(t, done); err != nil {
		t.Fatal(err)
	}
	if from != 0 || !stopped || !ex.closed || len(ex.batches) != 1 || len(ex.batches[0]) != 2 {
		t.Fatalf("subscription or batch lifecycle: from %d, stopped %t, exporter %+v", from, stopped, ex)
	}
	if ex.batches[0][0].Status.Code != StatusUnset || ex.batches[0][1].Status.Message != "unfinished" {
		t.Fatal("final batch did not contain completed and interrupted spans in order")
	}
}

func TestRunTimedBatch(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	events := make(chan store.Committed, 2)
	var records journal
	events <- records.add(1, event.TurnStarted, event.TurnStartedData{})
	events <- records.add(1, event.TurnCompleted, event.TurnCompletedData{})
	ex := &recordingExporter{notify: make(chan struct{}, 1)}
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, func(uint64) (<-chan store.Committed, func()) { return events, func() {} }, NewBuilder(Options{}), ex, time.Millisecond)
	}()
	select {
	case <-ex.notify:
	case <-ctx.Done():
		t.Fatal("batch timer did not export completed span")
	}
	cancel()
	if err := waitRun(t, done); err != nil {
		t.Fatal(err)
	}
	if len(ex.batches) != 1 || len(ex.batches[0]) != 1 {
		t.Fatalf("exported batches = %+v", ex.batches)
	}
}

func TestRunBuiltInOptions(t *testing.T) {
	for _, content := range []bool{false, true} {
		var out bytes.Buffer
		o := Options{ServiceName: "run-service", ServiceVersion: "run-version", Content: content}
		if err := Run(t.Context(), closedJournal(traceFixture()), NewBuilder(o), NewStdout(&out), time.Hour); err != nil {
			t.Fatal(err)
		}
		checkTraceSchema(t, out.Bytes(), 2)
		for _, want := range []string{o.ServiceName, o.ServiceVersion} {
			if !bytes.Contains(out.Bytes(), []byte(want)) {
				t.Errorf("runner discarded resource metadata %q", want)
			}
		}
		if got := bytes.Contains(out.Bytes(), []byte(toolInput)); got != content {
			t.Errorf("content option %t, export contained content %t", content, got)
		}
	}
}

func TestRunExporterErrors(t *testing.T) {
	var stopped bool
	ex := &recordingExporter{exportErr: errors.New("offline"), closeErr: errors.New("close failure")}
	sub := closedJournal(traceFixture())
	err := Run(t.Context(), func(seq uint64) (<-chan store.Committed, func()) {
		ch, _ := sub(seq)
		return ch, func() { stopped = true }
	}, NewBuilder(Options{}), ex, 0)
	if !stopped || !ex.closed || !errors.Is(err, ex.exportErr) || !errors.Is(err, ex.closeErr) || len(ex.batches) != 1 {
		t.Fatalf("runner error = %v, lifecycle = %t %+v", err, stopped, ex)
	}
}

func closedJournal(j journal) func(uint64) (<-chan store.Committed, func()) {
	return func(uint64) (<-chan store.Committed, func()) {
		ch := make(chan store.Committed, len(j))
		for _, c := range j {
			ch <- c
		}
		close(ch)
		return ch, func() {}
	}
}

func waitRun(t *testing.T, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("runner did not exit")
		return nil
	}
}
