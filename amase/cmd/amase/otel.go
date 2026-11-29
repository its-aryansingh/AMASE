package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/its-aryansingh/amase/internal/store"
	"github.com/its-aryansingh/amase/internal/telemetry"
)

type otelOptions struct {
	endpoint *url.URL
	file     string
	stdout   bool
	content  bool
}

func (o *otelOptions) parseFlags(fs *flag.FlagSet, args []string) error {
	var endpoint, file *string
	fs.Func("otel-endpoint", "export traces to an OTLP/HTTP JSON collector base `URL`", func(s string) error {
		endpoint = &s
		return nil
	})
	fs.Func("otel-file", "append OTLP JSON traces to `PATH`", func(s string) error {
		file = &s
		return nil
	})
	fs.BoolVar(&o.stdout, "otel-stdout", false, "write OTLP JSON traces to stdout and diagnostics to stderr")
	fs.BoolVar(&o.content, "otel-content", false, "include journaled prompts, assistant text, and tool input and output in traces")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if (endpoint != nil && (file != nil || o.stdout)) || (file != nil && o.stdout) {
		return errors.New("use at most one of --otel-endpoint, --otel-file, and --otel-stdout")
	}
	if endpoint != nil {
		u, err := parseOTelEndpoint(*endpoint)
		if err != nil {
			return err
		}
		o.endpoint = u
	}
	if file != nil {
		if strings.TrimSpace(*file) == "" {
			return errors.New("--otel-file requires a nonempty path")
		}
		o.file = *file
	}
	return nil
}

func parseOTelEndpoint(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && !strings.HasSuffix(u.Host, ":") {
		port := u.Port()
		if _, err := strconv.ParseUint(port, 10, 16); port == "" || err == nil {
			return u, nil
		}
	}
	// Parser errors can contain the original URL, including credentials.
	return nil, errors.New("--otel-endpoint requires an absolute HTTP or HTTPS URL with a valid host and port")
}

type otelDaemon struct {
	*daemon
	stopOTel func()
}

func (o otelOptions) openDaemon(opts daemonOptions, stdout *io.Writer, stderr io.Writer, warn func(string, ...any)) (*otelDaemon, error) {
	d, err := newDaemon(opts)
	if err != nil {
		return nil, err
	}
	withOTel := &otelDaemon{daemon: d}
	var exporter telemetry.Exporter
	var sink string
	switch {
	case o.endpoint != nil:
		exporter = telemetry.NewOTLPHTTP(o.endpoint.String(), nil)
		sink = fmt.Sprintf("OTLP/HTTP at %s://%s", o.endpoint.Scheme, o.endpoint.Host)
	case o.file != "":
		exporter, err = telemetry.NewFile(o.file)
		if err != nil {
			warn("OTel: %s", runLine(err.Error()))
			return withOTel, nil
		}
		sink = fmt.Sprintf("file %q", o.file)
	case o.stdout:
		exporter = telemetry.NewStdout(*stdout)
		*stdout = stderr
		sink = "stdout"
	default:
		return withOTel, nil
	}

	warn("OTel traces: %s", sink)
	b := telemetry.NewBuilder(telemetry.Options{ServiceName: "amase", ServiceVersion: version, Content: o.content})
	// A fresh daemon exports new work once, even when the state directory already has a journal.
	from := d.Store.LastSeq()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := telemetry.Run(ctx, func(uint64) (<-chan store.Committed, func()) {
			return d.Store.Subscribe(from)
		}, b, exporter, 250*time.Millisecond); err != nil {
			warn("OTel: %s", runLine(err.Error()))
		}
	}()
	withOTel.stopOTel = func() {
		cancel()
		<-done
	}
	return withOTel, nil
}

func (d *otelDaemon) Close(ctx context.Context) error {
	if d.stopOTel == nil {
		return d.daemon.Close(ctx)
	}
	// The workspace publishes final events as its sessions drain. Its close is
	// safe to repeat, so daemon.Close can retain ownership of all cleanup.
	workspaceErr := d.Workspace.Close(ctx)
	d.stopOTel()
	if err := d.daemon.Close(ctx); err != nil {
		return err
	}
	if workspaceErr != nil {
		return fmt.Errorf("close workspace: %w", workspaceErr)
	}
	return nil
}
