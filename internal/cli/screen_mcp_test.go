package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/lucas-dev3/veronica/internal/mcpclient"
	"github.com/lucas-dev3/veronica/internal/tui"
)

func TestTUIOptions_MCPServersListsRegisteredNames(t *testing.T) {
	if got := tuiOptions(Deps{}).MCPServers(); got != nil {
		t.Errorf("without client: %v", got)
	}
	servers := mcpclient.Servers{Path: filepath.Join(t.TempDir(), "mcp.yaml")}
	opts := tuiOptions(Deps{MCP: &mcpclient.Client{Servers: servers}})
	if got := opts.MCPServers(); got != nil {
		t.Errorf("no file: %v", got)
	}
	if err := servers.Add(mcpclient.Server{Name: "atlassian", URL: mcpclient.AtlassianURL}); err != nil {
		t.Fatal(err)
	}
	if got := opts.MCPServers(); !reflect.DeepEqual(got, []tui.MCPServer{{Name: "atlassian", Service: "Atlassian"}}) {
		t.Errorf("got %v", got)
	}
}

func newScreenMCPForTest(t *testing.T) (*screenMCP, *int, string) {
	t.Helper()
	dir := t.TempDir()
	c := &mcpclient.Client{Servers: mcpclient.Servers{Path: filepath.Join(dir, "mcp.yaml")}, TokensPath: filepath.Join(dir, "mcp_tokens.yaml")}
	resets := 0
	return &screenMCP{c: c, reset: func() { resets++ }, life: context.Background()}, &resets, dir
}

func TestScreenMCP_AddRefusesLongNameOnField(t *testing.T) {
	s, _, _ := newScreenMCPForTest(t)
	err := s.Add("um-nome-bem-comprido")
	var fe tui.FieldError
	if !errors.As(err, &fe) || fe.Field != tui.FieldMCPName {
		t.Fatalf("err = %v", err)
	}
	if err := s.Add("atlassian"); err != nil {
		t.Fatal(err)
	}
	if err := s.Add("atlassian"); !errors.As(err, &fe) {
		t.Fatalf("repeated name: %v", err)
	}
	if got, _ := s.List(); !reflect.DeepEqual(got, []tui.MCPServer{{Name: "atlassian", Service: "Atlassian"}}) {
		t.Fatalf("list %v", got)
	}
}

func TestScreenMCP_RemoveForgetsTokenAndResetsRunners(t *testing.T) {
	s, resets, dir := newScreenMCPForTest(t)
	if err := s.Add("atlassian"); err != nil {
		t.Fatal(err)
	}
	tokens := filepath.Join(dir, "mcp_tokens.yaml")
	if err := os.WriteFile(tokens, []byte("atlassian:\n  url: "+mcpclient.AtlassianURL+"\n  access_token: abc\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !s.c.LoggedIn("atlassian") {
		t.Fatal("fixture not logged in")
	}
	if err := s.Remove("atlassian"); err != nil {
		t.Fatal(err)
	}
	if s.c.LoggedIn("atlassian") {
		t.Fatal("token kept after remove")
	}
	if got, _ := s.List(); len(got) != 0 || *resets != 1 {
		t.Fatalf("list %v resets %d", got, *resets)
	}
	if err := s.Add("atlassian"); err != nil {
		t.Fatal(err)
	}
	if err := s.Logout("atlassian"); err != nil || *resets != 2 {
		t.Fatalf("logout err %v resets %d", err, *resets)
	}
}

func TestScreenMCP_CheckIsHonest(t *testing.T) {
	s, _, _ := newScreenMCPForTest(t)
	if err := s.Add("atlassian"); err != nil {
		t.Fatal(err)
	}
	if st := s.Check(context.Background(), "atlassian"); st.State != tui.MCPNoLogin {
		t.Fatalf("no token: %+v", st)
	}
	if st := s.Check(context.Background(), "nao-existe"); st.State != tui.MCPError {
		t.Fatalf("unknown: %+v", st)
	}
}

func TestScreenMCP_FailedLoginDoesNotReset(t *testing.T) {
	s, resets, _ := newScreenMCPForTest(t)
	life, end := context.WithCancel(context.Background())
	s.life = life
	end()
	// The server is not registered (no network) and the screen is over.
	if err := s.Login(context.Background(), "atlassian", func(string) {}); err == nil {
		t.Fatal("login after the screen ended")
	}
	if *resets != 0 {
		t.Fatal("reset after a failed login")
	}
}

func TestOpenBrowser_PassesURLAsArgument(t *testing.T) {
	const u = "https://auth.example.com/authorize?a=1&b=2&scope=read%3Ame"
	var calls [][]string
	run := func(_ context.Context, name string, args ...string) error {
		calls = append(calls, append([]string{name}, args...))
		if name != "powershell.exe" {
			return errors.New("falhou")
		}
		return nil
	}
	look := func(name string) (string, error) { return name, nil }
	if err := openBrowser(u, "linux", true, look, run); err != nil {
		t.Fatal(err)
	}
	want := [][]string{{"wslview", u}, {"powershell.exe", "-NoProfile", "-NonInteractive", "-Command", "Start-Process '" + u + "'"}}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("calls %q", calls)
	}
	calls = nil
	if err := openBrowser(u, "linux", false, look, run); err == nil || len(calls) != 1 || calls[0][0] != "xdg-open" {
		t.Fatalf("not WSL: err %v calls %q", err, calls)
	}
	for _, bad := range []string{"https://x.example/'; calc; '", "http://x.example/", "https://x.example/a b", "https://x.example/\"x", "https://x.example/`x", "https://x.example/$(calc)", "https://x.example/a;b", "https://x.example/!x"} {
		calls = nil
		if err := openBrowser(bad, "linux", true, look, run); err == nil || len(calls) != 0 {
			t.Errorf("%q: err %v calls %q", bad, err, calls)
		}
	}
}

