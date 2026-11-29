package telemetry

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/its-aryansingh/amase/internal/event"
)

const (
	maxErrorBody = 1024
	maxAckBody   = 64 << 10
)

// PartialSuccessError reports an OTLP HTTP 2xx acknowledgment indicating that
// the collector rejected one or more spans in the batch.
type PartialSuccessError struct {
	RejectedSpans int64
	Message       string
}

func (e *PartialSuccessError) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("OTLP traces partially accepted: %d spans rejected: %s", e.RejectedSpans, e.Message)
	}
	return fmt.Sprintf("OTLP traces partially accepted: %d spans rejected", e.RejectedSpans)
}

type httpExporter struct {
	client   *http.Client
	url      string
	urlError error
	scrubber *strings.Replacer
}

func NewOTLPHTTP(endpoint string, client *http.Client) Exporter {
	tracesURL, err := url.JoinPath(endpoint, "v1", "traces")
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	// Surface redirects as non-2xx responses and avoid forwarding telemetry to a different URL.
	configured := *client
	configured.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	scrubber := buildURLScrubber(endpoint, tracesURL)
	if err != nil {
		err = sanitizeError(err, scrubber)
	}
	return &httpExporter{client: &configured, url: tracesURL, urlError: err, scrubber: scrubber}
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
		return fmt.Errorf("create OTLP traces request: %w", sanitizeError(err, e.scrubber))
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := e.client.Do(req)
	if err != nil {
		return fmt.Errorf("post OTLP traces: %w", sanitizeError(err, e.scrubber))
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return e.non2xxError(resp, o.Content)
	}
	return e.decodeAck(resp.Body, o.Content)
}

func (e *httpExporter) non2xxError(resp *http.Response, captureContent bool) error {
	if !captureContent {
		if _, readErr := io.Copy(io.Discard, io.LimitReader(resp.Body, maxErrorBody)); readErr != nil {
			return fmt.Errorf("OTLP traces returned HTTP %d (response body omitted): %w", resp.StatusCode, sanitizeError(readErr, e.scrubber))
		}
		if statusText := http.StatusText(resp.StatusCode); statusText != "" {
			return fmt.Errorf("OTLP traces returned HTTP %d (%s, response body omitted)", resp.StatusCode, statusText)
		}
		return fmt.Errorf("OTLP traces returned HTTP %d (response body omitted)", resp.StatusCode)
	}
	prefix, readErr := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
	prefixText := string(prefix)
	if e.scrubber != nil {
		prefixText = e.scrubber.Replace(prefixText)
	}
	if readErr != nil {
		return fmt.Errorf("OTLP traces returned HTTP %d, body prefix %q: %w", resp.StatusCode, prefixText, sanitizeError(readErr, e.scrubber))
	}
	return fmt.Errorf("OTLP traces returned HTTP %d, body prefix %q", resp.StatusCode, prefixText)
}

func (e *httpExporter) decodeAck(body io.Reader, captureContent bool) error {
	raw, err := io.ReadAll(io.LimitReader(body, maxAckBody+1))
	if err != nil {
		return fmt.Errorf("read OTLP traces acknowledgment: %w", sanitizeError(err, e.scrubber))
	}
	if len(raw) > maxAckBody {
		return fmt.Errorf("OTLP traces acknowledgment exceeded %d bytes", maxAckBody)
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil
	}
	var ack exportTraceResponse
	if err := json.Unmarshal(trimmed, &ack); err != nil {
		if captureContent {
			return fmt.Errorf("decode OTLP traces acknowledgment: %w", err)
		}
		return errors.New("decode OTLP traces acknowledgment: invalid JSON response")
	}
	ps := ack.PartialSuccess
	if ps == nil {
		ps = ack.PartialSuccessSnake
	}
	if ps == nil {
		return nil
	}
	rejected := int64(ps.RejectedSpans)
	if rejected == 0 {
		rejected = int64(ps.RejectedSpansSnake)
	}
	if rejected <= 0 {
		return nil
	}
	var msg string
	if captureContent {
		rawMsg := ps.ErrorMessage
		if rawMsg == "" {
			rawMsg = ps.ErrorMessageSnake
		}
		if rawMsg != "" {
			if e.scrubber != nil {
				rawMsg = e.scrubber.Replace(rawMsg)
			}
			msg = event.Clip(rawMsg, 512)
		}
	}
	return &PartialSuccessError{RejectedSpans: rejected, Message: msg}
}

