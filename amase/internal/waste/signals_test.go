package waste

import (
	"fmt"
	"strings"
	"testing"
)

func TestStructuralSignals(t *testing.T) {
	for _, tc := range []struct {
		name string
		run  func(*fixtureLog)
		kind string
	}{
		{"repeat known results", func(log *fixtureLog) {
			for range 3 {
				log.pair("Read", "{\"path\":\"main.go\",\"offset\":20}", "same chunk", false)
			}
		}, "repeat_call"},
		{"chunks and changing outputs", func(log *fixtureLog) {
			for i := range 5 {
				log.pair("Read", fmt.Sprintf("{\"path\":\"main.go\",\"offset\":%d}", i), "same text", false)
			}
			for i := range 5 {
				log.pair("Read", "{\"path\":\"main.go\"}", fmt.Sprintf("chunk %d", i), false)
			}
		}, ""},
		{"file text is not a tool error", func(log *fixtureLog) {
			log.pair("Read", "{}", "Exit code 1", false)
			log.pair("Grep", "{}", "fatal: Error: this example describes failures", false)
		}, ""},
		{"consecutive structured errors", func(log *fixtureLog) {
			log.pair("Read", "{}", "", true)
			log.pair("Grep", "{}", "", true)
		}, "tool_error"},
		{"edit then fail cycles", func(log *fixtureLog) {
			for i := range 3 {
				log.pair("Edit", "{\"file_path\":\"main.go\"}", fmt.Sprintf("updated %d", i), false)
				log.pair("Bash", "{\"command\":\"make test\"}", fmt.Sprintf("Exit code %d", i+1), false)
			}
		}, "edit_thrash"},
		{"read interrupts edit cycle", func(log *fixtureLog) {
			for i := range 3 {
				log.pair("Edit", "{\"file_path\":\"main.go\"}", fmt.Sprintf("updated %d", i), false)
				log.pair("Bash", "{\"command\":\"go test ./...\"}", fmt.Sprintf("failure %d", i), true)
				log.pair("Read", "{\"path\":\"./main.go\"}", fmt.Sprintf("updated %d", i), false)
			}
		}, ""},
		{"edits spanning files are ambiguous", func(log *fixtureLog) {
			for i := range 3 {
				log.pair("Edit", "{\"file_path\":\"a.go\"}", fmt.Sprintf("updated %d", i), false)
				log.pair("Edit", "{\"file_path\":\"b.go\"}", fmt.Sprintf("updated %d", i), false)
				log.pair("Bash", "{\"command\":\"go test ./...\"}", fmt.Sprintf("failure %d", i), true)
			}
		}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var log fixtureLog
			tc.run(&log)
			trace, err := readTranscript(t.Context(), strings.NewReader(log.String()))
			if err != nil {
				t.Fatal(err)
			}
			s := firstSignal(trace.results)
			if s == nil && tc.kind == "" {
				return
			}
			if s == nil || s.Kind != tc.kind || s.Line != log.line {
				t.Errorf("signal %+v, want %q on line %d", s, tc.kind, log.line)
			}
		})
	}
}

func TestTerminationCut(t *testing.T) {
	var log fixtureLog
	log.pair("Bash", "{\"command\":\"npm test\"}", "success", false)
	log.pair("Bash", "{\"command\":\"echo changed >file\"}", "", false)
	log.pair("Bash", "{\"command\":\"npm test\"}", "Command exited with code 12", false)
	log.pair("Bash", "{\"command\":\"go test ./...\"}", "ok", false)
	want := log.line
	log.pair("Edit", "{\"file_path\":\"x.go\"}", "blocked", true)
	log.pair("Bash", "{\"command\":\"cargo test\"}", "ok", false)
	trace, err := readTranscript(t.Context(), strings.NewReader(log.String()))
	if err != nil {
		t.Fatal(err)
	}
	if cut := terminationCut(trace); cut == nil || *cut != want {
		t.Fatalf("termination cut = %v, want line %d", cut, want)
	}
}

func TestTerminationCutSkipsDryRunsAndReadOnlyGit(t *testing.T) {
	var nonTests fixtureLog
	nonTests.pair("Bash", "{\"command\":\"go test -c ./...\"}", "", false)
	nonTests.pair("Bash", "{\"command\":\"go test -n ./...\"}", "", false)
	noCutTrace, err := readTranscript(t.Context(), strings.NewReader(nonTests.String()))
	if err != nil {
		t.Fatal(err)
	}
	if cut := terminationCut(noCutTrace); cut != nil {
		t.Fatalf("compile/dry-run termination cut = %v, want nil", cut)
	}

	var log fixtureLog
	log.pair("Bash", "{\"command\":\"go test -list='' ./...\"}", "ok", false)
	want := log.line
	log.pair("Bash", "{\"command\":\"git -C . stash list\"}", "stash@{0}", false)
	log.pair("Bash", "{\"command\":\"git -C . apply --check patch.diff\"}", "", false)
	log.pair("Bash", "{\"command\":\"go test -c ./...\"}", "", false)
	log.pair("Bash", "{\"command\":\"go test -n ./...\"}", "", false)
	trace, err := readTranscript(t.Context(), strings.NewReader(log.String()))
	if err != nil {
		t.Fatal(err)
	}
	if cut := terminationCut(trace); cut == nil || *cut != want {
		t.Fatalf("termination cut = %v, want line %d", cut, want)
	}
}

type fixtureLog struct {
	strings.Builder
	line int
}

func (log *fixtureLog) pair(name, input, output string, isError bool) {
	id := fmt.Sprintf("toolu_%d", log.line)
	fmt.Fprintf(log, "{\"type\":\"assistant\",\"message\":{\"content\":[{\"type\":\"tool_use\",\"id\":%q,\"name\":%q,\"input\":%s}]}}\n", id, name, input)
	fmt.Fprintf(log, "{\"type\":\"user\",\"message\":{\"content\":[{\"type\":\"tool_result\",\"tool_use_id\":%q,\"is_error\":%t,\"content\":%q}]}}\n", id, isError, output)
	log.line += 2
}
