package waste

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
)

func TestTranscriptPaths(t *testing.T) {
	root := t.TempDir()
	child := filepath.Join(root, "nested")
	if err := os.Mkdir(child, 0o700); err != nil {
		t.Fatal(err)
	}
	first := filepath.Join(root, "a.jsonl")
	second := filepath.Join(child, "b.jsonl")
	other := filepath.Join(root, "z.txt")
	for _, p := range []string{first, second, other} {
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got, err := TranscriptPaths(t.Context(), []string{root, first, other})
	if err != nil || !reflect.DeepEqual(got, []string{first, second, other}) {
		t.Fatalf("paths = %v, %v", got, err)
	}
	if _, err := TranscriptPaths(t.Context(), []string{root, filepath.Join(root, "missing")}); err == nil {
		t.Fatal("explicit missing input should report an error")
	}
}

func TestTranscriptPathIdentity(t *testing.T) {
	for _, aliasKind := range []string{"hard link", "Windows case alias"} {
		t.Run(aliasKind, func(t *testing.T) {
			if aliasKind == "Windows case alias" && runtime.GOOS != "windows" {
				t.Skip("requires Windows")
			}
			root := t.TempDir()
			first := filepath.Join(root, "trace.jsonl")
			second := filepath.Join(root, "distinct.jsonl")
			row := []byte(`{"type":"assistant","message":{"id":"msg_1","model":"claude-sonnet-5","usage":{"input_tokens":1}}}`)
			for _, path := range []string{first, second} {
				if err := os.WriteFile(path, row, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			alias := filepath.Join(root, "TRACE.JSONL")
			if aliasKind == "hard link" {
				alias = filepath.Join(root, "link.jsonl")
				if err := os.Link(first, alias); err != nil {
					t.Skipf("hard links unavailable: %v", err)
				}
			} else if _, err := os.Stat(alias); os.IsNotExist(err) {
				t.Skip("case-sensitive temporary directory")
			}
			paths, err := TranscriptPaths(t.Context(), []string{first, alias, root})
			if err != nil || !reflect.DeepEqual(paths, []string{first, second}) {
				t.Fatalf("paths = %v, %v", paths, err)
			}
			wantDirFirst := []string{second, first}
			if aliasKind == "hard link" {
				wantDirFirst = []string{second, alias}
			}
			dirFirst, err := TranscriptPaths(t.Context(), []string{root, alias})
			if err != nil || !reflect.DeepEqual(dirFirst, wantDirFirst) {
				t.Fatalf("dir-first paths = %v, %v (want %v)", dirFirst, err, wantDirFirst)
			}
			aliasFirst, err := TranscriptPaths(t.Context(), []string{alias, first})
			if err != nil || !reflect.DeepEqual(aliasFirst, []string{alias}) {
				t.Fatalf("alias-first paths = %v, %v", aliasFirst, err)
			}
			report, err := Audit(t.Context(), paths)
			if err != nil || report.Summary.Analysed != 2 || report.Summary.TotalTokens != 2 {
				t.Fatalf("audit summary = %+v, %v", report.Summary, err)
			}
		})
	}
}
