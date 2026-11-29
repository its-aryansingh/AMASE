package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"

	"github.com/its-aryansingh/amase/internal/demo"
	"github.com/its-aryansingh/amase/internal/gitws"
	"github.com/its-aryansingh/amase/internal/paths"
	"github.com/its-aryansingh/amase/internal/policy"
	amruntime "github.com/its-aryansingh/amase/internal/runtime"
)

func makeBenchRepo(ctx context.Context, temp string) (paths.Layout, string, error) {
	layout := paths.Layout{Root: filepath.Join(temp, "state")}
	if err := os.MkdirAll(layout.NoHooks(), 0o700); err != nil {
		return layout, "", err
	}
	repo := filepath.Join(temp, "demo")
	_, err := demo.Create(ctx, repo, layout.NoHooks())
	return layout, repo, err
}

type benchRSS struct {
	ZeroWorktrees  *uint64 `json:"zero_worktrees_bytes"`
	ThreeWorktrees *uint64 `json:"three_worktrees_bytes"`
	Unavailable    string  `json:"unavailable,omitempty"`
}

func (r benchRSS) String() string {
	if r.Unavailable != "" {
		return "unavailable (" + r.Unavailable + ")"
	}
	return fmt.Sprintf("%d bytes (0 worktrees), %d bytes (3 idle worktrees)", *r.ZeroWorktrees, *r.ThreeWorktrees)
}

func measureBenchRSS(ctx context.Context, layout paths.Layout, repo string) (_ benchRSS, err error) {
	d, err := newDaemon(daemonOptions{
		Layout: layout, Policy: policy.Workspace{Home: filepath.Join(layout.Root, "home")},
		Adapters: map[amruntime.Harness]amruntime.Adapter{},
	})
	if err != nil {
		return benchRSS{}, err
	}
	defer func() {
		shutdown, cancel := context.WithTimeout(context.Background(), daemonShutdownTimeout)
		defer cancel()
		err = errors.Join(err, d.Close(shutdown))
	}()
	if _, err := d.Workspace.RegisterRepo(ctx, repo); err != nil {
		return benchRSS{}, err
	}
	runtime.GC()
	zero, err := benchResidentBytes()
	if err != nil {
		return benchRSS{Unavailable: err.Error()}, nil
	}
	// These are real worktrees created by the daemon's manager. No runtime
	// sessions are needed to measure the idle Go process.
	for _, task := range []string{"bench-rss-1", "bench-rss-2", "bench-rss-3"} {
		if _, err := d.Git.CreateWorktree(ctx, repo, task, "HEAD"); err != nil {
			return benchRSS{}, err
		}
	}
	runtime.GC()
	three, err := benchResidentBytes()
	if err != nil {
		return benchRSS{Unavailable: err.Error()}, nil
	}
	return benchRSS{ZeroWorktrees: &zero, ThreeWorktrees: &three}, nil
}

type benchRewind struct {
	Files     int   `json:"files_byte_identical"`
	ElapsedNS int64 `json:"elapsed_ns"`
}

func proveBenchRewind(ctx context.Context, clock benchClock, layout paths.Layout, repo string) (benchRewind, error) {
	manager := gitws.NewManager(layout.Worktrees(), layout.NoHooks())
	wt, err := manager.CreateWorktree(ctx, repo, "bench-rewind", "HEAD")
	if err != nil {
		return benchRewind{}, err
	}
	before, err := readBenchWorktree(wt.Path)
	if err != nil {
		return benchRewind{}, err
	}

	start := clock.tick()
	checkpoint, err := manager.Snapshot(ctx, wt, gitws.TurnRef("bench-rewind", 1, "pre"))
	if err != nil {
		return benchRewind{}, err
	}
	// Equivalent to rm -rf docs and a sed -i replacement in calc/calc.go.
	if err := os.RemoveAll(filepath.Join(wt.Path, "docs")); err != nil {
		return benchRewind{}, err
	}
	rel := "calc/calc.go"
	edited := bytes.ReplaceAll(before[rel], []byte("for i := 1;"), []byte("for i := 0;"))
	if bytes.Equal(edited, before[rel]) {
		return benchRewind{}, errors.New("demo calc.go no longer contains the rewind edit target")
	}
	if err := os.WriteFile(filepath.Join(wt.Path, filepath.FromSlash(rel)), edited, 0o644); err != nil {
		return benchRewind{}, err
	}
	rewind, err := manager.Rewind(ctx, wt, checkpoint)
	if err != nil {
		return benchRewind{}, err
	}
	after, err := readBenchWorktree(wt.Path)
	if err != nil {
		return benchRewind{}, err
	}
	if len(rewind.Restored) < 2 || !maps.EqualFunc(before, after, bytes.Equal) {
		return benchRewind{}, errors.New("rewind did not restore both mutations and the original file bytes")
	}
	return benchRewind{Files: len(before), ElapsedNS: clock.since(start).Nanoseconds()}, nil
}

func readBenchWorktree(dir string) (map[string][]byte, error) {
	files := make(map[string][]byte)
	err := fs.WalkDir(os.DirFS(dir), ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || path == ".git" {
			return err
		}
		files[path], err = os.ReadFile(filepath.Join(dir, filepath.FromSlash(path)))
		return err
	})
	return files, err
}
