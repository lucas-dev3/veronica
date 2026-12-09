package mcpclient

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"golang.org/x/oauth2"

	"github.com/lucas-dev3/veronica/internal/tools"
)

const (
	connectTimeout = 20 * time.Second // handshake and tool listing
	callTimeout    = 60 * time.Second // each tool call
)

// Session is an open connection to one server.
type Session struct {
	name  string
	cs    *mcp.ClientSession
	tools []*mcp.Tool
	// allowed are the tools this service may expose.
	allowed []string
}

// Total is how many read tools the service of the session may expose.
func (s *Session) Total() int { return len(s.allowed) }

// Connect opens a session with the server called name using the stored
// token, renewing it when expired. It never starts a login nor registers a
// client: without a usable token it returns an error wrapping ErrNoLogin.
func (c *Client) Connect(ctx context.Context, name string) (*Session, error) {
	srv, endpoint, err := c.lookup(name)
	if err != nil {
		return nil, err
	}
	if srv.Kind == KindGrafana {
		return c.connectGrafana(ctx, srv)
	}
	// The token step (lock wait, refresh) and the handshake have a budget
	// each: a slow refresh does not eat the handshake's.
	src := &storedSource{store: c.store(), name: name, url: srv.URL, http: c.httpClient(), inflight: &c.inflight}
	tctx, tcancel := context.WithTimeout(ctx, connectTimeout)
	_, err = src.tokenCtx(tctx)
	tcancel()
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, fmt.Errorf("mcp: conectando a %s: %w", name, err)
		}
		return nil, err
	}
	h := &tokenOnly{src: src}
	ctx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()
	client := mcp.NewClient(&mcp.Implementation{Name: "veronica", Version: "1"}, nil)
	cs, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:             endpoint,
		HTTPClient:           c.httpClient(),
		OAuthHandler:         h,
		DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		return nil, h.explain(name, err)
	}
	var list []*mcp.Tool
	for t, err := range cs.Tools(ctx, nil) {
		if err != nil {
			cs.Close()
			return nil, h.explain(name, err)
		}
		list = append(list, t)
	}
	return &Session{name: name, cs: cs, tools: list, allowed: AtlassianReadTools}, nil
}

// Tools adapts the server's read-only tools (see Adapt). Each call has a
// deadline of callTimeout.
func (s *Session) Tools() (out []tools.Tool, skipped []string) {
	return adapt(s.name, s.allowed, s.tools, timedCaller{s.cs})
}

// Missing names the allowed tools the server did not offer as read-only, in
// the list's order.
func (s *Session) Missing() []string { return missing(s.allowed, s.tools) }

// Close ends the session.
func (s *Session) Close() error { return s.cs.Close() }

type timedCaller struct{ cs *mcp.ClientSession }

func (t timedCaller) CallTool(ctx context.Context, p *mcp.CallToolParams) (*mcp.CallToolResult, error) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	res, err := t.cs.CallTool(ctx, p)
	if err != nil {
		if errors.Is(err, ErrNoLogin) {
			return nil, ErrNoLogin
		}
		if cerr := ctx.Err(); cerr != nil {
			return nil, cerr
		}
		return nil, errors.New(safeError(err))
	}
	return res, nil
}

// tokenOnly is the OAuth handler of a connection: it hands out the stored
// token and, when the server refuses it, gives up with ErrNoLogin instead of
// authorizing (no registration, no login, no step-up).
type tokenOnly struct {
	src     *storedSource
	refused atomic.Bool
}

func (h *tokenOnly) TokenSource(context.Context) (oauth2.TokenSource, error) { return h.src, nil }

func (h *tokenOnly) Authorize(_ context.Context, _ *http.Request, resp *http.Response) error {
	resp.Body.Close()
	h.refused.Store(true)
	return ErrNoLogin
}

// explain turns a connection error into one that holds no server response.
func (h *tokenOnly) explain(name string, err error) error {
	if h.refused.Load() || errors.Is(err, ErrNoLogin) {
		return fmt.Errorf("%w: o servidor %s recusou o token; faça login de novo", ErrNoLogin, name)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("mcp: %s não respondeu em %s", name, connectTimeout)
	}
	return fmt.Errorf("mcp: conectando a %s: %s", name, safeError(err))
}
