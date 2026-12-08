package mcpclient

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/oauth2"
	"gopkg.in/yaml.v3"

	"github.com/lucas-dev3/veronica/internal/safefile"
)

// readScopes is the exact set of scopes ever requested from Atlassian, and
// the most a stored token may carry: no write scope.
var readScopes = []string{
	"read:me", "read:account", "offline_access",
	"read:jira:agent-interface", "search:jira:agent-interface",
	"read:confluence:agent-interface", "search:confluence:agent-interface",
}

// ErrNoLogin means there is no usable token for the server: never logged in,
// logged out, or the token was refused and could not be renewed.
var ErrNoLogin = errors.New("mcp: sem login no servidor")

// ErrRefreshFailed means renewing the token failed for a reason that may
// pass (no answer, a 5xx or 429): the stored token is kept and a later
// attempt may renew it; logging in again is not needed.
var ErrRefreshFailed = errors.New("mcp: falha temporária ao renovar o token")

const refreshTimeout = 20 * time.Second

// tokenRecord is what mcp_tokens.yaml keeps per server: the token and enough
// of the OAuth client to renew it after a restart.
type tokenRecord struct {
	URL          string    `yaml:"url"`
	ClientID     string    `yaml:"client_id"`
	ClientSecret string    `yaml:"client_secret,omitempty"`
	AuthURL      string    `yaml:"auth_url"`
	TokenURL     string    `yaml:"token_url"`
	AuthStyle    int       `yaml:"auth_style"`
	Scopes       []string  `yaml:"scopes"`
	AccessToken  string    `yaml:"access_token"`
	TokenType    string    `yaml:"token_type,omitempty"`
	RefreshToken string    `yaml:"refresh_token,omitempty"`
	Expiry       time.Time `yaml:"expiry,omitempty"`
}

func newRecord(url string, cfg *oauth2.Config, tok *oauth2.Token) tokenRecord {
	r := tokenRecord{
		URL:          url,
		ClientID:     cfg.ClientID,
		ClientSecret: cfg.ClientSecret,
		AuthURL:      cfg.Endpoint.AuthURL,
		TokenURL:     cfg.Endpoint.TokenURL,
		AuthStyle:    int(cfg.Endpoint.AuthStyle),
		Scopes:       slices.Clone(cfg.Scopes),
	}
	r.setToken(tok)
	return r
}

func (r *tokenRecord) setToken(tok *oauth2.Token) {
	r.AccessToken, r.TokenType, r.RefreshToken, r.Expiry = tok.AccessToken, tok.TokenType, tok.RefreshToken, tok.Expiry
}

func (r tokenRecord) token() *oauth2.Token {
	return &oauth2.Token{AccessToken: r.AccessToken, TokenType: r.TokenType, RefreshToken: r.RefreshToken, Expiry: r.Expiry}
}

func (r tokenRecord) config() *oauth2.Config {
	return &oauth2.Config{
		ClientID:     r.ClientID,
		ClientSecret: r.ClientSecret,
		Endpoint:     oauth2.Endpoint{AuthURL: r.AuthURL, TokenURL: r.TokenURL, AuthStyle: oauth2.AuthStyle(r.AuthStyle)},
		Scopes:       slices.Clone(r.Scopes),
	}
}

// checkGrantedScope refuses a token whose reported scope has anything
// outside readScopes. A token that reports no scope is accepted: only the
// read scopes were requested.
func checkGrantedScope(tok *oauth2.Token) error {
	raw := tok.Extra("scope")
	if raw == nil {
		return nil
	}
	s, ok := raw.(string)
	if !ok {
		return errors.New("mcp: o servidor informou o escopo do token num formato desconhecido")
	}
	for _, sc := range strings.Fields(s) {
		if !slices.Contains(readScopes, sc) {
			return fmt.Errorf("mcp: o servidor concedeu um escopo não permitido (%q); token descartado", short(sc))
		}
	}
	return nil
}

// sameScopes reports whether got is exactly readScopes, in any order.
func sameScopes(got []string) bool {
	a, b := slices.Clone(got), slices.Clone(readScopes)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b)
}

// short cuts a server-provided string kept in an error message.
func short(s string) string {
	if len(s) > 60 {
		return s[:60] + "…"
	}
	return s
}

// tokenStore is mcp_tokens.yaml: server name -> tokenRecord, mode 0600.
// Every read and write happens under an exclusive flock on <path>.lock, so
// two sessions or two veronica processes never renew with the same refresh
// token nor lose a rotated one.
type tokenStore struct{ path string }

func (s tokenStore) withLock(fn func() error) error {
	return s.withLockCtx(context.Background(), fn)
}

// lockPoll is how often a wait for the lock held elsewhere checks again.
const lockPoll = 20 * time.Millisecond

