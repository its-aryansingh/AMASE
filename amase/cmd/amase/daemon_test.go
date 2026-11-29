package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/its-aryansingh/amase/internal/broker"
	"github.com/its-aryansingh/amase/internal/hooks"
	"github.com/its-aryansingh/amase/internal/paths"
	"github.com/its-aryansingh/amase/internal/policy"
	"github.com/its-aryansingh/amase/internal/runtime"
	"github.com/its-aryansingh/amase/internal/store"
)

func TestDaemonLoopbackAndLedger(t *testing.T) {
	layout := paths.Layout{Root: t.TempDir()}
	d, err := newDaemon(daemonOptions{Layout: layout})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := d.Close(ctx); err != nil {
			t.Error(err)
		}
	})

	u, err := url.Parse(d.HookURL)
	if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.Port() == "" ||
		d.Hooks == nil || d.Receipts == nil || d.http.ReadHeaderTimeout != 5*time.Second {
		t.Fatalf("unexpected hook wiring: %q, %v", d.HookURL, err)
	}
	ws := policy.Workspace{Root: t.TempDir()}
	token := hooks.NewToken()
	if err := d.Hooks.Register(token, hooks.Binding{Task: "task", Session: "session", Workspace: ws}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	hookURL := d.HookURL + "/hooks/claude/" + token
	body, err := postRunHook(ctx, hookURL, "session", "PreToolUse", "call")
	if err != nil || !strings.Contains(body, `"permissionDecision":"allow"`) {
		t.Fatalf("hook reply=%q err=%v", body, err)
	}
	gate := d.Broker.Gate(broker.Binding{Task: "task", Workspace: ws, Hooked: true})
	if got := gate.Decide(ctx, runtime.ApprovalRequest{SessionID: "session", CallID: "call",
		Tool: "Bash", Command: "echo check", Source: runtime.SourceCanUseTool}); got.Verdict != runtime.Allow {
		t.Fatalf("broker decision = %+v", got)
	}

	// With no terminal notifier, an API consumer can still resolve approvals.
	decision := make(chan runtime.Decision, 1)
	go func() {
		decision <- gate.Decide(ctx, runtime.ApprovalRequest{SessionID: "session", CallID: "api",
			Tool: "customTool", Source: runtime.SourceCanUseTool})
	}()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for len(d.Broker.Pending()) == 0 {
		select {
		case <-tick.C:
		case <-ctx.Done():
			t.Fatal("approval never became pending")
		}
	}
	if err := d.Broker.Resolve(d.Broker.Pending()[0].ID, true, "approved by test API", "human"); err != nil {
		t.Fatal(err)
	}
	if got := <-decision; got.Verdict != runtime.Allow || got.DecidedBy != "human" {
		t.Fatalf("resolved decision = %+v", got)
	}
	if err := d.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if d.Store.State().Daemon.Running {
		t.Fatal("shutdown was not recorded")
	}
	if _, err := postRunHook(ctx, hookURL, "session", "PreToolUse", "after-close"); err == nil {
		t.Fatal("hook server still accepts traffic after Close")
	}
	got, err := verifyLedger(layout)
	if err != nil || !got.OK || got.Records != 2 || got.Tip == "" {
		t.Fatalf("receipt verification=%+v err=%v", got, err)
	}
	original, err := os.ReadFile(layout.Receipts())
	if err != nil {
		t.Fatal(err)
	}
	tampered := bytes.Replace(original, []byte(`"verdict":"allow"`), []byte(`"verdict":"deny"`), 1)
	if bytes.Equal(original, tampered) {
		t.Fatal("fixture contains no receipt verdict to tamper with")
	}
	if err := os.WriteFile(layout.Receipts(), tampered, 0o600); err != nil {
		t.Fatal(err)
	}
	got, err = verifyLedger(layout)
	if err != nil || got.OK || got.BreakAt != 1 {
		t.Fatalf("tampered ledger verification=%+v err=%v", got, err)
	}

	if _, err := newDaemon(daemonOptions{Layout: layout}); !errors.Is(err, store.ErrCorrupt) {
		t.Fatalf("reopen corrupt ledger error = %v", err)
	}
}

func TestDaemonClosesStoreOnInvalidAdapter(t *testing.T) {
	layout := paths.Layout{Root: t.TempDir()}
	_, err := newDaemon(daemonOptions{
		Layout: layout, Adapters: map[runtime.Harness]runtime.Adapter{
			runtime.Codex: availableAdapters()[runtime.Claude],
		},
	})
	if err == nil || !strings.Contains(err.Error(), "invalid adapter") {
		t.Fatalf("newDaemon error = %v", err)
	}
	d, err := newDaemon(daemonOptions{Layout: layout})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if got := d.Store.State().Daemon.PrevShutdown; got != "clean" {
		t.Errorf("previous shutdown = %q, want clean", got)
	}
	if err := d.Close(ctx); err != nil {
		t.Fatal(err)
	}
}

func postRunHook(ctx context.Context, hookURL, session, name, call string) (string, error) {
	payload, err := json.Marshal(map[string]any{
		"session_id": session, "hook_event_name": name, "tool_use_id": call, "tool_name": "Bash",
		"tool_input": map[string]string{"command": "echo check"}, "tool_response": "check",
	})
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, hookURL, bytes.NewReader(payload))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %s: %s", resp.Status, body)
	}
	return string(body), nil
}
