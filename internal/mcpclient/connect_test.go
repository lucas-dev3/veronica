package mcpclient

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

func login(t *testing.T, f *fakeAtlassian, c *Client) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := c.Login(ctx, "atlassian", browser(t, f, "", nil)); err != nil {
		t.Fatal(err)
	}
}

// useSession lists the tools and calls the read-only one.
func useSession(t *testing.T, s *Session) {
	t.Helper()
	got, skipped := s.Tools()
	if len(got) != 1 || got[0].Name() != "atlassian__getJiraIssue" || len(skipped) != 0 {
		names := []string{}
		for _, g := range got {
			names = append(names, g.Name())
		}
		t.Fatalf("tools %v skipped %v", names, skipped)
	}
	out, err := got[0].Run(context.Background(), []byte(`{"issueIdOrKey":"PROJ-1"}`))
	if err != nil || out != "PROJ-1: ok" {
		t.Fatalf("call: %q %v", out, err)
	}
}

func TestConnect_UsesStoredToken(t *testing.T) {
	f := newFake(t)
	dir := t.TempDir()
	login(t, f, newTestClient(t, f, dir))
	s, err := newTestClient(t, f, dir).Connect(context.Background(), "atlassian")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	useSession(t, s)
	if regs, refreshes, _ := f.stats(); regs != 1 || refreshes != 0 {
		t.Errorf("registrations %d refreshes %d", regs, refreshes)
	}
}

func TestConnect_RefreshSurvivesRestart(t *testing.T) {
	f := newFake(t)
	f.expiresIn = 1 // below oauth2's expiry margin: every use refreshes
	dir := t.TempDir()
	login(t, f, newTestClient(t, f, dir))
	f.expireAccess()

	// A new Client, as after a restart.
	c := newTestClient(t, f, dir)
	s, err := c.Connect(context.Background(), "atlassian")
	if err != nil {
		t.Fatal(err)
	}
	useSession(t, s)
	s.Close()
	regs, refreshes, _ := f.stats()
	if regs != 1 || refreshes == 0 {
		t.Errorf("registrations %d refreshes %d", regs, refreshes)
	}
	valid := f.validRefreshTokens()
	data, _ := os.ReadFile(c.TokensPath)
	if len(valid) != 1 || !strings.Contains(string(data), valid[0]) {
		t.Errorf("stored refresh token is not the live one %v:\n%s", valid, data)
	}
}

func TestConnect_ConcurrentRefresh(t *testing.T) {
	f := newFake(t)
	f.expiresIn = 1
	f.refreshDelay = 50 * time.Millisecond
	dir := t.TempDir()
	login(t, f, newTestClient(t, f, dir))
	f.expireAccess()

	var wg sync.WaitGroup
	errs := make([]error, 4)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// separate Clients: separate state, as two veronica processes
			s, err := newTestClient(t, f, dir).Connect(context.Background(), "atlassian")
			if err == nil {
				got, _ := s.Tools()
				if len(got) == 1 {
					_, err = got[0].Run(context.Background(), []byte(`{}`))
				}
				s.Close()
			}
			errs[i] = err
		}()
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Errorf("session %d: %v", i, err)
		}
	}
	valid := f.validRefreshTokens()
	data, _ := os.ReadFile(newTestClient(t, f, dir).TokensPath)
	if len(valid) != 1 || !strings.Contains(string(data), valid[0]) {
		t.Errorf("stored refresh token is not the live one %v:\n%s", valid, data)
	}
}

