package telemetry

import (
	"encoding/json"
	"fmt"
	"math"
	"time"
)

type traceRequest struct {
	ResourceSpans []resourceSpans `json:"resourceSpans"`
}

type resourceSpans struct {
	Resource   resource     `json:"resource"`
	ScopeSpans []scopeSpans `json:"scopeSpans"`
}

type resource struct {
	Attributes []Attribute `json:"attributes"`
}

type scopeSpans struct {
	Scope scope      `json:"scope"`
	Spans []otlpSpan `json:"spans"`
}

type scope struct {
	Name string `json:"name"`
}

type otlpSpan struct {
	TraceID      string      `json:"traceId"`
	SpanID       string      `json:"spanId"`
	ParentSpanID string      `json:"parentSpanId,omitempty"`
	Name         string      `json:"name"`
	Kind         SpanKind    `json:"kind"`
	Start        uint64      `json:"startTimeUnixNano,string"`
	End          uint64      `json:"endTimeUnixNano,string"`
	Attributes   []Attribute `json:"attributes,omitempty"`
	Events       []otlpEvent `json:"events,omitempty"`
	Status       Status      `json:"status"`
}

type otlpEvent struct {
	Time       uint64      `json:"timeUnixNano,string"`
	Name       string      `json:"name"`
	Attributes []Attribute `json:"attributes,omitempty"`
}

// Encode produces an OTLP JSON ExportTraceServiceRequest. Content requires an explicit opt-in here too.
func Encode(o Options, spans []Span) ([]byte, error) {
	req := traceRequest{ResourceSpans: []resourceSpans{}}
	if len(spans) != 0 {
		ss := scopeSpans{Scope: scope{Name: "github.com/its-aryansingh/amase/internal/telemetry"}, Spans: make([]otlpSpan, 0, len(spans))}
		for _, s := range spans {
			encoded, err := encodeSpan(o, s)
			if err != nil {
				return nil, fmt.Errorf("encode span %s: %w", s.SpanID, err)
			}
			ss.Spans = append(ss.Spans, encoded)
		}
		name := o.ServiceName
		if name == "" {
			name = "amase"
		}
		attrs := []Attribute{stringAttr(attrServiceName, name)}
		if o.ServiceVersion != "" {
			attrs = append(attrs, stringAttr(attrServiceVersion, o.ServiceVersion))
		}
		req.ResourceSpans = append(req.ResourceSpans, resourceSpans{resource{attrs}, []scopeSpans{ss}})
	}
	payload, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("encode OTLP trace request: %w", err)
	}
	return payload, nil
}

func encodeSpan(o Options, s Span) (otlpSpan, error) {
	if s.TraceID == (TraceID{}) || s.SpanID == (SpanID{}) {
		return otlpSpan{}, fmt.Errorf("trace and span IDs must be nonzero")
	}
	start, err := unixNano(s.Start)
	if err != nil {
		return otlpSpan{}, fmt.Errorf("start time: %w", err)
	}
	end, err := unixNano(s.End)
	if err != nil {
		return otlpSpan{}, fmt.Errorf("end time: %w", err)
	}
	if end < start {
		return otlpSpan{}, fmt.Errorf("end time precedes start time")
	}
	out := otlpSpan{
		TraceID: s.TraceID.String(), SpanID: s.SpanID.String(), Name: s.Name,
		Kind: s.Kind, Start: start, End: end, Attributes: exportAttrs(o, s.Attributes), Status: s.Status,
	}
	if s.ParentSpanID != (SpanID{}) {
		out.ParentSpanID = s.ParentSpanID.String()
	}
	for _, e := range s.Events {
		ts, err := unixNano(e.Time)
		if err != nil {
			return otlpSpan{}, fmt.Errorf("event %q time: %w", e.Name, err)
		}
		out.Events = append(out.Events, otlpEvent{Time: ts, Name: e.Name, Attributes: exportAttrs(o, e.Attributes)})
	}
	return out, nil
}

func exportAttrs(o Options, attrs []Attribute) []Attribute {
	if o.Content {
		return attrs
	}
	for i, attr := range attrs {
		if isContentAttribute(attr.Key) {
			filtered := append(make([]Attribute, 0, len(attrs)-1), attrs[:i]...)
			for _, rest := range attrs[i+1:] {
				if !isContentAttribute(rest.Key) {
					filtered = append(filtered, rest)
				}
			}
			return filtered
		}
	}
	return attrs
}

func unixNano(t time.Time) (uint64, error) {
	seconds := t.Unix()
	if seconds < 0 || seconds > int64(math.MaxUint64/uint64(time.Second)) {
		return 0, fmt.Errorf("timestamp is outside the OTLP fixed64 range")
	}
	whole := uint64(seconds) * uint64(time.Second)
	fraction := uint64(t.Nanosecond())
	if math.MaxUint64-whole < fraction {
		return 0, fmt.Errorf("timestamp is outside the OTLP fixed64 range")
	}
	return whole + fraction, nil
}