// withLockCtx is withLock whose wait for the lock ends with ctx.
func (s tokenStore) withLockCtx(ctx context.Context, fn func() error) error {
	if s.path == "" {
		return errors.New("mcp: caminho do arquivo de tokens não configurado")
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	lock, err := os.OpenFile(s.path+".lock", os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close() // closing releases the lock
	for {
		err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			break
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(lockPoll):
		}
	}
	return fn()
}

// load reads the file; the caller holds the lock. A missing file is empty;
// an invalid one is an error and is never overwritten.
func (s tokenStore) load() (map[string]tokenRecord, error) {
	out := map[string]tokenRecord{}
	data, err := os.ReadFile(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, fmt.Errorf("mcp: lendo %s: %w", s.path, err)
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&out); err != nil && !errors.Is(err, io.EOF) {
		// yaml errors quote no values, only lines and field names
		return nil, fmt.Errorf("mcp: %s inválido", s.path)
	}
	if out == nil {
		out = map[string]tokenRecord{}
	}
	return out, nil
}

// save writes all; the caller holds the lock.
func (s tokenStore) save(all map[string]tokenRecord) error {
	data, err := yaml.Marshal(all)
	if err == nil {
		err = safefile.WriteAtomic(s.path, data, ".mcp_tokens-")
	}
	if err != nil {
		return fmt.Errorf("mcp: gravando %s: %w", s.path, err)
	}
	return nil
}

func (s tokenStore) get(name string) (rec tokenRecord, ok bool, err error) {
	err = s.withLock(func() error {
		all, err := s.load()
		rec, ok = all[name]
		return err
	})
	return rec, ok, err
}

func (s tokenStore) put(name string, rec tokenRecord) error {
	return s.withLock(func() error {
		all, err := s.load()
		if err != nil {
			return err
		}
		all[name] = rec
		return s.save(all)
	})
}

func (s tokenStore) remove(name string) error {
	return s.withLock(func() error {
		all, err := s.load()
		if err != nil {
			return err
		}
		if _, ok := all[name]; !ok {
			return nil
		}
		delete(all, name)
		return s.save(all)
	})
}

// storedSource is the token source of a connection. It keeps the current
// token in memory and, once it expires, renews it under the file lock from
// what is stored, so the refresh token used is always the latest one.
type storedSource struct {
	store     tokenStore
	name, url string
	http      *http.Client    // must refuse cross-origin redirects (Client.httpClient)
	inflight  *sync.WaitGroup // the Client's; nil: not tracked

	mu  sync.Mutex
	cur *oauth2.Token
}

func (s *storedSource) Token() (*oauth2.Token, error) {
	defer s.track()()
	return s.fetch(context.Background())
}

// track counts a fetch in the Client's inflight from now until the
// returned func is called.
func (s *storedSource) track() func() {
	if s.inflight == nil {
		return func() {}
	}
	s.inflight.Add(1)
	return s.inflight.Done
}

// tokenCtx is Token whose wait ends with ctx. The work goes on without the
// caller: a refresh already sent finishes (with its own timeout) and the
// rotated refresh token is stored, or it would be lost.
func (s *storedSource) tokenCtx(ctx context.Context) (*oauth2.Token, error) {
	done := s.track() // before the goroutine: Wait must see it at once
	if ctx.Done() == nil {
		defer done()
		return s.fetch(ctx)
	}
	type result struct {
		tok *oauth2.Token
		err error
	}
	ch := make(chan result, 1)
	go func() {
		defer done()
		tok, err := s.fetch(ctx)
		ch <- result{tok, err}
	}()
	select {
	case r := <-ch:
		return r.tok, r.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// fetch returns the current token, renewing it when expired. ctx bounds
// only the wait for the file lock, never the refresh itself.
func (s *storedSource) fetch(ctx context.Context) (*oauth2.Token, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cur.Valid() {
		return s.cur, nil
	}
	var out *oauth2.Token
	err := s.store.withLockCtx(ctx, func() error {
		all, err := s.store.load()
		if err != nil {
			return err
		}
		rec, ok := all[s.name]
		if !ok || rec.URL != s.url || (rec.AccessToken == "" && rec.RefreshToken == "") {
			return ErrNoLogin
		}
		tok := rec.token()
		if tok.Valid() { // another session may have renewed it already
			out = tok
			return nil
		}
		drop := func(why error) error {
			delete(all, s.name)
			if err := s.store.save(all); err != nil {
				return err
			}
			return why
		}
		if tok.RefreshToken == "" {
			return drop(fmt.Errorf("%w: o token expirou e não pode ser renovado", ErrNoLogin))
		}
		ctx, cancel := context.WithTimeout(context.Background(), refreshTimeout)
		defer cancel()
		hc := s.http
		if hc == nil {
			hc = (&Client{}).httpClient() // never oauth2's default: it follows any redirect
		}
		ctx = context.WithValue(ctx, oauth2.HTTPClient, hc)
		nt, err := rec.config().TokenSource(ctx, tok).Token()
		if err != nil {
			var re *oauth2.RetrieveError
			if errors.As(err, &re) {
				status := 0
				if re.Response != nil {
					status = re.Response.StatusCode
				}
				if status >= 500 || status == http.StatusTooManyRequests {
					// The server is in trouble, not the token: kept for a retry.
					return fmt.Errorf("%w: o servidor de autorização respondeu %d; tente de novo mais tarde", ErrRefreshFailed, status)
				}
				why := fmt.Errorf("%w: renovação recusada (%q)", ErrNoLogin, short(re.ErrorCode))
				if re.ErrorCode == "invalid_grant" {
					return drop(why) // the refresh token is dead
				}
				return why
			}
			// No answer (network, timeout, refused redirect): kept for a retry.
			return fmt.Errorf("%w: %s; tente de novo mais tarde", ErrRefreshFailed, safeError(err))
		}
		if err := checkGrantedScope(nt); err != nil {
			// The old refresh token may be spent already: nothing usable is left.
			return drop(fmt.Errorf("%w: %v", ErrNoLogin, err))
		}
		rec.setToken(nt)
		all[s.name] = rec
		if err := s.store.save(all); err != nil {
			return err
		}
		out = nt
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.cur = out
	return out, nil
}