func TestConnect_NoLogin(t *testing.T) {
	t.Run("no token", func(t *testing.T) {
		f := newFake(t)
		c := newTestClient(t, f, t.TempDir())
		_, err := c.Connect(context.Background(), "atlassian")
		if !errors.Is(err, ErrNoLogin) {
			t.Fatalf("err = %v", err)
		}
		if regs, _, _ := f.stats(); regs != 0 {
			t.Errorf("Connect registered %d clients", regs)
		}
		noFile(t, c.TokensPath)
	})
	t.Run("refresh refused", func(t *testing.T) {
		f := newFake(t)
		f.expiresIn = 1
		dir := t.TempDir()
		login(t, f, newTestClient(t, f, dir))
		f.expireAccess()
		f.revokeRefresh()
		c := newTestClient(t, f, dir)
		_, err := c.Connect(context.Background(), "atlassian")
		if !errors.Is(err, ErrNoLogin) {
			t.Fatalf("err = %v", err)
		}
		noSecrets(t, err)
		if regs, _, _ := f.stats(); regs != 1 {
			t.Errorf("Connect registered a client (%d)", regs)
		}
		if c.LoggedIn("atlassian") {
			t.Error("a refused refresh token is still reported as logged in")
		}
	})
	t.Run("server refuses the token", func(t *testing.T) {
		f := newFake(t)
		dir := t.TempDir()
		login(t, f, newTestClient(t, f, dir))
		f.expireAccess() // locally still valid (no expiry), server says 401
		_, _, before := f.stats()
		_, err := newTestClient(t, f, dir).Connect(context.Background(), "atlassian")
		if !errors.Is(err, ErrNoLogin) {
			t.Fatalf("err = %v", err)
		}
		noSecrets(t, err)
		regs, _, after := f.stats()
		if regs != 1 || after == before {
			t.Errorf("registrations %d, 401s %d -> %d", regs, before, after)
		}
	})
	t.Run("refresh widens scope", func(t *testing.T) {
		f := newFake(t)
		f.expiresIn = 1
		dir := t.TempDir()
		login(t, f, newTestClient(t, f, dir))
		f.expireAccess()
		f.mu.Lock()
		f.reportScope = strings.Join(readScopes, " ") + " write:jira-work"
		f.mu.Unlock()
		c := newTestClient(t, f, dir)
		_, err := c.Connect(context.Background(), "atlassian")
		if !errors.Is(err, ErrNoLogin) {
			t.Fatalf("err = %v", err)
		}
		noSecrets(t, err)
		if data, _ := os.ReadFile(c.TokensPath); strings.Contains(string(data), "write:") || c.LoggedIn("atlassian") {
			t.Errorf("widened token kept:\n%s", data)
		}
	})
	t.Run("step-up", func(t *testing.T) {
		f := newFake(t)
		dir := t.TempDir()
		login(t, f, newTestClient(t, f, dir))
		f.mu.Lock()
		f.stepUp = true
		f.mu.Unlock()
		_, err := newTestClient(t, f, dir).Connect(context.Background(), "atlassian")
		if err == nil {
			t.Fatal("connected despite the 403")
		}
		if regs, _, _ := f.stats(); regs != 1 {
			t.Errorf("registrations %d", regs)
		}
	})
}

// A redirect from the token endpoint must not carry the refresh token to
// another host.
func TestConnect_RefreshNotRedirected(t *testing.T) {
	var mu sync.Mutex
	hits := 0
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits++
		mu.Unlock()
		http.Error(w, "no", http.StatusTeapot)
	}))
	defer other.Close()

	f := newFake(t)
	f.expiresIn = 1
	dir := t.TempDir()
	login(t, f, newTestClient(t, f, dir))
	f.expireAccess()
	f.mu.Lock()
	f.tokenRedirect = other.URL + "/token"
	f.mu.Unlock()

	_, err := newTestClient(t, f, dir).Connect(context.Background(), "atlassian")
	if err == nil {
		t.Fatal("connected through a redirected refresh")
	}
	noSecrets(t, err)
	mu.Lock()
	defer mu.Unlock()
	if hits != 0 {
		t.Errorf("the other host got %d requests", hits)
	}
}

