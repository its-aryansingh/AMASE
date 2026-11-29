package telemetry

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/its-aryansingh/amase/internal/event"
	"github.com/its-aryansingh/amase/internal/paths"
	"github.com/its-aryansingh/amase/internal/store"
)

type recordingExporter struct {
	batches             [][]Span
	exported            atomic.Int32
	notify              chan struct{}
	exportErr, closeErr error
	closed              bool
}

func (r *recordingExporter) Export(ctx context.Context, spans []Span) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.batches = append(r.batches, spans)
	r.exported.Add(int32(len(spans)))
	if r.notify != nil {
		select {
		case r.notify <- struct{}{}:
		default:
		}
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

func TestRunDrainBufferedCompletionOnCancel(t *testing.T) {
	t.Run("drains buffered TurnCompleted and late events before Flush", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		var j journal
		j.add(0, event.TaskCreated, event.TaskCreatedData{TaskID: "task1", Harness: "claude"})
		j.add(0, event.SessionStarted, event.SessionStartedData{Model: "claude-sonnet-4"})
		j.add(1, event.TurnStarted, event.TurnStartedData{Prompt: "go"})
		j.add(1, event.TurnCompleted, event.TurnCompletedData{Status: event.StatusOK, StopReason: "end_turn"})
		j.add(1, event.UsageReported, event.UsageReportedData{MessageID: "m1", Input: 5, Output: 2, CacheRead: 3, CacheWrite: 1})
		j.add(1, event.AttritionDetected, event.AttritionDetectedData{CallID: "c1", Kind: "truncated"})

		ch := make(chan store.Committed, len(j))
		for _, c := range j {
			ch <- c
		}
		var stopped atomic.Bool
		ex := &recordingExporter{}
		err := Run(ctx, func(uint64) (<-chan store.Committed, func()) {
			return ch, func() { stopped.Store(true) }
		}, NewBuilder(Options{}), ex, time.Hour)
		if err != nil {
			t.Fatalf("Run error = %v", err)
		}
		if !stopped.Load() || !ex.closed || len(ex.batches) != 1 || len(ex.batches[0]) != 1 {
			t.Fatalf("unexpected export: stopped=%t ex=%+v", stopped.Load(), ex)
		}
		s := ex.batches[0][0]
		if s.Status != (Status{}) {
			t.Fatalf("completed turn marked %+v, want unset", s.Status)
		}
		if got := testAttrs(s.Attributes)[attrInputTokens].Int; got == nil || *got != 9 {
			t.Fatalf("input tokens = %v, want 9", got)
		}
		if len(s.Events) != 1 || s.Events[0].Name != string(event.AttritionDetected) {
			t.Fatalf("events = %+v, want AttritionDetected", s.Events)
		}
	})

	t.Run("enforces drain cutoff under continuous stream", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()

		ch := make(chan store.Committed, 16)
		stopFeed := make(chan struct{})
		defer close(stopFeed)
		go func() {
			for i := 1; ; i++ {
				c := committed(i, "task1", "session1", 1, event.AssistantText, event.AssistantTextData{Text: "x"})
				select {
				case ch <- c:
				case <-stopFeed:
					return
				}
			}
		}()

		cancel()
		ex := &recordingExporter{}
		done := make(chan error, 1)
		go func() {
			done <- Run(ctx, func(uint64) (<-chan store.Committed, func()) {
				return ch, func() {}
			}, NewBuilder(Options{}), ex, time.Hour)
		}()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("Run error = %v", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("drain ignored cutoff under continuous stream")
		}
	})
}

func TestRunPartialSuccessNotRetriedAndContinues(t *testing.T) {
	var calls atomic.Int32
	var spanIDs []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		n := calls.Add(1)
		spanIDs = append(spanIDs, string(body))
		w.WriteHeader(http.StatusOK)
		if n == 1 {
			_, _ = io.WriteString(w, `{"partialSuccess":{"rejectedSpans":2,"errorMessage":"bad attr"}}`)
			return
		}
		_, _ = io.WriteString(w, `{}`)
	}))
	defer server.Close()

	var j journal
	j.add(0, event.TaskCreated, event.TaskCreatedData{TaskID: "task1", Harness: "codex"})
	j.add(1, event.TurnStarted, event.TurnStartedData{})
	j.add(1, event.ToolRequested, event.ToolRequestedData{CallID: "c1", Tool: "Bash"})
	j.add(1, event.ToolCompleted, event.ToolCompletedData{CallID: "c1"})
	j.add(1, event.ToolRequested, event.ToolRequestedData{CallID: "c2", Tool: "Read"})
	j.add(1, event.ToolCompleted, event.ToolCompletedData{CallID: "c2"})
	j.add(1, event.TurnCompleted, event.TurnCompletedData{Status: event.StatusOK})

	err := Run(t.Context(), closedJournal(j), NewBuilder(Options{}), NewOTLPHTTP(server.URL, server.Client()), 0)
	var ps *PartialSuccessError
	if !errors.As(err, &ps) || ps.RejectedSpans != 2 || ps.Message != "" {
		t.Fatalf("Run err = %v, want PartialSuccessError(2)", err)
	}
	if calls.Load() != 3 || len(spanIDs) != 3 {
		t.Fatalf("got %d HTTP calls, want 3 (c1 once without retry, then c2 and turn)", calls.Load())
	}
	if !bytes.Contains([]byte(spanIDs[0]), []byte("Bash")) || bytes.Contains([]byte(spanIDs[1]), []byte("Bash")) || !bytes.Contains([]byte(spanIDs[1]), []byte("Read")) {
		t.Fatalf("unexpected retry or drop across batches: batch0=%s batch1=%s", spanIDs[0], spanIDs[1])
	}
}

