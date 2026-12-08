package mcpclient

import (
	"context"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/oauth2"
)

func noFile(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("%s exists (err %v)", path, err)
	}
}

func noSecrets(t *testing.T, err error) {
	t.Helper()
	if err != nil && (strings.Contains(err.Error(), fakeSecretMarker) || strings.Contains(err.Error(), "code=")) {
		t.Errorf("error leaks a secret: %v", err)
	}
}

func TestLogin_StoresToken0600(t *testing.T) {
	f := newFake(t)
	dir := t.TempDir()
	c := newTestClient(t, f, dir)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// A callback with a wrong state is refused; the right one is then accepted.
	show := func(authURL string) {
		go func() {
			good := f.approve(authURL, "")
			u, _ := url.Parse(good)
			q := u.Query()
			q.Set("state", "outro")
			u.RawQuery = q.Encode()
			resp, err := http.Get(u.String())
			if err != nil {
				t.Errorf("bad state callback: %v", err)
				return
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusBadRequest {
				t.Errorf("wrong state: status %d", resp.StatusCode)
			}
			resp, err = http.Get(good)
			if err != nil {
				t.Errorf("callback: %v", err)
				return
			}
			resp.Body.Close()
		}()
	}
	if err := c.Login(ctx, "atlassian", show); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(c.TokensPath)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode: %v %v", fi, err)
	}
	data, _ := os.ReadFile(c.TokensPath)
	for _, want := range []string{"atlassian:", "client_id: client-1", "refresh_token: rt-", f.srv.URL + "/token"} {
		if !strings.Contains(string(data), want) {
			t.Errorf("tokens file lacks %q:\n%s", want, data)
		}
	}
	if !c.LoggedIn("atlassian") || c.LoggedIn("outro") {
		t.Error("LoggedIn")
	}
	if err := c.Logout("atlassian"); err != nil {
		t.Fatal(err)
	}
	if c.LoggedIn("atlassian") {
		t.Error("still logged in after Logout")
	}
}

func TestLogin_WrongIssRefused(t *testing.T) {
	for _, advertised := range []bool{false, true} {
		f := newFake(t)
		f.advertiseIss = advertised
		dir := t.TempDir()
		c := newTestClient(t, f, dir)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		var shown []string
		err := c.Login(ctx, "atlassian", browser(t, f, "https://evil.example", &shown))
		cancel()
		if err == nil {
			t.Fatalf("advertised=%v: wrong iss accepted", advertised)
		}
		noSecrets(t, err)
		noFile(t, c.TokensPath)
		// The SDK's retry after a failed authorization must not register
		// another client nor ask the user again.
		if regs, _, _ := f.stats(); regs != 1 || len(shown) != 1 {
			t.Errorf("advertised=%v: %d registrations, %d prompts", advertised, regs, len(shown))
		}
	}
}

func TestLogin_RequestsOnlyReadScopes(t *testing.T) {
	f := newFake(t)
	f.extraAdvertised = []string{"write:confluence-content"}
	c := newTestClient(t, f, t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var shown []string
	if err := c.Login(ctx, "atlassian", browser(t, f, "", &shown)); err != nil {
		t.Fatal(err)
	}
	if len(shown) != 1 {
		t.Fatalf("prompts: %d", len(shown))
	}
	u, _ := url.Parse(shown[0])
	got := strings.Fields(u.Query().Get("scope"))
	want := []string{"read:me", "read:account", "offline_access", "read:jira:agent-interface",
		"search:jira:agent-interface", "read:confluence:agent-interface", "search:confluence:agent-interface"}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("scope = %v, want %v", got, want)
	}
}

