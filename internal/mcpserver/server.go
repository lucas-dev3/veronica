// Package mcpserver is the in-process MCP server (streamable HTTP, JSON
// replies) that the claude CLI calls to run veronica's tools. It listens on
// 127.0.0.1 only, requires a random bearer token and a loopback Host header,
// and sends every tools/call through the executor, one at a time.
package mcpserver

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/runtime"
)

const (
	path            = "/mcp"
	serverName      = "veronica"
	defaultProtocol = "2025-11-25"
	maxBody         = 4 << 20
)

// Exec runs one tool call; *runtime.Executor satisfies it.
type Exec interface {
	Execute(ctx context.Context, def agentdef.Definition, c runtime.Call, h runtime.Hooks) (string, bool, error)
}

// Server is the loopback MCP server for one agent.
type Server struct {
	def   agentdef.Definition
	specs []llm.ToolSpec
	exec  Exec

	token string
	ln    net.Listener
	srv   *http.Server
	host  string // exact Host header value accepted
	fatal chan error
	sem   chan struct{} // serializes Exec

	mu       sync.Mutex
	turnCtx  context.Context // nil outside a turn
	hooks    runtime.Hooks
	inflight map[*call]struct{}
	closed   bool
}

// call is one tools/call being handled; id is the compact JSON-RPC id.
type call struct {
	id      string
	cancel  context.CancelFunc
	running bool
}

// New builds a server that exposes specs and runs calls through exec.
func New(def agentdef.Definition, specs []llm.ToolSpec, exec Exec) *Server {
	return &Server{
		def: def, specs: specs, exec: exec,
		fatal:    make(chan error, 1),
		sem:      make(chan struct{}, 1),
		inflight: map[*call]struct{}{},
	}
}

// Start generates the token and listens on 127.0.0.1 on a free port.
func (s *Server) Start() error {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return fmt.Errorf("mcpserver: token: %w", err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("mcpserver: listen: %w", err)
	}
	s.token, s.ln, s.host = hex.EncodeToString(raw), ln, ln.Addr().String()
	s.srv = &http.Server{Handler: http.HandlerFunc(s.handle), ReadHeaderTimeout: 10 * time.Second}
	go s.srv.Serve(ln)
	return nil
}

// MCPConfigJSON is the value for claude's --mcp-config.
func (s *Server) MCPConfigJSON() string {
	type srv struct {
		Type    string            `json:"type"`
		URL     string            `json:"url"`
		Headers map[string]string `json:"headers"`
	}
	b, _ := json.Marshal(map[string]map[string]srv{"mcpServers": {serverName: {
		Type:    "http",
		URL:     "http://" + s.host + path,
		Headers: map[string]string{"Authorization": "Bearer " + s.token},
	}}})
	return string(b)
}

// BeginTurn makes ctx and h the context and hooks of tools/call until EndTurn.
func (s *Server) BeginTurn(ctx context.Context, h runtime.Hooks) {
	s.mu.Lock()
	s.turnCtx, s.hooks = ctx, h
	s.mu.Unlock()
}

// EndTurn makes later tools/call fail until the next BeginTurn.
func (s *Server) EndTurn() {
	s.mu.Lock()
	s.turnCtx, s.hooks = nil, runtime.Hooks{}
	for c := range s.inflight {
		c.cancel()
	}
	s.mu.Unlock()
}

// Fatal receives the first audit failure of a call; the runner aborts the turn.
func (s *Server) Fatal() <-chan error { return s.fatal }

// Close stops listening and cancels calls in flight. It is idempotent.
func (s *Server) Close() error {
	s.mu.Lock()
	s.closed = true
	for c := range s.inflight {
		c.cancel()
	}
	s.mu.Unlock()
	if s.srv == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	err := s.srv.Shutdown(ctx)
	if errors.Is(err, context.DeadlineExceeded) {
		err = s.srv.Close()
	}
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

type rpcRequest struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (s *Server) handle(w http.ResponseWriter, r *http.Request) {
	if r.Host != s.host { // DNS rebinding
		http.Error(w, "forbidden host", http.StatusForbidden)
		return
	}
	want := []byte("Bearer " + s.token)
	if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), want) != 1 {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		io.WriteString(w, `{"error":"unauthorized"}`)
		return
	}
	if r.URL.Path != path {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			http.Error(w, "request too large", http.StatusRequestEntityTooLarge)
		} else {
			http.Error(w, "bad request", http.StatusBadRequest)
		}
		return
	}
	if t := bytes.TrimSpace(body); len(t) > 0 && t[0] == '[' {
		reply(w, nil, nil, &rpcError{-32600, "batch requests are not supported"})
		return
	}
	var req rpcRequest
	if err := json.Unmarshal(body, &req); err != nil {
		reply(w, nil, nil, &rpcError{-32700, "parse error"})
		return
	}
	if len(req.ID) == 0 { // notification: never answered with a body
		if req.Method == "notifications/cancelled" {
			s.cancelled(req.Params)
		}
		w.WriteHeader(http.StatusAccepted)
		return
	}
	switch req.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		json.Unmarshal(req.Params, &p)
		if p.ProtocolVersion == "" {
			p.ProtocolVersion = defaultProtocol
		}
		reply(w, req.ID, map[string]any{
			"protocolVersion": p.ProtocolVersion,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": serverName, "version": "1"},
		}, nil)
	case "ping":
		reply(w, req.ID, map[string]any{}, nil)
	case "tools/list":
		reply(w, req.ID, map[string]any{"tools": s.toolList()}, nil)
	case "tools/call":
		s.toolsCall(w, r, req)
	default: // includes server/discover: claude then falls back to initialize
		reply(w, req.ID, nil, &rpcError{-32601, "method not found"})
	}
}