func TestRunWithRealStoreLateLowPriorityEvents(t *testing.T) {
	for _, tc := range []struct {
		name         string
		closeStore   bool
		expectDenied bool
	}{
		{name: "live grace seals after critical TurnCompleted ahead of low queue", closeStore: false, expectDenied: true},
		{name: "store close drains low queue and DaemonStopped seals", closeStore: true, expectDenied: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st, _, err := store.Open(store.Options{Layout: paths.Layout{Root: t.TempDir()}, NoFsync: true})
			if err != nil {
				t.Fatal(err)
			}
			closedByTest := false
			defer func() {
				if !closedByTest {
					closeCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
					defer cancel()
					_ = st.Close(closeCtx)
				}
			}()

			ex := &recordingExporter{notify: make(chan struct{}, 8)}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			done := make(chan error, 1)
			go func() {
				done <- Run(ctx, st.Subscribe, NewBuilder(Options{Content: true}), ex, 5*time.Millisecond)
			}()

			emit := func(turn int, typ event.Type, data any) {
				t.Helper()
				if !st.Emit(event.MustNew(typ, data).With("repo1", "task1", "session1", turn)) {
					t.Fatalf("store dropped %s", typ)
				}
			}

			emit(0, event.TaskCreated, event.TaskCreatedData{TaskID: "task1", Harness: "claude"})
			emit(0, event.SessionStarted, event.SessionStartedData{Model: "claude-sonnet-4"})
			emit(1, event.TurnStarted, event.TurnStartedData{Prompt: "audit"})
			if tc.expectDenied {
				emit(1, event.ToolRequested, event.ToolRequestedData{CallID: "deny1", Tool: "Bash"})
				emit(1, event.PolicyDecided, event.PolicyDecidedData{CallID: "deny1", Verdict: "deny"})
			}
			// Emit critical TurnCompleted before low-priority records to mirror priority-queue reordering.
			emit(1, event.TurnCompleted, event.TurnCompletedData{Status: event.StatusOK, StopReason: "end_turn", CostUSD: 0.005})
			emit(1, event.UsageReported, event.UsageReportedData{MessageID: "msg1", Input: 11, Output: 4, CacheRead: 20, CacheWrite: 3})
			emit(1, event.AttritionDetected, event.AttritionDetectedData{CallID: "deny1", Kind: "truncated"})
			emit(1, event.AssistantText, event.AssistantTextData{Text: "final answer"})

			if tc.closeStore {
				closeCtx, closeCancel := context.WithTimeout(t.Context(), 3*time.Second)
				defer closeCancel()
				if err := st.Close(closeCtx); err != nil {
					t.Fatal(err)
				}
				closedByTest = true
				if err := waitRun(t, done); err != nil {
					t.Fatalf("Run error = %v", err)
				}
			} else {
				for ex.exported.Load() < 2 {
					select {
					case <-ex.notify:
					case <-ctx.Done():
						t.Fatalf("timed out waiting for exported spans (got %d)", ex.exported.Load())
					}
				}
				cancel()
				if err := waitRun(t, done); err != nil {
					t.Fatalf("Run error = %v", err)
				}
			}

			var spans []Span
			for _, batch := range ex.batches {
				spans = append(spans, batch...)
			}
			var turnSpan *Span
			var toolSpan *Span
			for i := range spans {
				if spans[i].Name == "invoke_agent claude" {
					turnSpan = &spans[i]
				} else if spans[i].Name == "execute_tool Bash" {
					toolSpan = &spans[i]
				}
			}
			if turnSpan == nil {
				t.Fatalf("missing turn span in %+v", spans)
			}
			if turnSpan.Status != (Status{}) {
				t.Errorf("turn status = %+v, want unset", turnSpan.Status)
			}
			attrs := testAttrs(turnSpan.Attributes)
			if got := attrs[attrInputTokens].Int; got == nil || *got != 34 {
				t.Errorf("input tokens = %v, want 34", got)
			}
			if got := attrs[attrOutputTokens].Int; got == nil || *got != 4 {
				t.Errorf("output tokens = %v, want 4", got)
			}
			if got := attrs[attrAssistantText].String; got == nil || *got != "final answer" {
				t.Errorf("assistant text = %v, want %q", got, "final answer")
			}
			if len(turnSpan.Events) != 1 || turnSpan.Events[0].Name != string(event.AttritionDetected) {
				t.Errorf("turn events = %+v, want AttritionDetected", turnSpan.Events)
			}
			if tc.expectDenied {
				if toolSpan == nil || toolSpan.Status != (Status{Code: StatusError, Message: "denied"}) {
					t.Errorf("denied tool span = %+v, want denied error status", toolSpan)
				}
			}
		})
	}
}
