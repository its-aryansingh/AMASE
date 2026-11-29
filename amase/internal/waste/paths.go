package waste

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type transcriptFile struct {
	path string
	info fs.FileInfo
}

// TranscriptPaths expands directories in lexical order and keeps the first
// path to each physical file in the user's argument order.
func TranscriptPaths(ctx context.Context, args []string) ([]string, error) {
	discover := len(args) == 0
	if discover {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		args = []string{filepath.Join(home, ".claude", "projects")}
	}
	var paths []string
	var seen []fs.FileInfo
	for _, arg := range args {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		path, err := expandHome(arg)
		if err != nil {
			return nil, err
		}
		info, err := os.Stat(path)
		if discover && errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}

		var found []transcriptFile
		switch {
		case info.IsDir():
			found, err = directoryTranscripts(ctx, path)
		case info.Mode().IsRegular() && !discover:
			found = []transcriptFile{{path: path, info: info}}
		default:
			return nil, fmt.Errorf("%q: expected a transcript file or directory", path)
		}
		if err != nil {
			return nil, err
		}
		for _, candidate := range found {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if !slices.ContainsFunc(seen, func(prior fs.FileInfo) bool { return os.SameFile(prior, candidate.info) }) {
				seen = append(seen, candidate.info)
				paths = append(paths, candidate.path)
			}
		}
	}
	return paths, nil
}

func expandHome(arg string) (string, error) {
	if arg == "~" || strings.HasPrefix(arg, "~/") || strings.HasPrefix(arg, "~\\") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(home, strings.TrimLeft(arg[1:], "/\\")), nil
	}
	return filepath.Clean(arg), nil
}

func directoryTranscripts(ctx context.Context, root string) ([]transcriptFile, error) {
	// WalkDir won't follow symlinks inside a tree. An explicitly named
	// directory may itself be an alias.
	info, err := os.Lstat(root)
	if err != nil {
		return nil, err
	}
	resolved := root
	if info.Mode()&fs.ModeSymlink != 0 {
		resolved, err = filepath.EvalSymlinks(root)
		if err != nil {
			return nil, err
		}
	}
	var paths []transcriptFile
	err = filepath.WalkDir(resolved, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if entry.Type().IsRegular() && filepath.Ext(path) == ".jsonl" {
			info, err := entry.Info()
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(resolved, path)
			if err != nil {
				return err
			}
			paths = append(paths, transcriptFile{path: filepath.Join(root, rel), info: info})
		}
		return nil
	})
	slices.SortFunc(paths, func(a, b transcriptFile) int { return strings.Compare(a.path, b.path) })
	return paths, err
}
