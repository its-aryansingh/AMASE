// Package telemetry turns committed AMASE events into OpenTelemetry spans and exports them as OTLP JSON.
package telemetry

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
	"time"
)

// Options supplies service metadata and enables capture of journaled content by explicit opt-in.
type Options struct {
	ServiceName, ServiceVersion string
	Content                     bool
}

type TraceID [16]byte
type SpanID [8]byte

func (id TraceID) String() string { return hex.EncodeToString(id[:]) }
func (id SpanID) String() string  { return hex.EncodeToString(id[:]) }

type SpanKind int

const SpanInternal SpanKind = 1

type StatusCode int

const (
	StatusUnset StatusCode = 0
	StatusOK    StatusCode = 1
	StatusError StatusCode = 2
)

type Status struct {
	Code    StatusCode `json:"code"`
	Message string     `json:"message,omitempty"`
}

type Span struct {
	TraceID      TraceID
	SpanID       SpanID
	ParentSpanID SpanID
	Name         string
	Kind         SpanKind
	Start, End   time.Time
	Attributes   []Attribute
	Events       []SpanEvent
	Status       Status
}

type SpanEvent struct {
	Name       string
	Time       time.Time
	Attributes []Attribute
}

type Attribute struct {
	Key   string `json:"key"`
	Value Value  `json:"value"`
}

// Value holds one OTLP attribute value. A pointer distinguishes a zero value from an absent field.
type Value struct {
	String *string     `json:"stringValue,omitempty"`
	Int    *int64      `json:"intValue,omitempty,string"`
	Bool   *bool       `json:"boolValue,omitempty"`
	Double *float64    `json:"doubleValue,omitempty"`
	Array  *ArrayValue `json:"arrayValue,omitempty"`
}

type ArrayValue struct {
	Values []Value `json:"values"`
}

type sessionKey struct{ task, session string }

type turnKey struct {
	sessionKey
	number int
}

type toolKey struct {
	sessionKey
	call string
}

func traceID(task string) TraceID {
	sum := sha256.Sum256([]byte(task))
	return TraceID(sum[:16])
}

func (k sessionKey) spanID(suffix string) SpanID {
	sum := sha256.Sum256([]byte(k.task + "|" + k.session + "|" + suffix))
	return SpanID(sum[:8])
}

func (k turnKey) spanID() SpanID {
	return k.sessionKey.spanID(strconv.Itoa(k.number))
}

func (k toolKey) spanID() SpanID {
	// ACP may use numeric call IDs. Escape the turn ID namespace so a tool cannot be its own parent.
	const escape = "tool:"
	suffix := k.call
	if n, err := strconv.Atoi(suffix); (err == nil && n > 0 && strconv.Itoa(n) == suffix) || strings.HasPrefix(suffix, escape) {
		suffix = escape + suffix
	}
	return k.sessionKey.spanID(suffix)
}

func (s *Span) endAt(t time.Time) {
	if t.Before(s.Start) {
		t = s.Start
	}
	s.End = t
}
