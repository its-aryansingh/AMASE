package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/its-aryansingh/amase/internal/broker"
	"github.com/its-aryansingh/amase/internal/gitws"
	"github.com/its-aryansingh/amase/internal/hooks"
	"github.com/its-aryansingh/amase/internal/paths"
	"github.com/its-aryansingh/amase/internal/policy"
	"github.com/its-aryansingh/amase/internal/runtime"
	"github.com/its-aryansingh/amase/internal/runtime/claude"
	"github.com/its-aryansingh/amase/internal/runtime/codex"
	"github.com/its-aryansingh/amase/internal/store"
	"github.com/its-aryansingh/amase/internal/workspace"
	"github.com/its-aryansingh/toolgate/ledger"
)

const daemonShutdownTimeout = 15 * time.Second

type daemonOptions struct {
	Layout          paths.Layout
	Policy          policy.Workspace
	ApprovalTimeout time.Duration
	Notify          func(broker.Pending)
	// A nil registry uses the adapters shipped with this build.
	Adapters map[runtime.Harness]runtime.Adapter
}

type daemon struct {
	Layout    paths.Layout
	Store     *store.Store
	Workspace *workspace.Manager
	Git       *gitws.Manager
	Broker    *broker.Broker
	Hooks     *hooks.Server
	HookURL   string
	Receipts  *hooks.ReceiptSet

	lock     *os.File
	http     *http.Server
	httpDone chan struct{}
	httpErr  error // published by closing httpDone
}

func availableAdapters() map[runtime.Harness]runtime.Adapter {
	return map[runtime.Harness]runtime.Adapter{runtime.Claude: &claude.Adapter{}, runtime.Codex: &codex.Adapter{}}
}

func newDaemon(opts daemonOptions) (_ *daemon, err error) {
	layout := opts.Layout
	if layout.Root == "" {
		layout.Root, err = paths.StateDir()
		if err != nil {
			return nil, err
		}
	}
	layout.Root, err = filepath.Abs(layout.Root)
	if err != nil {
		return nil, fmt.Errorf("resolve state path: %w", err)
	}
	if opts.Policy.Home == "" {
		opts.Policy.Home, err = os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("resolve policy home: %w", err)
		}
	}
	if opts.Adapters == nil {
		opts.Adapters = availableAdapters()
	}

	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("listen for hooks: %w", err)
	}
	d := &daemon{Layout: layout, Receipts: hooks.NewReceiptSet()}
	defer func() {
		if err != nil {
			ctx, cancel := context.WithTimeout(context.Background(), daemonShutdownTimeout)
			defer cancel()
			err = errors.Join(err, listener.Close(), d.Close(ctx))
		}
	}()

	// Two writers on one state directory would interleave sequence numbers
	// and break both hash chains, so the lock spans store open to close.
	if err = os.MkdirAll(layout.Root, 0o700); err != nil {
		return nil, fmt.Errorf("create state directory: %w", err)
	}
	if d.lock, err = lockFile(filepath.Join(layout.Root, "daemon.lock")); err != nil {
		if errors.Is(err, errStateLocked) {
			return nil, fmt.Errorf("another amase daemon is using %s; stop it or set AMASE_HOME to a different directory", layout.Root)
		}
		return nil, fmt.Errorf("lock state directory: %w", err)
	}
	d.Store, _, err = store.Open(store.Options{Layout: layout, Version: version})
	if err != nil {
		return nil, fmt.Errorf("open state: %w", err)
	}
	engine := policy.NewEngine()
	d.Hooks, err = hooks.New(hooks.Options{
		Engine: engine, Recorder: d.Store, Receipts: d.Receipts,
		Attrition: hooks.DetectAttrition, Pinner: hooks.NewPinner(nil),
	})
	if err != nil {
		return nil, err
	}
	d.Broker, err = broker.New(broker.Options{
		Engine: engine, Recorder: d.Store, Receipts: d.Receipts,
		Timeout: opts.ApprovalTimeout, Notify: opts.Notify,
	})
	if err != nil {
		return nil, err
	}
	d.Git = gitws.NewManager(layout.Worktrees(), layout.NoHooks())
	d.Workspace, err = workspace.New(workspace.Options{
		Store: d.Store, Git: d.Git,
		Broker: d.Broker, Hooks: d.Hooks, HookPort: listener.Addr().(*net.TCPAddr).Port,
		Adapters: opts.Adapters, Policy: opts.Policy,
	})
	if err != nil {
		return nil, err
	}

	d.HookURL = "http://" + listener.Addr().String()
	d.http = &http.Server{Handler: d.Hooks.Handler(), ReadHeaderTimeout: 5 * time.Second}
	d.httpDone = make(chan struct{})
	go func() {
		defer close(d.httpDone)
		if err := d.http.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
			d.httpErr = err
		}
	}()
	return d, nil
}

// Close settles approvals and drains sessions before stopping hooks and
// flushing the event and receipt journals. It is safe to retry after a timeout.
func (d *daemon) Close(ctx context.Context) error {
	var result error
	if d.Workspace != nil {
		if err := d.Workspace.Close(ctx); err != nil {
			result = fmt.Errorf("close workspace: %w", err)
		}
	} else if d.Broker != nil {
		d.Broker.Close()
	}
	if d.http != nil {
		if err := d.http.Shutdown(ctx); err != nil {
			result = errors.Join(result, fmt.Errorf("shutdown hooks: %w", err), d.http.Close())
		}
		// Shutdown (or Close) has stopped the listener and unblocked Serve.
		<-d.httpDone
		if d.httpErr != nil {
			result = errors.Join(result, fmt.Errorf("serve hooks: %w", d.httpErr))
		}
	}
	var storeErr error
	if d.Store != nil {
		storeErr = d.Store.Close(ctx)
		result = errors.Join(result, storeErr)
	}
	// Release only once the journals are closed; after a timeout the lock
	// stays held so a retry, or process exit, releases it.
	if d.lock != nil && storeErr == nil {
		result = errors.Join(result, d.lock.Close())
		d.lock = nil
	}
	return result
}

var errStateLocked = errors.New("state directory is locked")

func verifyLedger(layout paths.Layout) (ledger.VerifyResult, error) {
	f, err := os.Open(layout.Receipts())
	if err != nil {
		return ledger.VerifyResult{}, err
	}
	defer f.Close()
	return ledger.Verify(f)
}
