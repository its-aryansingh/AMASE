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
	endpoint    *url.URL
	file        string
	stdout      bool
	content     bool
	newExporter func(io.Writer) (telemetry.Exporter, string, error)
}

var errOTelStartup = errors.New("OTel startup failed")

type otelStartupError struct {
	err error
}

func (e otelStartupError) Error() string        { return e.err.Error() }
func (e otelStartupError) Unwrap() error        { return e.err }
func (e otelStartupError) Is(target error) bool { return target == errOTelStartup }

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
	if !o.enabled() {
		return withOTel, nil
	}

	exporter, sink, err := o.buildExporter(*stdout)
	if err == nil && exporter == nil {
		err = errors.New("OTel exporter was not constructed")
	}
	if err != nil {
		ctx, cancel := context.WithTimeout(context.Background(), daemonShutdownTimeout)
		defer cancel()
		return nil, otelStartupError{err: errors.Join(err, d.Close(ctx))}
	}
	if o.stdout && o.newExporter == nil {
		*stdout = stderr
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

func (o otelOptions) enabled() bool {
	return o.endpoint != nil || o.file != "" || o.stdout || o.newExporter != nil
}

func (o otelOptions) buildExporter(stdout io.Writer) (telemetry.Exporter, string, error) {
	if o.newExporter != nil {
		return o.newExporter(stdout)
	}
	switch {
	case o.endpoint != nil:
		if _, err := url.JoinPath(o.endpoint.String(), "v1", "traces"); err != nil {
			return nil, "", fmt.Errorf("build OTLP traces URL: %w", err)
		}
		return telemetry.NewOTLPHTTP(o.endpoint.String(), nil), fmt.Sprintf("OTLP/HTTP at %s://%s", o.endpoint.Scheme, o.endpoint.Host), nil
	case o.file != "":
		exporter, err := telemetry.NewFile(o.file)
		if err != nil {
			return nil, "", err
		}
		return exporter, fmt.Sprintf("file %q", o.file), nil
	case o.stdout:
		if stdout == nil {
			return nil, "", errors.New("OTel stdout writer is nil")
		}
		return telemetry.NewStdout(stdout), "stdout", nil
	default:
		return nil, "", nil
	}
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