func (*httpExporter) Close(context.Context) error { return nil }

type exportTraceResponse struct {
	PartialSuccess      *partialSuccessWire `json:"partialSuccess"`
	PartialSuccessSnake *partialSuccessWire `json:"partial_success"`
}

type partialSuccessWire struct {
	RejectedSpans      otlpInt64 `json:"rejectedSpans"`
	RejectedSpansSnake otlpInt64 `json:"rejected_spans"`
	ErrorMessage       string    `json:"errorMessage"`
	ErrorMessageSnake  string    `json:"error_message"`
}

type otlpInt64 int64

func (n *otlpInt64) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*n = 0
		return nil
	}
	if len(trimmed) >= 2 && trimmed[0] == '"' && trimmed[len(trimmed)-1] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return errors.New("invalid int64 string")
		}
		if s == "" {
			*n = 0
			return nil
		}
		v, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return errors.New("invalid int64 value")
		}
		*n = otlpInt64(v)
		return nil
	}
	v, err := strconv.ParseInt(string(trimmed), 10, 64)
	if err != nil {
		return errors.New("invalid int64 value")
	}
	*n = otlpInt64(v)
	return nil
}

type redactedError struct {
	msg string
	err error
}

func (e *redactedError) Error() string { return e.msg }
func (e *redactedError) Unwrap() error { return e.err }
func (e *redactedError) Timeout() bool {
	var t interface{ Timeout() bool }
	return errors.As(e.err, &t) && t.Timeout()
}

func redactURLString(raw string) string {
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "[invalid URL]"
	}
	u.User = nil
	u.RawQuery = ""
	u.ForceQuery = false
	u.Fragment = ""
	u.RawFragment = ""
	return u.String()
}

func buildURLScrubber(rawURLs ...string) *strings.Replacer {
	var pairs []string
	seen := make(map[string]struct{})
	add := func(oldVal, newVal string) {
		if oldVal == "" {
			return
		}
		if _, exists := seen[oldVal]; exists {
			return
		}
		seen[oldVal] = struct{}{}
		pairs = append(pairs, oldVal, newVal)
	}
	for _, raw := range rawURLs {
		if raw == "" {
			continue
		}
		safe := redactURLString(raw)
		add(raw, safe)
		u, err := url.Parse(raw)
		if err != nil {
			continue
		}
		add(u.Redacted(), safe)
		add(u.String(), safe)
		if u.RawQuery != "" {
			add("?"+u.RawQuery, "")
			if len(u.RawQuery) >= 3 {
				add(u.RawQuery, "[redacted-query]")
			}
		}
		if frag := u.EscapedFragment(); frag != "" {
			add("#"+frag, "")
		}
		if u.User != nil {
			add(u.User.String()+"@", "")
			if _, hasPW := u.User.Password(); hasPW {
				add(u.User.String(), "[redacted-userinfo]")
			}
			if name := u.User.Username(); name != "" {
				add(name+":xxxxx@", "")
				add(name+"@", "")
			}
			if pw, ok := u.User.Password(); ok && len(pw) >= 4 {
				add(pw, "[redacted]")
			}
		}
	}
	if len(pairs) == 0 {
		return nil
	}
	return strings.NewReplacer(pairs...)
}

func sanitizeError(err error, scrubbers ...*strings.Replacer) error {
	if err == nil {
		return nil
	}
	if ue, ok := err.(*url.Error); ok {
		innerScrubbers := scrubbers
		if ue.URL != "" {
			if extra := buildURLScrubber(ue.URL); extra != nil {
				innerScrubbers = append(append([]*strings.Replacer(nil), scrubbers...), extra)
			}
		}
		return &url.Error{
			Op:  ue.Op,
			URL: redactURLString(ue.URL),
			Err: sanitizeError(ue.Err, innerScrubbers...),
		}
	}
	msg := err.Error()
	scrubbed := msg
	for _, s := range scrubbers {
		if s != nil {
			scrubbed = s.Replace(scrubbed)
		}
	}
	if scrubbed != msg {
		return &redactedError{msg: scrubbed, err: err}
	}
	return err
}
