package mcpclient

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
	"golang.org/x/oauth2"
)

// loginWait is how long Login waits for the user to authorize in the browser.
const loginWait = 10 * time.Minute

// Client logs in to, and connects with, the registered MCP servers. Tokens
// live in TokensPath (mcp_tokens.yaml). HTTP, when set, makes every request.
type Client struct {
	Servers    Servers
	TokensPath string
	HTTP       *http.Client

	// grafanaCommand replaces the lookup of mcp-grafana; set only by this
	// package's tests.
	grafanaCommand func() (string, []string, error)

	// endpoint replaces the server URL; set only by this package's tests,
	// whose fake servers cannot live at AtlassianURL.
	endpoint string

	// inflight counts the token fetches (lock wait and refresh) under way,
	// including those a cancelled Connect left running, and the logins
	// (see Wait).
	inflight sync.WaitGroup
}

// Wait returns once no token fetch nor login of c is under way, so a
// refresh a cancelled Connect left running has stored the rotated refresh
// token and a login its token; or
// when ctx ends first, with its error. Call it before the process exits.
func (c *Client) Wait(ctx context.Context) error {
	done := make(chan struct{})
	go func() {
		c.inflight.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (c *Client) store() tokenStore { return tokenStore{c.TokensPath} }

// httpClient is a copy of HTTP (or of the default client) that follows a
// redirect only to the same scheme, host and port with the same method.
// Every request of ours goes through it: the token refresh (which carries
// the refresh token and client credentials), the login's registration and
// code exchange, and the MCP calls (bearer token). A redirect elsewhere
// would resend them to another host.
func (c *Client) httpClient() *http.Client {
	base := c.HTTP
	if base == nil {
		base = http.DefaultClient
	}
	cp := *base
	cp.CheckRedirect = sameOriginRedirect
	return &cp
}

func sameOriginRedirect(req *http.Request, via []*http.Request) error {
	if len(via) == 0 {
		return nil
	}
	first := via[0]
	if len(via) >= 10 || req.Method != first.Method ||
		req.URL.Scheme != first.URL.Scheme || !strings.EqualFold(req.URL.Host, first.URL.Host) {
		return errors.New("mcp: redirecionamento para outra origem recusado")
	}
	return nil
}

// lookup returns the registered server called name and the URL to dial.
func (c *Client) lookup(name string) (Server, string, error) {
	list, err := c.Servers.List()
	if err != nil {
		return Server{}, "", err
	}
	i := slices.IndexFunc(list, func(s Server) bool { return s.Name == name })
	if i < 0 {
		return Server{}, "", fmt.Errorf("mcp: servidor %q não existe", name)
	}
	srv := list[i]
	endpoint := srv.URL
	if c.endpoint != "" {
		endpoint = c.endpoint
	}
	return srv, endpoint, nil
}

// LoggedIn reports whether a token is stored for name. It may still be
// refused by the server; Connect tells.
func (c *Client) LoggedIn(name string) bool {
	rec, ok, err := c.store().get(name)
	return err == nil && ok && (rec.AccessToken != "" || rec.RefreshToken != "")
}

// Logout forgets the token of name (the server keeps its grant until it
// expires or the user revokes it at Atlassian).
func (c *Client) Logout(name string) error { return c.store().remove(name) }

// Rename renames a server and moves its token along, so no new login is
// needed. It holds the token lock, so no refresh runs in between.
func (c *Client) Rename(old, name string) error {
	store := c.store()
	return store.withLock(func() error {
		all, err := store.load()
		if err != nil {
			return err
		}
		if err := c.Servers.Rename(old, name); err != nil {
			return err
		}
		rec, ok := all[old]
		if !ok || old == name {
			return nil
		}
		delete(all, old)
		all[name] = rec
		if err := store.save(all); err != nil {
			return errors.Join(err, c.Servers.Rename(name, old))
		}
		return nil
	})
}

// Login runs the OAuth authorization code flow (PKCE, dynamic client
// registration, redirect to 127.0.0.1) for the server called name and
// stores the token. showURL receives the URL the user must open; Login
// waits up to loginWait for the browser to come back, or until ctx ends.
// Only readScopes are requested and nothing is stored unless the whole
// login succeeds.
func (c *Client) Login(ctx context.Context, name string, showURL func(url string)) error {
	// Wait covers the whole login, so a token being saved is not lost.
	c.inflight.Add(1)
	defer c.inflight.Done()
	srv, endpoint, err := c.lookup(name)
	if err == nil && srv.Kind == KindGrafana {
		err = fmt.Errorf("mcp: %s usa um token, não o login no navegador", name)
	}
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("mcp: abrindo a porta de retorno do login: %w", err)
	}
	redirectURL := fmt.Sprintf("http://%s/callback", ln.Addr())
	cb := newCallback()
	hs := &http.Server{Handler: cb, ReadHeaderTimeout: 10 * time.Second}
	go hs.Serve(ln)
	defer hs.Close() // also closes ln: the port is free when Login returns

	var (
		mu       sync.Mutex
		prompted bool
		pending  *tokenRecord
	)
	fetch := func(ctx context.Context, args *auth.AuthorizationArgs) (*auth.AuthorizationResult, error) {
		mu.Lock()
		again := prompted
		prompted = true
		mu.Unlock()
		if again {
			return nil, errors.New("mcp: o servidor pediu uma segunda autorização; login interrompido")
		}
		u, err := url.Parse(args.URL)
		if err != nil {
			return nil, errors.New("mcp: URL de autorização inválida")
		}
		q := u.Query()
		if !sameScopes(strings.Fields(q.Get("scope"))) {
			return nil, errors.New("mcp: a autorização pediria escopos além dos de leitura; login interrompido")
		}
		if q.Get("redirect_uri") != redirectURL || q.Get("state") == "" {
			return nil, errors.New("mcp: URL de autorização inesperada")
		}
		cb.expect(q.Get("state"))
		showURL(args.URL)
		timer := time.NewTimer(loginWait)
		defer timer.Stop()
		select {
		case res := <-cb.results:
			return res, nil
		case err := <-cb.failures:
			return nil, err
		case <-timer.C:
			return nil, errors.New("mcp: tempo esgotado esperando a autorização no navegador")
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}

	handler, err := auth.NewAuthorizationCodeHandler(&auth.AuthorizationCodeHandlerConfig{
		DynamicClientRegistrationConfig: &auth.DynamicClientRegistrationConfig{
			Metadata: &oauthex.ClientRegistrationMetadata{
				ClientName:              "veronica",
				RedirectURIs:            []string{redirectURL},
				TokenEndpointAuthMethod: "none",
				GrantTypes:              []string{"authorization_code", "refresh_token"},
				ResponseTypes:           []string{"code"},
				Scope:                   strings.Join(readScopes, " "),
			},
		},
		RedirectURL:              redirectURL,
		AuthorizationCodeFetcher: fetch,
		// Whatever the server advertises, ask only for readScopes.
		// offline_access is in it; RequestRefreshToken stays off, and the
		// once wrapper below rules out a step-up union.
		ScopeFilter: func([]string) []string { return slices.Clone(readScopes) },
		// Atlassian sends no iss. A present iss must match the issuer.
		AcceptUnadvertisedIss: true,
		Client:                c.httpClient(),
		NewTokenSource: func(_ context.Context, cfg *oauth2.Config, tok *oauth2.Token) (oauth2.TokenSource, error) {
			if !sameScopes(cfg.Scopes) {
				return nil, errors.New("mcp: escopos pedidos além dos de leitura")
			}
			if err := checkGrantedScope(tok); err != nil {
				return nil, err
			}
			rec := newRecord(srv.URL, cfg, tok)
			mu.Lock()
			pending = &rec
			mu.Unlock()
			// The login session never renews: Connect does, from the file.
			return oauth2.StaticTokenSource(tok), nil
		},
	})
	if err != nil {
		return fmt.Errorf("mcp: %s", safeError(err))
	}
	guard := &onceAuth{inner: handler}

	cctx, cancel := context.WithTimeout(ctx, loginWait+2*time.Minute)
	defer cancel()
	client := mcp.NewClient(&mcp.Implementation{Name: "veronica", Version: "1"}, nil)
	cs, err := client.Connect(cctx, &mcp.StreamableClientTransport{
		Endpoint:             endpoint,
		HTTPClient:           c.httpClient(),
		OAuthHandler:         guard,
		DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		if cerr := ctx.Err(); cerr != nil {
			return fmt.Errorf("mcp: login cancelado: %w", cerr)
		}
		if ferr := guard.firstErr(); ferr != nil {
			err = ferr
		}
		return fmt.Errorf("mcp: login em %s falhou: %s", name, safeError(err))
	}
	cs.Close()

	mu.Lock()
	rec := pending
	mu.Unlock()
	if rec == nil {
		return fmt.Errorf("mcp: o servidor %s não pediu autorização; nada foi gravado", name)
	}
	return c.store().put(name, *rec)
}

// onceAuth lets one authorization through. The SDK retries a failed
// handshake with a legacy one, which would register a second client and
// prompt again; and a later 403 insufficient_scope would start a step-up
// that unions in more scopes. Both get the error instead.
type onceAuth struct {
	inner auth.OAuthHandler

	mu    sync.Mutex
	done  bool
	first error
}

func (h *onceAuth) TokenSource(ctx context.Context) (oauth2.TokenSource, error) {
	return h.inner.TokenSource(ctx)
}

func (h *onceAuth) Authorize(ctx context.Context, req *http.Request, resp *http.Response) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.done {
		resp.Body.Close()
		if h.first != nil {
			return h.first
		}
		return errors.New("mcp: o servidor pediu outra autorização (possível ampliação de escopo); recusado")
	}
	h.done = true
	h.first = h.inner.Authorize(ctx, req, resp)
	return h.first
}

func (h *onceAuth) firstErr() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.first
}

// callback is the local redirect target of the login.
type callback struct {
	mu       sync.Mutex
	state    string
	results  chan *auth.AuthorizationResult
	failures chan error
}

func newCallback() *callback {
	return &callback{results: make(chan *auth.AuthorizationResult, 1), failures: make(chan error, 1)}
}

func (cb *callback) expect(state string) {
	cb.mu.Lock()
	cb.state = state
	cb.mu.Unlock()
}

func (cb *callback) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/callback" {
		http.NotFound(w, r)
		return
	}
	q := r.URL.Query()
	cb.mu.Lock()
	want := cb.state
	cb.mu.Unlock()
	if want == "" || q.Get("state") != want {
		http.Error(w, "state inválido", http.StatusBadRequest)
		return
	}
	if e := q.Get("error"); e != "" {
		select {
		case cb.failures <- fmt.Errorf("mcp: autorização negada (%q: %q)", short(e), short(q.Get("error_description"))):
		default:
		}
		fmt.Fprintln(w, "Autorização negada. Pode fechar esta aba.")
		return
	}
	if q.Get("code") == "" {
		http.Error(w, "sem code", http.StatusBadRequest)
		return
	}
	select {
	case cb.results <- &auth.AuthorizationResult{Code: q.Get("code"), State: q.Get("state"), Iss: q.Get("iss")}:
	default:
	}
	fmt.Fprintln(w, "Autorização recebida. Pode fechar esta aba e voltar à Veronica.")
}

var (
	secretParam  = regexp.MustCompile(`(?i)((?:access_token|refresh_token|id_token|client_secret|code_verifier|code)"?\s*[=:]\s*"?)[^"&\s,}]+`)
	bearerSecret = regexp.MustCompile(`(?i)(bearer\s+)[^"\s,}]+`)
)

// safeError is err's text without what the SDK and oauth2 may embed from
// server responses (bodies with tokens, codes or client secrets).
func safeError(err error) string {
	var re *oauth2.RetrieveError
	if errors.As(err, &re) {
		status := 0
		if re.Response != nil {
			status = re.Response.StatusCode
		}
		return fmt.Sprintf("erro no endpoint de token: status=%d error=%q", status, short(re.ErrorCode))
	}
	msg := err.Error()
	for _, marker := range []string{"Response:", "response:", "successful registration response", "body:"} {
		if i := strings.Index(msg, marker); i >= 0 {
			msg = msg[:i] + "[resposta omitida]"
		}
	}
	msg = secretParam.ReplaceAllString(msg, "${1}[omitido]")
	return bearerSecret.ReplaceAllString(msg, "${1}[omitido]")
}
