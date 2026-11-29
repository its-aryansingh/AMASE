package main

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/its-aryansingh/amase/internal/api"
	"github.com/its-aryansingh/amase/internal/runtime"
)

func TestHarnessCatalogProbesOnlyRegisteredAdapters(t *testing.T) {
	adapters := map[runtime.Harness]runtime.Adapter{runtime.Codex: &commandAdapter{}}
	catalog := harnessCatalog(adapters, func(entry api.Harness, adapter runtime.Adapter) (string, string) {
		if entry.ID != "codex" || adapter != adapters[runtime.Codex] {
			t.Errorf("unexpected probe: %+v", entry)
		}
		return "codex 1.0", ""
	})
	if len(catalog) != 3 || catalog[0].Available || !catalog[1].Available || catalog[1].Version != "codex 1.0" ||
		catalog[2].Available || catalog[2].Agent != "gemini" || catalog[2].Reason != "Not available in this build" {
		t.Fatalf("catalog: %+v", catalog)
	}
}

func TestProbeHarnessVersion(t *testing.T) {
	fakePath := "test-codex.exe"
	for _, tc := range []struct {
		name    string
		missing bool
		output  string
		err     error
		version string
		reason  string
	}{
		{name: "missing", missing: true, reason: "codex executable was not found on PATH"},
		{name: "failed", err: errors.New("failed"), reason: "codex --version did not return a version"},
		{name: "empty", reason: "codex --version did not return a version"},
		{name: "version", output: "codex 1.0\nsecond line", version: "codex 1.0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			look := func(name string) (string, error) {
				if name != "codex" {
					t.Fatalf("looked up %q", name)
				}
				if tc.missing {
					return "", errors.New("missing")
				}
				return fakePath, nil
			}
			run := func(ctx context.Context, path string, args ...string) ([]byte, []byte, error) {
				deadline, ok := ctx.Deadline()
				if tc.missing || path != fakePath || !reflect.DeepEqual(args, []string{"--version"}) ||
					!ok || time.Until(deadline) <= 0 || time.Until(deadline) > 3*time.Second {
					t.Fatalf("probe path %q args %q deadline %s", path, args, deadline)
				}
				return []byte(tc.output), nil, tc.err
			}
			version, reason := probeHarnessVersion(t.Context(), "codex", "codex", "codex", look, run)
			if version != tc.version || reason != tc.reason {
				t.Fatalf("version=%q reason=%q", version, reason)
			}
		})
	}
}
