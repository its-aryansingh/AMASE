package main

import (
	"context"
	"runtime"
	"runtime/debug"
	"strings"

	"github.com/its-aryansingh/amase/internal/gitws"
)

type benchHost struct {
	OS          string `json:"os"`
	Arch        string `json:"arch"`
	CPU         string `json:"cpu_model"`
	LogicalCPUs int    `json:"logical_cpus"`
	Go          string `json:"go_version"`
	Commit      string `json:"commit"`
	BuildDirty  bool   `json:"build_dirty"`
}

func measureBenchHost(ctx context.Context, git gitws.Git) benchHost {
	host := benchHost{
		OS: runtime.GOOS, Arch: runtime.GOARCH, CPU: benchCPUModel(),
		LogicalCPUs: runtime.NumCPU(), Go: runtime.Version(), Commit: "unavailable",
	}
	var revision string
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, setting := range info.Settings {
			switch setting.Key {
			case "vcs.revision":
				revision = setting.Value
			case "vcs.modified":
				host.BuildDirty = setting.Value == "true"
			}
		}
	}
	// Prefer the revision recorded by go build when the binary runs from
	// outside its checkout or HEAD has advanced since compilation.
	head, err := git.Run(ctx, "", nil, "rev-parse", "--short", "HEAD")
	if head = strings.TrimSpace(head); err == nil && head != "" && strings.HasPrefix(revision, head) {
		host.Commit = head
	} else if revision != "" {
		host.Commit = revision[:min(7, len(revision))]
	} else if err == nil && head != "" {
		host.Commit = head
	}
	return host
}