// connectAsync runs Connect and fails the test if it does not return within
// limit (a blocked Connect must not hang the test run).
func connectAsync(t *testing.T, c *Client, ctx context.Context, limit time.Duration) (*Session, error) {
	t.Helper()
	type res struct {
		s   *Session
		err error
	}
	ch := make(chan res, 1)
	go func() {
		s, err := c.Connect(ctx, "atlassian")
		ch <- res{s, err}
	}()
	select {
	case r := <-ch:
		return r.s, r.err
	case <-time.After(limit):
		t.Fatalf("Connect did not return within %s", limit)
		return nil, nil
	}
}

// Cancelling while another process holds the token file lock returns the
// cancellation at once.
func TestConnect_CancelWhileWaitingForTokenLock(t *testing.T) {
	f := newFake(t)
	dir := t.TempDir()
	c := newTestClient(t, f, dir)
	login(t, f, c)
	lock, err := os.OpenFile(c.TokensPath+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, cancel)
	s, err := connectAsync(t, newTestClient(t, f, dir), ctx, 3*time.Second)
	if s != nil {
		s.Close()
	}
	if !errors.Is(err, context.Canceled) || errors.Is(err, ErrNoLogin) {
		t.Fatalf("err = %v", err)
	}
}

// Cancelling while a refresh is in flight returns early, but the refresh
// finishes and the rotated refresh token is stored.
func TestConnect_CancelDuringRefreshKeepsRotatedToken(t *testing.T) {
	f := newFake(t)
	f.expiresIn = 1 // below oauth2's expiry margin: every use refreshes
	dir := t.TempDir()
	login(t, f, newTestClient(t, f, dir))
	f.expireAccess()
	f.mu.Lock()
	f.refreshDelay = 400 * time.Millisecond
	f.mu.Unlock()
	c := newTestClient(t, f, dir)
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, cancel)
	start := time.Now()
	s, err := connectAsync(t, c, ctx, 3*time.Second)
	if s != nil {
		s.Close()
	}
	if !errors.Is(err, context.Canceled) || time.Since(start) >= 400*time.Millisecond {
		t.Fatalf("err = %v after %s", err, time.Since(start))
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		valid := f.validRefreshTokens()
		data, _ := os.ReadFile(c.TokensPath)
		if _, refreshes, _ := f.stats(); refreshes == 1 && len(valid) == 1 && strings.Contains(string(data), valid[0]) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("rotated refresh token not stored: valid %v\n%s", valid, data)
		}
		time.Sleep(20 * time.Millisecond)
	}
	// The detached refresh may still be writing in the temporary folder.
	wctx, wcancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer wcancel()
	if err := c.Wait(wctx); err != nil {
		t.Fatal(err)
	}
}

// Wait returns only once a refresh left running by a cancelled Connect has
// stored the rotated refresh token; with nothing in flight it returns at once.
func TestClient_WaitForDetachedRefresh(t *testing.T) {
	f := newFake(t)
	f.expiresIn = 1
	dir := t.TempDir()
	login(t, f, newTestClient(t, f, dir))
	f.expireAccess()
	f.mu.Lock()
	f.refreshDelay = 400 * time.Millisecond
	f.mu.Unlock()
	c := newTestClient(t, f, dir)
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)
	if _, err := connectAsync(t, c, ctx, 3*time.Second); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	wctx, wcancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer wcancel()
	if err := c.Wait(wctx); err != nil {
		t.Fatal(err)
	}
	valid := f.validRefreshTokens()
	data, _ := os.ReadFile(c.TokensPath)
	if len(valid) != 1 || !strings.Contains(string(data), valid[0]) {
		t.Fatalf("Wait returned before the rotated token was stored: valid %v\n%s", valid, data)
	}
	short, scancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer scancel()
	if err := c.Wait(short); err != nil {
		t.Fatalf("idle Wait: %v", err)
	}
}