// leakyTransport fails every request with an error that quotes the
// request's Authorization header, as a careless library might.
type leakyTransport struct{}

func (leakyTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return nil, fmt.Errorf("conexão recusada; pedido tinha Authorization: %s", r.Header.Get("Authorization"))
}

// The stored token reaches the connection, and the connection fails with
// an error quoting it: no frame of /mcp shows it.
func TestOpenScreen_MCPNoFrameHoldsToken(t *testing.T) {
	const token = "SEGREDO-do-token-xyz"
	e, _, _ := tuiEnv(t)
	dir := t.TempDir()
	c := &mcpclient.Client{Servers: mcpclient.Servers{Path: filepath.Join(dir, "mcp.yaml")},
		TokensPath: filepath.Join(dir, "mcp_tokens.yaml"), HTTP: &http.Client{Transport: leakyTransport{}}}
	if err := c.Servers.Add(mcpclient.Server{Name: "atlassian", URL: mcpclient.AtlassianURL}); err != nil {
		t.Fatal(err)
	}
	rec := "atlassian:\n  url: " + mcpclient.AtlassianURL + "\n  client_id: cid\n  auth_url: https://auth.example/a\n  token_url: https://auth.example/t\n  scopes: [read:me]\n  access_token: " + token + "\n  token_type: Bearer\n  expiry: 2999-01-01T00:00:00Z\n"
	if err := os.WriteFile(c.TokensPath, []byte(rec), 0o600); err != nil {
		t.Fatal(err)
	}
	e.d.MCP = c
	var frames []string
	e.d.RunTUI = func(ctx context.Context, m tea.Model) (tea.Model, error) {
		m, _ = m.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
		m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("/mcp")})
		m, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
		frames = append(frames, m.View())
		for _, msg := range runBatch(cmd) {
			m, _ = m.Update(msg)
		}
		frames = append(frames, m.View())
		return m, nil
	}
	if code := e.run(); code != 0 {
		t.Fatalf("code %d err %q", code, e.err)
	}
	last := frames[len(frames)-1]
	if !strings.Contains(last, "Estado: erro") || !strings.Contains(last, "rejected by transport") {
		t.Fatalf("the failed connection is not shown:\n%s", last)
	}
	// The screen cuts the reason; the whole error must not hold it either.
	// It must show the header the transport quoted, with the token blanked:
	// otherwise the token never reached the request and nothing was tested.
	_, err := c.Connect(context.Background(), "atlassian")
	if err == nil || !strings.Contains(err.Error(), "conexão recusada") || strings.Contains(err.Error(), token) ||
		!strings.Contains(err.Error(), "Bearer [omitido]") {
		t.Fatalf("connect error %v", err)
	}
	for i, f := range frames {
		if strings.Contains(f, token) {
			t.Fatalf("frame %d holds the token:\n%s", i, f)
		}
	}
}

// runBatch runs cmd and the commands of its batches, returning their messages.
func runBatch(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	msg := cmd()
	if b, ok := msg.(tea.BatchMsg); ok {
		var out []tea.Msg
		for _, c := range b {
			out = append(out, runBatch(c)...)
		}
		return out
	}
	if msg == nil {
		return nil
	}
	return []tea.Msg{msg}
}

func TestOpenBrowser_Mac(t *testing.T) {
	var calls []string
	look := func(n string) (string, error) { return n, nil }
	run := func(_ context.Context, prog string, _ ...string) error { calls = append(calls, prog); return nil }
	if err := openBrowser("https://auth.example.com/x", "darwin", false, look, run); err != nil || len(calls) != 1 || calls[0] != "open" {
		t.Fatalf("err %v calls %v", err, calls)
	}
}
