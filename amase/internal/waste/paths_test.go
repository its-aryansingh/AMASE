package waste

import (
	"os"
	"path/filepath"
	"reflect"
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