// A Wait bounded by a context that ends first reports it.
func TestClient_WaitBounded(t *testing.T) {
	f := newFake(t)
	f.expiresIn = 1
	dir := t.TempDir()
	login(t, f, newTestClient(t, f, dir))
	f.expireAccess()
	f.mu.Lock()
	f.refreshDelay = 500 * time.Millisecond
	f.mu.Unlock()
	c := newTestClient(t, f, dir)
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)
	connectAsync(t, c, ctx, 3*time.Second)
	short, scancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer scancel()
	if err := c.Wait(short); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Wait = %v", err)
	}
	c.Wait(context.Background())
}

// A refresh that fails for a passing reason (no answer, 5xx) is not a lost
// login: the error is not ErrNoLogin, says nothing of logging in again,
// quotes no response nor token, and the stored token is kept, so the next
// attempt, once the server is back, renews it.
func TestConnect_RefreshTemporaryFailure(t *testing.T) {
	for _, tc := range []struct {
		name string
		set  func(f *fakeAtlassian)
	}{
		{"503", func(f *fakeAtlassian) { f.tokenStatus = http.StatusServiceUnavailable }},
		{"500", func(f *fakeAtlassian) { f.tokenStatus = http.StatusInternalServerError }},
		{"network", func(f *fakeAtlassian) { f.tokenHangup = true }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake(t)
			f.expiresIn = 1
			dir := t.TempDir()
			login(t, f, newTestClient(t, f, dir))
			f.expireAccess()
			before, _ := os.ReadFile(filepath.Join(dir, "mcp_tokens.yaml"))
			f.mu.Lock()
			tc.set(f)
			f.mu.Unlock()
			c := newTestClient(t, f, dir)
			_, err := c.Connect(context.Background(), "atlassian")
			if err == nil || errors.Is(err, ErrNoLogin) || !errors.Is(err, ErrRefreshFailed) {
				t.Fatalf("err = %v", err)
			}
			noSecrets(t, err)
			if strings.Contains(err.Error(), "login") || strings.Contains(err.Error(), "rt-") || strings.Contains(err.Error(), "at-") {
				t.Fatalf("err = %v", err)
			}
			if after, _ := os.ReadFile(c.TokensPath); string(after) != string(before) || !c.LoggedIn("atlassian") {
				t.Fatalf("stored token changed:\n%s", after)
			}
			f.mu.Lock()
			f.tokenStatus, f.tokenHangup = 0, false
			f.mu.Unlock()
			s, err := newTestClient(t, f, dir).Connect(context.Background(), "atlassian")
			if err != nil {
				t.Fatalf("after the server came back: %v", err)
			}
			s.Close()
		})
	}
}

// A refresh refused with an OAuth error other than invalid_grant (e.g.
// invalid_client) still means logging in again.
func TestConnect_RefreshRefusedIsNoLogin(t *testing.T) {
	f := newFake(t)
	f.expiresIn = 1
	dir := t.TempDir()
	login(t, f, newTestClient(t, f, dir))
	f.expireAccess()
	f.mu.Lock()
	f.tokenStatus = http.StatusUnauthorized
	f.mu.Unlock()
	_, err := newTestClient(t, f, dir).Connect(context.Background(), "atlassian")
	if !errors.Is(err, ErrNoLogin) || errors.Is(err, ErrRefreshFailed) {
		t.Fatalf("err = %v", err)
	}
	noSecrets(t, err)
}

// A server offering only some of AtlassianReadTools: Missing names the
// others, in the list's order; write tools never count.
func TestSession_MissingTools(t *testing.T) {
	f := newFake(t)
	dir := t.TempDir()
	login(t, f, newTestClient(t, f, dir))
	s, err := newTestClient(t, f, dir).Connect(context.Background(), "atlassian")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	want := []string{"getAccessibleAtlassianResources", "atlassianUserInfo", "getConfluenceContent",
		"searchConfluence", "listJiraIssueComments", "searchJiraIssuesUsingJql"}
	if got := s.Missing(); !slices.Equal(got, want) {
		t.Fatalf("missing = %v", got)
	}
}
