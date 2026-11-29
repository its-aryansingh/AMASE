package store

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/its-aryansingh/amase/internal/event"
	"github.com/its-aryansingh/toolgate/ledger"
)

func FuzzTailRepair(f *testing.F) {
	seedDir := f.TempDir()
	validPath := filepath.Join(seedDir, "valid.ndjson")
	j, err := ledger.Open(validPath, false)
	if err != nil {
		f.Fatalf("ledger.Open: %v", err)
	}
	for _, env := range []event.Envelope{
		event.MustNew(event.DaemonStarted, event.DaemonStartedData{Version: "fuzz", PID: 1, PrevShutdown: event.ShutdownFirstRun}),
		event.MustNew(event.RepoRegistered, event.RepoRegisteredData{RepoID: "r1", Path: "/work/demo"}),
		event.MustNew(event.TaskCreated, event.TaskCreatedData{TaskID: "t1", RepoID: "r1", Harness: "claude", BaseRef: "HEAD", Prompt: "fix"}).With("r1", "t1", "", 0),
	} {
		if _, err := j.Append(ledger.Kind(env.Type), env.Session, "amase", env); err != nil {
			_ = j.Close()
			f.Fatalf("ledger.Append: %v", err)
		}
	}
	if err := j.Close(); err != nil {
		f.Fatalf("ledger.Close: %v", err)
	}
	validJournal, err := os.ReadFile(validPath)
	if err != nil {
		f.Fatalf("read valid journal: %v", err)
	}

	seeds := [][]byte{
		[]byte(""),
		validJournal,
		append(append([]byte(nil), validJournal...), []byte(`{"seq":99,"ts":"2026-11-25T00:00:00Z","kind":"Turn`)...),
		append(append([]byte(nil), validJournal...), []byte("\r")...),
		[]byte("{\"seq\":1}\npartial"),
		[]byte("partial-no-newline"),
		[]byte("\n\n\n"),
		bytes.Repeat([]byte("a"), 70<<10),
		append(append([]byte(nil), validJournal...), bytes.Repeat([]byte("x"), 70<<10)...),
	}
	for _, s := range seeds {
		f.Add(s)
	}

	workDir := f.TempDir()
	workPath := filepath.Join(workDir, "events.ndjson")

	f.Fuzz(func(t *testing.T, data []byte) {
		if err := os.WriteFile(workPath, data, 0o600); err != nil {
			t.Fatalf("write work file: %v", err)
		}
		// readRecords on arbitrary bytes with/without trailing newline must not panic.
		_ = readRecords(workPath, 0, func(ledger.Record) bool { return true })

		removed, err := repairTail(workPath)
		if err != nil {
			t.Fatalf("repairTail(raw): %v", err)
		}
		wantKeep := 0
		if i := bytes.LastIndexByte(data, '\n'); i >= 0 {
			wantKeep = i + 1
		}
		if removed != int64(len(data)-wantKeep) {
			t.Fatalf("repairTail(raw) removed %d, want %d", removed, len(data)-wantKeep)
		}
		got, err := os.ReadFile(workPath)
		if err != nil {
			t.Fatalf("read repaired file: %v", err)
		}
		if !bytes.Equal(got, data[:wantKeep]) {
			t.Fatalf("repaired bytes mismatch: got %d bytes, want %d", len(got), wantKeep)
		}

		// Valid hash-chained lines followed by any torn non-newline suffix must
		// never be truncated and must still pass ledger verification.
		torn := bytes.ReplaceAll(data, []byte("\n"), []byte(" "))
		combined := make([]byte, len(validJournal)+len(torn))
		copy(combined, validJournal)
		copy(combined[len(validJournal):], torn)
		if err := os.WriteFile(workPath, combined, 0o600); err != nil {
			t.Fatalf("write combined file: %v", err)
		}
		removed, err = repairTail(workPath)
		if err != nil {
			t.Fatalf("repairTail(combined): %v", err)
		}
		if removed != int64(len(torn)) {
			t.Fatalf("repairTail(combined) removed %d, want %d", removed, len(torn))
		}
		got, err = os.ReadFile(workPath)
		if err != nil {
			t.Fatalf("read repaired combined file: %v", err)
		}
		if !bytes.Equal(got, validJournal) {
			t.Fatalf("repairTail truncated valid journal lines")
		}
		res, err := verifyFile(workPath)
		if err != nil || !res.OK {
			t.Fatalf("verifyFile failed after tail repair: res=%+v err=%v", res, err)
		}
	})
}
