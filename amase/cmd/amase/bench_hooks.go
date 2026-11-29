package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"time"

	"github.com/its-aryansingh/amase/internal/hooks"
	"github.com/its-aryansingh/amase/internal/policy"
	amruntime "github.com/its-aryansingh/amase/internal/runtime"
)

type benchHookCall struct {
	body []byte
	want amruntime.Verdict
}

func benchHookMix(root string) ([]benchHookCall, error) {
	mix := benchMix(benchReadCalls(root), benchBenignBash(), benchBashCalls(benchEvasionCorpus[:], amruntime.Deny))
	payloads := make([]benchHookCall, 0, len(mix))
	for i, c := range mix {
		body, err := json.Marshal(struct {
			Session string          `json:"session_id"`
			Event   string          `json:"hook_event_name"`
			Tool    string          `json:"tool_name"`
			Input   json.RawMessage `json:"tool_input"`
			ID      string          `json:"tool_use_id"`
		}{c.req.SessionID, "PreToolUse", c.req.Tool, c.req.Input, fmt.Sprintf("toolu_bench_%d", i)})
		if err != nil {
			return nil, err
		}
		payloads = append(payloads, benchHookCall{body, c.want})
	}
	return payloads, nil
}

func (c benchHookCall) checkReply(r io.Reader) error {
	var reply struct {
		Hook struct {
			Decision amruntime.Verdict `json:"permissionDecision"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.NewDecoder(r).Decode(&reply); err != nil {
		return err
	}
	if reply.Hook.Decision != c.want {
		return fmt.Errorf("hook verdict = %s, want %s", reply.Hook.Decision, c.want)
	}
	return nil
}

func measureBenchHooks(ctx context.Context, clock benchClock, engine *policy.Engine, ws policy.Workspace, sizes benchSizes) (benchLatency, benchLatency, error) {
	mix, err := benchHookMix(ws.Root)
	if err != nil {
		return benchLatency{}, benchLatency{}, err
	}
	srv, err := hooks.New(hooks.Options{Engine: engine})
	if err != nil {
		return benchLatency{}, benchLatency{}, err
	}
	token, err := newServeToken()
	if err != nil {
		return benchLatency{}, benchLatency{}, err
	}
	if err := srv.Register(token, hooks.Binding{
		Repo: "bench", Task: "bench", Session: "bench-session", Workspace: ws, Turn: func() int { return 1 },
	}); err != nil {
		return benchLatency{}, benchLatency{}, err
	}
	path := "/hooks/claude/" + token
	handler := srv.Handler()
	direct := func(i int, verify bool) (time.Duration, error) {
		call := mix[i%len(mix)]
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(call.body))
		req.Header.Set("Content-Type", "application/json")
		writer := httptest.NewRecorder()
		start := clock.tick()
		handler.ServeHTTP(writer, req)
		elapsed := clock.since(start)
		if writer.Code != http.StatusOK {
			return 0, fmt.Errorf("hook returned HTTP %d", writer.Code)
		}
		if verify {
			return elapsed, call.checkReply(writer.Body)
		}
		return elapsed, nil
	}
	for i := range mix {
		if _, err := direct(i, true); err != nil {
			return benchLatency{}, benchLatency{}, fmt.Errorf("verify in-process hook mix: %w", err)
		}
	}
	inProcess, err := sampleBench(ctx, sizes.warmHook, sizes.hook, func(i int) (time.Duration, error) {
		return direct(i, false)
	})
	if err != nil {
		return inProcess, benchLatency{}, fmt.Errorf("in-process hook: %w", err)
	}
	loopback, err := measureBenchLoopback(ctx, clock, handler, path, mix, sizes)
	if err != nil {
		return inProcess, loopback, fmt.Errorf("loopback hook: %w", err)
	}
	return inProcess, loopback, nil
}

func measureBenchLoopback(ctx context.Context, clock benchClock, handler http.Handler, path string, mix []benchHookCall, sizes benchSizes) (_ benchLatency, err error) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return benchLatency{}, err
	}
	server := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second}
	served := make(chan error, 1)
	go func() { served <- server.Serve(listener) }()
	defer func() {
		closeErr, serveErr := server.Close(), <-served
		if !errors.Is(serveErr, http.ErrServerClosed) {
			err = errors.Join(err, serveErr)
		}
		err = errors.Join(err, closeErr)
	}()

	// A dedicated transport ignores proxy settings and reuses its TCP connection.
	transport := &http.Transport{}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	endpoint := "http://" + listener.Addr().String() + path
	roundTrip := func(i int, verify bool) (time.Duration, error) {
		call := mix[i%len(mix)]
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(call.body))
		if err != nil {
			return 0, err
		}
		req.Header.Set("Content-Type", "application/json")
		start := clock.tick()
		reply, err := client.Do(req)
		if err != nil {
			return 0, err
		}
		if verify && reply.StatusCode == http.StatusOK {
			err = call.checkReply(reply.Body)
		}
		_, readErr := io.Copy(io.Discard, reply.Body)
		closeErr := reply.Body.Close()
		elapsed := clock.since(start)
		if reply.StatusCode != http.StatusOK {
			return 0, fmt.Errorf("hook returned HTTP %d", reply.StatusCode)
		}
		return elapsed, errors.Join(err, readErr, closeErr)
	}
	for i := range mix {
		if _, err := roundTrip(i, true); err != nil {
			return benchLatency{}, fmt.Errorf("verify loopback hook mix: %w", err)
		}
	}
	return sampleBench(ctx, sizes.warmLoopback, sizes.loopback, func(i int) (time.Duration, error) {
		return roundTrip(i, false)
	})
}
