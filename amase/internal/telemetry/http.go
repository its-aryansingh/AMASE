package telemetry

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

type httpExporter struct {
	client   *http.Client
	url      string
	urlError error
}

func NewOTLPHTTP(endpoint string, client *http.Client) Exporter {
	tracesURL, err := url.JoinPath(endpoint, "v1", "traces")
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	// Surface redirects as non-2xx responses and avoid forwarding telemetry to a different URL.
	configured := *client
	configured.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &httpExporter{client: &configured, url: tracesURL, urlError: err}
}

func (e *httpExporter) Export(ctx context.Context, spans []Span) error {
	return e.export(ctx, Options{}, spans)
}

func (e *httpExporter) export(ctx context.Context, o Options, spans []Span) error {
	if len(spans) == 0 {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if e.urlError != nil {
		return fmt.Errorf("build OTLP traces URL: %w", e.urlError)
	}
	payload, err := Encode(o, spans)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.url, bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("create OTLP traces request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := e.client.Do(req)
	if err != nil {
		return fmt.Errorf("post OTLP traces: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		const maxErrorBody = 1024
		prefix, readErr := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
		if readErr != nil {
			return fmt.Errorf("OTLP traces returned HTTP %d, body prefix %q: %w", resp.StatusCode, prefix, readErr)
		}
		return fmt.Errorf("OTLP traces returned HTTP %d, body prefix %q", resp.StatusCode, prefix)
	}
	// Reading a small acknowledgment to EOF lets the transport reuse its connection.
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return nil
}

func (*httpExporter) Close(context.Context) error { return nil }
