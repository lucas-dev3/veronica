package cli

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/mcpclient"
	"github.com/lucas-dev3/veronica/internal/tools"
	"github.com/lucas-dev3/veronica/internal/tui"
)

func TestScreenMCP_Grafana(t *testing.T) {
	grafana := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer grafana.Close()
	dir := t.TempDir()
	c := &mcpclient.Client{Servers: mcpclient.Servers{Path: filepath.Join(dir, "mcp.yaml")}, TokensPath: filepath.Join(dir, "mcp_tokens.yaml")}
	resets := 0
	s := &screenMCP{c: c, reset: func() { resets++ }, life: context.Background()}

	if err := s.AddGrafana("prod", grafana.URL, "com espaço"); err == nil {
		t.Fatal("invalid token accepted")
	}
	if list, _ := s.List(); len(list) != 0 {
		t.Fatalf("a refused token left %+v registered", list)
	}
	if err := s.AddGrafana("prod", grafana.URL+"/", "glsa_x"); err != nil {
		t.Fatal(err)
	}
	list, err := s.List()
	if err != nil || len(list) != 1 || list[0] != (tui.MCPServer{Name: "prod", Service: "Grafana", URL: grafana.URL}) || resets != 1 {
		t.Fatalf("list = %+v, %v, resets %d", list, err, resets)
	}
	if st := s.Check(context.Background(), "prod"); st.State != tui.MCPNoLogin || !strings.Contains(st.Detail, "token") {
		t.Fatalf("refused token: %+v", st)
	}

	// The agent is told what it could not consult.
	def, _, setup := connectMCP(context.Background(), c, agentdef.Definition{MCP: []string{"prod"}}, tools.NewRegistry())
	defer setup.close()
	if !strings.Contains(def.Instructions, "não afirme que consultou o Grafana.") || len(setup.down) != 1 {
		t.Fatalf("instructions %q, down %v", def.Instructions, setup.down)
	}
}