func reply(w http.ResponseWriter, id json.RawMessage, result any, e *rpcError) {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	out := map[string]any{"jsonrpc": "2.0", "id": id}
	if e != nil {
		out["error"] = e
	} else {
		out["result"] = result
	}
	b, _ := json.Marshal(out)
	w.Header().Set("Content-Type", "application/json")
	w.Write(b)
}

func (s *Server) toolList() []map[string]any {
	list := make([]map[string]any, 0, len(s.specs))
	for _, sp := range s.specs {
		schema := sp.Schema
		if len(bytes.TrimSpace(schema)) == 0 {
			schema = json.RawMessage(`{"type":"object"}`)
		}
		list = append(list, map[string]any{
			"name": sp.Name, "description": sp.Description, "inputSchema": schema,
			// claude shows annotations.title (not the top-level title) as the name.
			"annotations": map[string]any{"title": sp.Name},
		})
	}
	return list
}

func toolResult(text string, isErr bool) map[string]any {
	if strings.TrimSpace(text) == "" {
		text = llm.EmptyResultMarker
	}
	return map[string]any{"content": []map[string]any{{"type": "text", "text": text}}, "isError": isErr}
}

func (s *Server) toolsCall(w http.ResponseWriter, r *http.Request, req rpcRequest) {
	var p struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil || p.Name == "" {
		reply(w, req.ID, nil, &rpcError{-32602, "invalid params: name is required"})
		return
	}
	fail := func(msg string) { reply(w, req.ID, toolResult(msg, true), nil) }

	args := bytes.TrimSpace(p.Arguments)
	if len(args) == 0 || string(args) == "null" {
		args = []byte("{}")
	}
	invalid := args[0] != '{' // the Executor audits and rejects it

	s.mu.Lock()
	turn, hooks, closed := s.turnCtx, s.hooks, s.closed
	if turn == nil || closed {
		s.mu.Unlock()
		fail("no turn in progress: the tool call was not run")
		return
	}
	ctx, cancel := context.WithCancel(turn)
	defer cancel()
	c := &call{id: compact(req.ID), cancel: cancel}
	s.inflight[c] = struct{}{}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.inflight, c)
		s.mu.Unlock()
	}()
	// claude keeps the HTTP request open after interrupting; if the
	// connection does go away, the call is cancelled too.
	stop := context.AfterFunc(r.Context(), cancel)
	defer stop()

	select { // one Execute at a time
	case s.sem <- struct{}{}:
	case <-ctx.Done():
		fail(llm.CancelledResult)
		return
	}
	s.mu.Lock()
	c.running = true
	s.mu.Unlock()
	content, isErr, err := s.exec.Execute(ctx, s.def, runtime.Call{ID: c.id, Name: p.Name, Input: json.RawMessage(args), InputInvalid: invalid}, hooks)
	<-s.sem

	switch {
	case err != nil: // audit failure: checked first, so cancellation cannot swallow it
		select {
		case s.fatal <- err:
		default:
		}
		if ctx.Err() != nil {
			fail(llm.CancelledResult)
			return
		}
		msg := err.Error()
		if strings.TrimSpace(content) != "" {
			msg = content + ": " + msg
		}
		fail(msg)
	case ctx.Err() != nil: // cut short (turn end, interrupt, close, disconnect)
		fail(llm.CancelledResult)
	default:
		reply(w, req.ID, toolResult(content, isErr), nil)
	}
}

// cancelled handles notifications/cancelled: the call whose id matches
// params.requestId; when it is missing or matches nothing, the running call
// (calls are serialized, so there is at most one).
func (s *Server) cancelled(params json.RawMessage) {
	var p struct {
		RequestID json.RawMessage `json:"requestId"`
	}
	json.Unmarshal(params, &p)
	id := compact(p.RequestID)
	s.mu.Lock()
	defer s.mu.Unlock()
	if id != "" {
		for c := range s.inflight {
			if c.id == id {
				c.cancel()
				return
			}
		}
	}
	for c := range s.inflight {
		if c.running {
			c.cancel()
		}
	}
}

func compact(raw json.RawMessage) string {
	var b bytes.Buffer
	if len(raw) == 0 || json.Compact(&b, raw) != nil {
		return ""
	}
	return b.String()
}
