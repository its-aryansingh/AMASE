package telemetry

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "update the OTLP trace golden fixture")

func TestEncodeGolden(t *testing.T) {
	o := Options{ServiceName: "fixture-service", ServiceVersion: "fixture-version"}
	spans := build(NewBuilder(o), traceFixture())
	payload, err := Encode(o, spans)
	if err != nil {
		t.Fatal(err)
	}
	checkTraceSchema(t, payload, 2)
	var pretty bytes.Buffer
	if err := json.Indent(&pretty, payload, "", "  "); err != nil {
		t.Fatal(err)
	}
	pretty.WriteByte('\n')
	path := filepath.Join("testdata", "golden-trace.json")
	if *update {
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, pretty.Bytes(), 0644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(pretty.Bytes(), want) {
		t.Fatalf("OTLP JSON differs from %s\n%s", path, pretty.Bytes())
	}
}

func TestContentOptIn(t *testing.T) {
	for _, tc := range []struct {
		name            string
		capture, encode bool
		wantVisible     bool
	}{
		{name: "both default off"},
		{name: "off at source", encode: true},
		{name: "off at encoding", capture: true},
		{name: "explicit opt-in", capture: true, encode: true, wantVisible: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spans := build(NewBuilder(Options{Content: tc.capture}), traceFixture())
			for _, s := range spans {
				for _, a := range s.Attributes {
					if !tc.capture && isContentAttribute(a.Key) {
						t.Errorf("builder retained content with capture off: %s", a.Key)
					}
				}
			}
			payload, err := Encode(Options{Content: tc.encode}, spans)
			if err != nil {
				t.Fatal(err)
			}
			for _, secret := range []string{turnPrompt, modelText, toolInput, toolOutput} {
				if bytes.Contains(payload, []byte(secret)) != tc.wantVisible {
					t.Errorf("unexpected visibility for %q in payload", secret)
				}
			}
			for _, secret := range []string{taskPrompt, policyText} {
				if bytes.Contains(payload, []byte(secret)) {
					t.Errorf("unrelated content made it into the payload: %q", secret)
				}
			}
		})
	}
}

func TestEncodeBoolAndEmpty(t *testing.T) {
	spans := build(NewBuilder(Options{}), traceFixture())
	value := false
	spans[0].Attributes = append(spans[0].Attributes, Attribute{"fixture.flag", Value{Bool: &value}})
	payload, err := Encode(Options{}, spans)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(payload, []byte(`{"key":"fixture.flag","value":{"boolValue":false}}`)) {
		t.Errorf("false Boolean did not encode as an OTLP Boolean: %s", payload)
	}
	if empty, err := Encode(Options{}, nil); err != nil || string(empty) != `{"resourceSpans":[]}` {
		t.Errorf("empty request = %s, %v", empty, err)
	}
}

// Decode required wire fields independently from the encoder types; a Go round trip using the same tags would miss type mismatches.
func checkTraceSchema(t *testing.T, payload []byte, wantSpans int) {
	t.Helper()
	type attrs struct {
		Attributes []struct {
			Key   string                     `json:"key"`
			Value map[string]json.RawMessage `json:"value"`
		} `json:"attributes"`
	}
	type schemaSpan struct {
		TraceID string `json:"traceId"`
		SpanID  string `json:"spanId"`
		Parent  string `json:"parentSpanId"`
		Name    string `json:"name"`
		Kind    int    `json:"kind"`
		Start   string `json:"startTimeUnixNano"`
		End     string `json:"endTimeUnixNano"`
		Status  struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"status"`
		Events []struct {
			Name string `json:"name"`
			Time string `json:"timeUnixNano"`
			attrs
		} `json:"events"`
		attrs
	}
	var dst struct {
		Resources []struct {
			Resource attrs `json:"resource"`
			Scopes   []struct {
				Scope struct {
					Name string `json:"name"`
				} `json:"scope"`
				Spans []schemaSpan `json:"spans"`
			} `json:"scopeSpans"`
		} `json:"resourceSpans"`
	}
	dec := json.NewDecoder(bytes.NewReader(payload))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&dst); err != nil {
		t.Fatal(err)
	}
	if len(dst.Resources) != 1 || len(dst.Resources[0].Scopes) != 1 || len(dst.Resources[0].Resource.Attributes) == 0 {
		t.Fatal("missing resource or scope")
	}
	scope := dst.Resources[0].Scopes[0]
	if scope.Scope.Name == "" || len(scope.Spans) != wantSpans {
		t.Fatalf("scope %q has %d spans, want %d", scope.Scope.Name, len(scope.Spans), wantSpans)
	}
	traceID, spanID := regexp.MustCompile(`^[0-9a-f]{32}$`), regexp.MustCompile(`^[0-9a-f]{16}$`)
	for _, s := range scope.Spans {
		if s.Name == "" || s.Kind <= 0 || !traceID.MatchString(s.TraceID) || !spanID.MatchString(s.SpanID) || (s.Parent != "" && !spanID.MatchString(s.Parent)) {
			t.Fatalf("invalid wire span identity: %+v", s)
		}
		start, end := schemaTime(t, s.Start), schemaTime(t, s.End)
		if end < start || s.Status.Code < 0 || s.Status.Code > 2 {
			t.Fatalf("invalid span time or status: %+v", s)
		}
		for _, e := range s.Events {
			schemaTime(t, e.Time)
			if e.Name == "" {
				t.Error("span event has no name")
			}
		}
		for _, a := range s.Attributes {
			if a.Key == "" || len(a.Value) != 1 {
				t.Errorf("invalid attribute oneof: %+v", a)
			}
			if n, ok := a.Value["intValue"]; ok {
				var digits string
				if err := json.Unmarshal(n, &digits); err != nil {
					t.Fatal(err)
				}
				if _, err := strconv.ParseInt(digits, 10, 64); err != nil {
					t.Fatal(err)
				}
			}
			if v, ok := a.Value["arrayValue"]; ok && !strings.HasPrefix(string(v), `{"values":[`) {
				t.Errorf("invalid attribute array: %s", v)
			}
		}
	}
}

func schemaTime(t *testing.T, field string) uint64 {
	t.Helper()
	n, err := strconv.ParseUint(field, 10, 64)
	if err != nil {
		t.Fatalf("invalid fixed64 timestamp %q: %v", field, err)
	}
	return n
}
