package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"os/signal"
	"strings"

	"github.com/its-aryansingh/amase/internal/waste"
)

func cmdWaste(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("waste", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", false, "emit the versioned JSON report")
	limit := fs.Int("limit", 0, "analyse only the last N discovered paths (0 means all)")
	threshold := fs.Float64("threshold", 0, "exit 1 when the mean post-signal fraction exceeds this value in [0,1]")
	fs.IntVar(limit, "n", 0, "alias for --limit")
	fs.Float64Var(threshold, "t", 0, "alias for --threshold")
	var verbose bool
	fs.BoolVar(&verbose, "verbose", false, "show signal locations and individual cache rewrite estimates")
	fs.BoolVar(&verbose, "v", false, "alias for --verbose")
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "usage: amase waste [flags] [transcript.jsonl | directory] ...")
		fmt.Fprintln(fs.Output(), "With no paths, discover transcripts under ~/.claude/projects.")
		fs.PrintDefaults()
	}
	flags, inputs := wasteArgs(args)
	// Let flag recognize help, then print usage once to the appropriate stream.
	usage := fs.Usage
	fs.Usage = func() {}
	if err := fs.Parse(flags); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fs.SetOutput(stdout)
			usage()
			return exitOK
		}
		usage()
		return exitUsage
	}
	hasThreshold := false
	fs.Visit(func(f *flag.Flag) { hasThreshold = hasThreshold || f.Name == "threshold" || f.Name == "t" })
	if *limit < 0 {
		return wasteError(stderr, "--limit must be nonnegative")
	}
	if math.IsNaN(*threshold) || *threshold < 0 || *threshold > 1 {
		return wasteError(stderr, "--threshold must be a fraction in [0,1]")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	paths, err := waste.TranscriptPaths(ctx, inputs)
	if err != nil {
		return wasteError(stderr, err.Error())
	}
	if len(paths) == 0 {
		return wasteError(stderr, "no transcripts found. Pass a transcript path or check ~/.claude/projects")
	}
	if *limit > 0 && *limit < len(paths) {
		paths = paths[len(paths)-*limit:]
	}
	report, err := waste.Audit(ctx, paths)
	if err != nil {
		return wasteError(stderr, err.Error())
	}
	if err := ctx.Err(); err != nil {
		return wasteError(stderr, err.Error())
	}
	if *asJSON {
		encoder := json.NewEncoder(stdout)
		encoder.SetIndent("", "  ")
		err = encoder.Encode(report)
	} else {
		err = waste.WriteText(stdout, report, verbose)
	}
	if err != nil {
		return wasteError(stderr, err.Error())
	}
	if mean := report.Summary.MeanFraction; hasThreshold && mean != nil && *mean > *threshold {
		if !*asJSON {
			fmt.Fprintf(stderr, "amase waste: mean post-signal fraction %.6g exceeds threshold %.6g\n", *mean, *threshold)
		}
		return exitCheck
	}
	return exitOK
}

// Keep Python's interspersed flag syntax while using the standard flag parser.
func wasteArgs(args []string) (flags, inputs []string) {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			return flags, append(inputs, args[i+1:]...)
		}
		if arg == "-" || !strings.HasPrefix(arg, "-") {
			inputs = append(inputs, arg)
			continue
		}
		flags = append(flags, arg)
		switch arg {
		case "--limit", "-limit", "-n", "--n", "--threshold", "-threshold", "-t", "--t":
			if i+1 < len(args) {
				i++
				flags = append(flags, args[i])
			}
		}
	}
	return flags, inputs
}

func wasteError(stderr io.Writer, message string) int {
	fmt.Fprintf(stderr, "amase waste: %s\n", message)
	return exitUsage
}