func TestLogin_RefusesWiderGrantedScope(t *testing.T) {
	f := newFake(t)
	f.reportScope = strings.Join(readScopes, " ") + " write:jira-work"
	c := newTestClient(t, f, t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	err := c.Login(ctx, "atlassian", browser(t, f, "", nil))
	if err == nil {
		t.Fatal("token with a write scope accepted")
	}
	noSecrets(t, err)
	noFile(t, c.TokensPath)
}

func TestLogin_RefusesStepUp(t *testing.T) {
	f := newFake(t)
	f.stepUp = true
	c := newTestClient(t, f, t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var shown []string
	err := c.Login(ctx, "atlassian", browser(t, f, "", &shown))
	if err == nil {
		t.Fatal("login with a step-up demand succeeded")
	}
	noSecrets(t, err)
	noFile(t, c.TokensPath)
	if len(shown) != 1 {
		t.Errorf("asked the user %d times", len(shown))
	}
	for _, s := range shown {
		if strings.Contains(s, "write") {
			t.Errorf("write scope requested: %s", s)
		}
	}
}

func TestLogin_CancelFreesPortAndStoresNothing(t *testing.T) {
	f := newFake(t)
	c := newTestClient(t, f, t.TempDir())
	ctx, cancel := context.WithCancel(context.Background())
	var redirect string
	done := make(chan error, 1)
	go func() {
		done <- c.Login(ctx, "atlassian", func(authURL string) {
			u, _ := url.Parse(authURL)
			redirect = u.Query().Get("redirect_uri")
			cancel()
		})
	}()
	var err error
	select {
	case err = <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("Login did not return after cancel")
	}
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
	ru, perr := url.Parse(redirect)
	if perr != nil || ru.Hostname() != "127.0.0.1" || ru.Port() == "" {
		t.Fatalf("redirect %q", redirect)
	}
	ln, lerr := net.Listen("tcp", ru.Host)
	if lerr != nil {
		t.Fatalf("port still taken: %v", lerr)
	}
	ln.Close()
	noFile(t, c.TokensPath)
}

func TestLogin_UnknownServer(t *testing.T) {
	f := newFake(t)
	c := newTestClient(t, f, t.TempDir())
	if err := c.Login(context.Background(), "nao-existe", func(string) { t.Error("prompted") }); err == nil {
		t.Fatal("unknown server accepted")
	}
}

func TestSafeError_DropsSecrets(t *testing.T) {
	for _, err := range []error{
		&oauth2.RetrieveError{Response: &http.Response{StatusCode: 400}, Body: []byte(`{"refresh_token":"SEKRET"}`), ErrorCode: "invalid_grant"},
		errors.New(`failed to register client: successful registration response {"client_secret":"SEKRET"}`),
		errors.New(`token exchange failed: oauth2: cannot fetch token: 400 Bad Request Response: {"access_token":"SEKRET"}`),
		errors.New(`bad request code=SEKRET&state=x`),
		errors.New(`header Authorization: Bearer SEKRET`),
	} {
		if got := safeError(err); strings.Contains(got, "SEKRET") {
			t.Errorf("leaked: %s", got)
		}
	}
}

// Wait covers a login under way: the process must not exit while the token
// of a login may still be saved.
func TestLogin_WaitCoversLogin(t *testing.T) {
	f := newFake(t)
	c := newTestClient(t, f, t.TempDir())
	ctx, cancel := context.WithCancel(context.Background())
	shown := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- c.Login(ctx, "atlassian", func(string) { close(shown) })
	}()
	<-shown
	wctx, wcancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer wcancel()
	if err := c.Wait(wctx); err == nil {
		t.Fatal("Wait returned while Login was under way")
	}
	cancel()
	<-done
	wctx2, wcancel2 := context.WithTimeout(context.Background(), 5*time.Second)
	defer wcancel2()
	if err := c.Wait(wctx2); err != nil {
		t.Fatalf("Wait after Login ended: %v", err)
	}
}

func TestMaxServerName_KeepsEveryToolName(t *testing.T) {
	n := MaxServerName()
	if n != 16 {
		t.Fatalf("MaxServerName = %d, want 16", n)
	}
	for _, tool := range AtlassianReadTools {
		if l := len(toolPrefix) + n + 2 + len(tool); l > maxNameLen {
			t.Errorf("%s: %d > %d", tool, l, maxNameLen)
		}
	}
}
