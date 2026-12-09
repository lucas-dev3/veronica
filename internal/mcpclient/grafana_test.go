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
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// TestMain also runs this test binary as a fake mcp-grafana over stdio.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "fake-mcp-grafana" {
		fakeGrafanaMCP(os.Args[2:])
		return
	}
	os.Exit(m.Run())
}

// fakeGrafanaMCP offers one allowed read tool, one write tool and the
// generic one. The allowed tool answers with what the process was given.
func fakeGrafanaMCP(args []string) {
	s := mcp.NewServer(&mcp.Implementation{Name: "fake", Version: "1"}, nil)
	add := func(name string, readOnly bool) {
		s.AddTool(&mcp.Tool{Name: name, InputSchema: map[string]any{"type": "object"},
			Annotations: &mcp.ToolAnnotations{ReadOnlyHint: readOnly}},
			func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				text := strings.Join(args, " ") + "|" + os.Getenv("GRAFANA_URL") + "|" +
					os.Getenv("GRAFANA_SERVICE_ACCOUNT_TOKEN") + "|" + os.Getenv("VERONICA_SEGREDO")
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}, nil
			})
	}
	add("search_dashboards", true)
	add("update_dashboard", false)
	add("grafana_api_request", true)
	_ = s.Run(context.Background(), &mcp.StdioTransport{})
}

// grafanaAPI is the part of Grafana the connection checks: the token.
func grafanaAPI(t *testing.T, token string) string {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/g/api/search" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Write([]byte("[]"))
	}))
	t.Cleanup(s.Close)
	return s.URL + "/g"
}

func grafanaClient(t *testing.T, url string) *Client {
	t.Helper()
	dir := t.TempDir()
	c := &Client{Servers: Servers{filepath.Join(dir, "mcp.yaml")}, TokensPath: filepath.Join(dir, "mcp_tokens.yaml")}
	c.grafanaCommand = func() (string, []string, error) { return os.Args[0], []string{"fake-mcp-grafana"}, nil }
	if err := c.Servers.Add(Server{Name: "prod", Kind: KindGrafana, URL: url}); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestGrafana_ConnectRunsTheProgramReadOnly(t *testing.T) {
	t.Setenv("VERONICA_SEGREDO", "nao-pode-vazar")
	url := grafanaAPI(t, "tok-1")
	c := grafanaClient(t, url)
	if _, err := c.Connect(context.Background(), "prod"); !errors.Is(err, ErrNoLogin) {
		t.Fatalf("without a token: %v, want ErrNoLogin", err)
	}
	if err := c.SetToken("prod", "  tok-1\n"); err != nil {
		t.Fatal(err)
	}
	s, err := c.Connect(context.Background(), "prod")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, skipped := s.Tools()
	if len(got) != 1 || got[0].Name() != "prod__search_dashboards" || len(skipped) != 0 {
		t.Fatalf("tools = %v, skipped %v; want only the allowed read tool", got, skipped)
	}
	out, err := got[0].Run(context.Background(), []byte(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	// Flags, address and token reach the program; the rest of the
	// environment does not.
	if want := "-t stdio --disable-write|" + url + "|tok-1|"; out != want {
		t.Fatalf("program got %q, want %q", out, want)
	}
	if miss := s.Missing(); len(miss) != len(GrafanaReadTools)-1 || slices.Contains(miss, "search_dashboards") {
		t.Fatalf("missing = %v", miss)
	}
	if s.Total() != len(GrafanaReadTools) {
		t.Fatalf("total = %d", s.Total())
	}
}

func TestGrafana_RefusedTokenIsNoLoginAndNeverEchoed(t *testing.T) {
	c := grafanaClient(t, grafanaAPI(t, "certo"))
	if err := c.SetToken("prod", "errado-123"); err != nil {
		t.Fatal(err)
	}
	_, err := c.Connect(context.Background(), "prod")
	if !errors.Is(err, ErrNoLogin) || strings.Contains(err.Error(), "errado-123") {
		t.Fatalf("err = %v, want ErrNoLogin without the token", err)
	}
}

// The token is bound to the address it was given for: editing mcp.yaml must
// not send it elsewhere.
func TestGrafana_TokenIsNotSentToAnotherAddress(t *testing.T) {
	c := grafanaClient(t, grafanaAPI(t, "tok-1"))
	if err := c.SetToken("prod", "tok-1"); err != nil {
		t.Fatal(err)
	}
	hit := false
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hit = true }))
	defer other.Close()
	if err := c.Servers.Remove("prod"); err != nil {
		t.Fatal(err)
	}
	if err := c.Servers.Add(Server{Name: "prod", Kind: KindGrafana, URL: other.URL}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Connect(context.Background(), "prod"); !errors.Is(err, ErrNoLogin) || hit {
		t.Fatalf("err = %v, hit = %v", err, hit)
	}
}

func TestGrafana_AddressRules(t *testing.T) {
	for in, want := range map[string]string{
		" https://x.grafana.net/ ":       "https://x.grafana.net",
		"http://10.0.0.5:3000/grafana//": "http://10.0.0.5:3000/grafana",
	} {
		if got, err := GrafanaURL(in); err != nil || got != want {
			t.Errorf("GrafanaURL(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "x.grafana.net", "ftp://x", "https://", "https://u:p@x", "https://x?a=1", "https://x#a", "https://x/ y"} {
		if _, err := GrafanaURL(in); err == nil {
			t.Errorf("GrafanaURL(%q) accepted", in)
		}
	}
}

func TestGrafana_ServersFile(t *testing.T) {
	c := grafanaClient(t, "https://x.grafana.net")
	list, err := c.Servers.List()
	if err != nil || len(list) != 1 || list[0].Service() != "Grafana" {
		t.Fatalf("list = %+v, %v", list, err)
	}
	if c.Servers.Add(Server{Name: "b", URL: "https://x.grafana.net"}) == nil {
		t.Error("an Atlassian entry with another address must be refused")
	}
	if c.Servers.Add(Server{Name: "c", Kind: "outro", URL: "https://x.grafana.net"}) == nil {
		t.Error("unknown kind accepted")
	}
	if c.Login(context.Background(), "prod", func(string) {}) == nil {
		t.Error("the browser login is not for Grafana")
	}
	if err := c.SetToken("prod", " "); err == nil {
		t.Error("empty token accepted")
	}
}

func TestGrafana_ProgramLookup(t *testing.T) {
	look := func(have ...string) func(string) (string, error) {
		return func(p string) (string, error) {
			if slices.Contains(have, p) {
				return "/bin/" + p, nil
			}
			return "", errors.New("not found")
		}
	}
	if p, args, err := findGrafanaMCP(look("mcp-grafana", "uvx")); err != nil || p != "/bin/mcp-grafana" || len(args) != 0 {
		t.Errorf("installed: %q %v %v", p, args, err)
	}
	if p, args, err := findGrafanaMCP(look("uvx")); err != nil || p != "/bin/uvx" || !slices.Equal(args, []string{"mcp-grafana@" + grafanaMCPVersion}) {
		t.Errorf("uvx: %q %v %v", p, args, err)
	}
	if _, _, err := findGrafanaMCP(look()); err == nil || !strings.Contains(err.Error(), "mcp-grafana") {
		t.Errorf("none: %v", err)
	}
}
