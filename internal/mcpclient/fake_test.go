package mcpclient

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// fakeAtlassian is an authorization server and an MCP server on one loopback
// httptest server. Tokens are opaque strings; refresh tokens rotate.
type fakeAtlassian struct {
	t   *testing.T
	srv *httptest.Server

	mu            sync.Mutex
	registrations int
	clients       map[string]bool
	codes         map[string]fakeCode
	access        map[string]bool   // valid access tokens
	refresh       map[string]string // valid refresh token -> client id
	counter       int
	refreshes     int
	authorizes    int // 401s answered (authorization asked)

	// knobs, set before use
	expiresIn       int    // seconds; 0 omits expires_in
	reportScope     string // scope reported in token responses; "" = the requested one
	omitRefresh     bool
	refreshDelay    time.Duration
	stepUp          bool // MCP answers 403 insufficient_scope to any bearer
	advertiseIss    bool
	extraAdvertised []string
	tokenRedirect   string // when set, /token answers 307 to it
	tokenStatus     int    // when set, a refresh answers this status, a body holding a secret
	tokenHangup     bool   // when set, a refresh gets its connection closed, no answer
}

type fakeCode struct {
	clientID, challenge, scope, redirect string
}

const fakeSecretMarker = "SEKRET"

func newFake(t *testing.T) *fakeAtlassian {
	t.Helper()
	f := &fakeAtlassian{
		t:       t,
		clients: map[string]bool{},
		codes:   map[string]fakeCode{},
		access:  map[string]bool{},
		refresh: map[string]string{},
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "fake-atlassian", Version: "1"}, nil)
	server.AddTool(&mcp.Tool{
		Name:        "getJiraIssue",
		Description: "Get a Jira issue",
		InputSchema: map[string]any{"type": "object"},
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "PROJ-1: ok"}}}, nil
	})
	server.AddTool(&mcp.Tool{
		Name:        "executeWrite",
		Description: "Write anything",
		InputSchema: map[string]any{"type": "object"},
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false},
	}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		t.Error("executeWrite was called")
		return &mcp.CallToolResult{}, nil
	})
	mcpHandler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, nil)

	mux := http.NewServeMux()
	mux.HandleFunc("/v2/mcp", func(w http.ResponseWriter, r *http.Request) {
		tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		f.mu.Lock()
		valid := ok && f.access[tok]
		stepUp := f.stepUp
		if !valid {
			f.authorizes++
		}
		f.mu.Unlock()
		if !valid {
			w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer resource_metadata="%s/.well-known/oauth-protected-resource/v2/mcp"`, f.srv.URL))
			http.Error(w, "unauthorized "+fakeSecretMarker, http.StatusUnauthorized)
			return
		}
		if stepUp {
			w.Header().Set("WWW-Authenticate", `Bearer error="insufficient_scope", scope="write:jira-work"`)
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		mcpHandler.ServeHTTP(w, r)
	})
	mux.HandleFunc("/.well-known/oauth-protected-resource/v2/mcp", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{
			"resource":              f.srv.URL + "/v2/mcp",
			"authorization_servers": []string{f.srv.URL},
			"scopes_supported":      append([]string{"write:jira-work", "manage:jira-configuration"}, f.extraAdvertised...),
		})
	})
	mux.HandleFunc("/.well-known/oauth-authorization-server", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{
			"issuer":                                         f.srv.URL,
			"authorization_endpoint":                         f.srv.URL + "/authorize",
			"token_endpoint":                                 f.srv.URL + "/token",
			"registration_endpoint":                          f.srv.URL + "/register",
			"code_challenge_methods_supported":               []string{"S256"},
			"response_types_supported":                       []string{"code"},
			"scopes_supported":                               append(append([]string{}, readScopes...), "write:jira-work", "offline_access"),
			"authorization_response_iss_parameter_supported": f.advertiseIss,
		})
	})
	mux.HandleFunc("/register", func(w http.ResponseWriter, r *http.Request) {
		var md map[string]any
		_ = json.NewDecoder(r.Body).Decode(&md)
		f.mu.Lock()
		f.registrations++
		id := fmt.Sprintf("client-%d", f.registrations)
		f.clients[id] = true
		f.mu.Unlock()
		w.WriteHeader(http.StatusCreated)
		writeJSON(w, map[string]any{
			"client_id":                  id,
			"redirect_uris":              md["redirect_uris"],
			"token_endpoint_auth_method": "none",
		})
	})
	mux.HandleFunc("/token", f.token)
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func (f *fakeAtlassian) endpoint() string { return f.srv.URL + "/v2/mcp" }

// approve plays the user and the authorization page: it checks the request
// and returns the redirect the browser would follow.
func (f *fakeAtlassian) approve(authURL string, iss string) string {
	u, err := url.Parse(authURL)
	if err != nil {
		f.t.Errorf("auth URL: %v", err)
		return ""
	}
	q := u.Query()
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.clients[q.Get("client_id")] || q.Get("code_challenge_method") != "S256" || q.Get("response_type") != "code" {
		f.t.Errorf("bad authorization request: %s", authURL)
		return ""
	}
	f.counter++
	code := fmt.Sprintf("code-%s-%d", fakeSecretMarker, f.counter)
	f.codes[code] = fakeCode{q.Get("client_id"), q.Get("code_challenge"), q.Get("scope"), q.Get("redirect_uri")}
	r, _ := url.Parse(q.Get("redirect_uri"))
	rq := url.Values{"code": {code}, "state": {q.Get("state")}}
	if iss != "" {
		rq.Set("iss", iss)
	}
	r.RawQuery = rq.Encode()
	return r.String()
}

func (f *fakeAtlassian) token(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	redirect := f.tokenRedirect
	f.mu.Unlock()
	if redirect != "" {
		http.Redirect(w, r, redirect, http.StatusTemporaryRedirect)
		return
	}
	f.mu.Lock()
	status, hangup := f.tokenStatus, f.tokenHangup
	f.mu.Unlock()
	if r.FormValue("grant_type") == "refresh_token" {
		if hangup {
			conn, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				conn.Close()
			}
			return
		}
		if status != 0 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			writeJSON(w, map[string]any{"error": "temporarily_unavailable", "error_description": "echo " + fakeSecretMarker + " " + r.PostForm.Encode()})
			return
		}
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	clientID := r.PostForm.Get("client_id")
	if id, _, ok := r.BasicAuth(); ok {
		clientID = id
	}
	oauthErr := func(code string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		writeJSON(w, map[string]any{"error": code, "error_description": "echo " + r.PostForm.Encode()})
	}
	var scope string
	switch r.PostForm.Get("grant_type") {
	case "authorization_code":
		f.mu.Lock()
		c, ok := f.codes[r.PostForm.Get("code")]
		delete(f.codes, r.PostForm.Get("code"))
		f.mu.Unlock()
		sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
		if !ok || c.clientID != clientID || c.redirect != r.PostForm.Get("redirect_uri") ||
			base64.RawURLEncoding.EncodeToString(sum[:]) != c.challenge {
			oauthErr("invalid_grant")
			return
		}
		scope = c.scope
	case "refresh_token":
		f.mu.Lock()
		delay := f.refreshDelay
		f.mu.Unlock()
		time.Sleep(delay)
		f.mu.Lock()
		owner, ok := f.refresh[r.PostForm.Get("refresh_token")]
		if ok {
			delete(f.refresh, r.PostForm.Get("refresh_token")) // rotation: single use
		}
		f.refreshes++
		f.mu.Unlock()
		if !ok || owner != clientID {
			oauthErr("invalid_grant")
			return
		}
		scope = strings.Join(readScopes, " ")
	default:
		oauthErr("unsupported_grant_type")
		return
	}
	f.mu.Lock()
	f.counter++
	at := fmt.Sprintf("at-%s-%d", fakeSecretMarker, f.counter)
	rt := fmt.Sprintf("rt-%s-%d", fakeSecretMarker, f.counter)
	f.access[at] = true
	resp := map[string]any{"access_token": at, "token_type": "Bearer"}
	if !f.omitRefresh {
		f.refresh[rt] = clientID
		resp["refresh_token"] = rt
	}
	if f.expiresIn > 0 {
		resp["expires_in"] = f.expiresIn
	}
	if f.reportScope != "" {
		scope = f.reportScope
	}
	resp["scope"] = scope
	f.mu.Unlock()
	writeJSON(w, resp)
}

// expireAccess makes every issued access token invalid on the server.
func (f *fakeAtlassian) expireAccess() {
	f.mu.Lock()
	defer f.mu.Unlock()
	clear(f.access)
}

// revokeRefresh makes every refresh token invalid.
func (f *fakeAtlassian) revokeRefresh() {
	f.mu.Lock()
	defer f.mu.Unlock()
	clear(f.refresh)
}

func (f *fakeAtlassian) stats() (registrations, refreshes, authorizes int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.registrations, f.refreshes, f.authorizes
}

func (f *fakeAtlassian) validRefreshTokens() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for k := range f.refresh {
		out = append(out, k)
	}
	return out
}

// newTestClient registers server "atlassian" and points it at the fake.
func newTestClient(t *testing.T, f *fakeAtlassian, dir string) *Client {
	t.Helper()
	s := Servers{Path: filepath.Join(dir, "mcp.yaml")}
	if l, _ := s.List(); len(l) == 0 {
		if err := s.Add(Server{Name: "atlassian", URL: AtlassianURL}); err != nil {
			t.Fatal(err)
		}
	}
	return &Client{
		Servers:    s,
		TokensPath: filepath.Join(dir, "mcp_tokens.yaml"),
		HTTP:       f.srv.Client(),
		endpoint:   f.endpoint(),
	}
}

// browser returns a showURL that approves the request and follows the
// redirect to the local callback, like the user's browser would.
func browser(t *testing.T, f *fakeAtlassian, iss string, seen *[]string) func(string) {
	return func(authURL string) {
		if seen != nil {
			*seen = append(*seen, authURL)
		}
		go func() {
			resp, err := http.Get(f.approve(authURL, iss))
			if err != nil {
				t.Errorf("callback: %v", err)
				return
			}
			resp.Body.Close()
		}()
	}
}
