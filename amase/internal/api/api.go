// Package api serves AMASE's local REST + SSE control plane, Claude hook
// mounting, and embedded web UI under I5 local-server hardening.
package api

import (
	"context"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/its-aryansingh/amase/internal/event"
	"github.com/its-aryansingh/amase/internal/store"
)

const defaultPingInterval = 15 * time.Second

// Options configures the HTTP handler returned by New.
type Options struct {
	Store     Source
	Commands  Commands
	Verify    func(ctx context.Context) (AuditResult, error)
	Harnesses func() []Harness
	Issues    func(ctx context.Context, url string) (Issue, error)
	Hooks     http.Handler
	UI        fs.FS
	Token     string // At least 32 characters from the unpadded base64url alphabet.
	Addr      string
	Repos     map[string]string
	Version   string
	Ping      time.Duration
}

// Source is the read side of the event store required by the API.
type Source interface {
	State() store.State
	LastSeq() uint64
	Subscribe(fromSeq uint64) (<-chan store.Committed, func())
}

// Commands is the write/query side implemented by the workspace manager.
type Commands interface {
	CreateTask(ctx context.Context, r CreateTask) (taskID string, err error)
	Compare(ctx context.Context, r CompareTask) (CompareResult, error)
	SendTurn(ctx context.Context, taskID, prompt string) (turn int, err error)
	Interrupt(ctx context.Context, taskID string) error
	Decide(ctx context.Context, approvalID, decision, reason string) error
	Diff(ctx context.Context, taskID string, turn int) (string, error)
	Rewind(ctx context.Context, taskID string, toTurn int) (event.RewindPerformedData, error)
}

// CreateTask carries validated parameters from POST /api/tasks.
type CreateTask struct {
	RepoID   string
	RepoPath string
	Harness  string
	Agent    string
	Model    string
	Prompt   string
	BaseRef  string
	MaxUSD   float64
}

// AuditResult is returned by GET /api/audit/verify.
type AuditResult struct {
	OK      bool   `json:"ok"`
	Records int    `json:"records"`
	Tip     string `json:"tip"`
	Error   string `json:"error,omitempty"`
}

// Error lets Commands and Verify select an explicit HTTP error status and code.
type Error struct {
	Status  int
	Code    string
	Message string
}

func (e Error) Error() string {
	if e.Code != "" && e.Message != "" {
		return e.Code + ": " + e.Message
	}
	if e.Message != "" {
		return e.Message
	}
	return e.Code
}

type server struct {
	store     Source
	commands  Commands
	verify    func(ctx context.Context) (AuditResult, error)
	harnesses func() []Harness
	issues    func(context.Context, string) (Issue, error)
	hooks     http.Handler
	ui        fs.FS
	token     string
	tokenHash [32]byte
	port      string
	repos     map[string]string
	repoByDir map[string]string
	version   string
	ping      time.Duration
}

// New constructs the hardened HTTP handler for the AMASE API and UI.
func New(o Options) (http.Handler, error) {
	if o.Store == nil {
		return nil, errors.New("api: store is required")
	}
	if len(o.Token) < 32 || strings.ContainsFunc(o.Token, func(r rune) bool {
		return !(r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_' || r == '-')
	}) {
		return nil, errors.New("api: valid token is required")
	}
	port, err := parseBoundPort(o.Addr)
	if err != nil {
		return nil, err
	}
	ping := o.Ping
	if ping <= 0 {
		ping = defaultPingInterval
	}

	repos := make(map[string]string, len(o.Repos))
	repoByDir := make(map[string]string, len(o.Repos))
	for id, dir := range o.Repos {
		repos[id] = dir
		if dir != "" {
			if prev, exists := repoByDir[dir]; !exists || id < prev {
				repoByDir[dir] = id
			}
		}
	}

	s := &server{
		store:     o.Store,
		commands:  o.Commands,
		verify:    o.Verify,
		harnesses: o.Harnesses,
		issues:    o.Issues,
		hooks:     o.Hooks,
		ui:        o.UI,
		token:     o.Token,
		tokenHash: sha256Bytes(o.Token),
		port:      port,
		repos:     repos,
		repoByDir: repoByDir,
		version:   o.Version,
		ping:      ping,
	}

	apiMux := http.NewServeMux()
	apiMux.HandleFunc("/api/state", s.method(http.MethodGet, s.handleState))
	apiMux.HandleFunc("/api/events", s.method(http.MethodGet, s.handleEvents))
	apiMux.HandleFunc("/api/tasks", s.method(http.MethodPost, s.handleCreateTask))
	apiMux.HandleFunc("/api/harnesses", s.method(http.MethodGet, s.handleHarnesses))
	apiMux.HandleFunc("/api/issues/resolve", s.method(http.MethodPost, s.handleResolveIssue))
	apiMux.HandleFunc("/api/compare", s.method(http.MethodPost, s.handleCompare))
	apiMux.HandleFunc("/api/tasks/{id}/turns", s.method(http.MethodPost, s.handleSendTurn))
	apiMux.HandleFunc("/api/tasks/{id}/interrupt", s.method(http.MethodPost, s.handleInterrupt))
	apiMux.HandleFunc("/api/approvals/{id}", s.method(http.MethodPost, s.handleDecide))
	apiMux.HandleFunc("/api/tasks/{id}/turns/{turn}/diff", s.method(http.MethodGet, s.handleDiff))
	apiMux.HandleFunc("/api/tasks/{id}/rewind", s.method(http.MethodPost, s.handleRewind))
	apiMux.HandleFunc("/api/audit/verify", s.method(http.MethodGet, s.handleVerify))
	apiMux.HandleFunc("/api/", s.handleAPINotFound)

	rootMux := http.NewServeMux()
	rootMux.HandleFunc("/hooks/claude/{token}", s.handleClaudeHook)
	rootMux.HandleFunc("/hooks/", s.handleNotFound)
	rootMux.Handle("/api/", apiMux)
	rootMux.HandleFunc("/api", s.handleAPINotFound)
	rootMux.HandleFunc("/", s.handleRoot)

	return s.harden(rootMux), nil
}

func parseBoundPort(addr string) (string, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil || host == "" || port == "" {
		return "", errors.New("api: Addr must be host:port")
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return "", errors.New("api: Addr port must be between 1 and 65535")
	}
	return strconv.Itoa(n), nil
}
