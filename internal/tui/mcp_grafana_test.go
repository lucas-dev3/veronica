package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestMCPPage_AddGrafana(t *testing.T) {
	f := newFakeMCP()
	m := openMCP(t, mcpModel(t, f, 120, 30))
	m, _ = press(m, "g")
	if mm(t, m).mode != modeForm || mm(t, m).formKind != formMCP {
		t.Fatalf("g did not open the form: mode %v", mm(t, m).mode)
	}
	m = save(t, m)
	for _, key := range []string{FieldMCPName, FieldMCPURL, FieldMCPToken} {
		if fieldErr(t, m, key) == "" {
			t.Errorf("empty %s accepted", key)
		}
	}
	m = setText(t, m, FieldMCPName, "prod")
	m = setText(t, m, FieldMCPURL, "empresa.grafana.net")
	m = setText(t, m, FieldMCPToken, "glsa_segredo123")
	if view := strings.Join(plainLines(m), "\n"); strings.Contains(view, "glsa_segredo123") {
		t.Fatalf("token on screen:\n%s", view)
	}
	m = save(t, m)
	if fieldErr(t, m, FieldMCPURL) == "" || len(f.grafanas) != 0 {
		t.Fatalf("address without scheme accepted: %v", f.grafanas)
	}
	m = setText(t, m, FieldMCPURL, "https://empresa.grafana.net/")
	m = save(t, m)
	if want := "prod|https://empresa.grafana.net/|glsa_segredo123"; len(f.grafanas) != 1 || f.grafanas[0] != want {
		t.Fatalf("added = %v, want %q", f.grafanas, want)
	}
	view := strings.Join(plainLines(m), "\n")
	if mm(t, m).pane != paneMCP || strings.Contains(view, "glsa_segredo123") {
		t.Fatalf("after save: pane %v\n%s", mm(t, m).pane, view)
	}
}

func TestMCPPage_GrafanaDetailsAndTokenChange(t *testing.T) {
	f := newFakeMCP("prod")
	f.urls = map[string]string{"prod": "http://10.0.0.5:3000"}
	m := openMCP(t, mcpModel(t, f, 120, 30))
	view := strings.Join(plainLines(m), "\n")
	for _, want := range []string{"http://10.0.0.5:3000", "somente leitura (Grafana)", "sem criptografia"} {
		if !strings.Contains(view, want) {
			t.Errorf("missing %q:\n%s", want, view)
		}
	}
	m, _ = press(m, "l")
	if mm(t, m).mode != modeForm || len(f.logins) != 0 {
		t.Fatalf("l on a Grafana account must ask the token, not open the browser: mode %v logins %v", mm(t, m).mode, f.logins)
	}
	m = setText(t, m, FieldMCPToken, "glsa_novo")
	m = save(t, m)
	if len(f.tokens) != 1 || f.tokens[0] != "prod|glsa_novo" || mm(t, m).pane != paneMCP {
		t.Fatalf("tokens = %v", f.tokens)
	}
}

// The a form after a Grafana one is the Atlassian one again.
func TestMCPPage_FormsDoNotMix(t *testing.T) {
	f := newFakeMCP()
	m := openMCP(t, mcpModel(t, f, 120, 30))
	m, _ = press(m, "g")
	m = press1(m, tea.KeyEsc)
	m, _ = press(m, "a")
	if n := len(mm(t, m).form.fields); n != 1 {
		t.Fatalf("a opened a form with %d fields", n)
	}
	m = setText(t, m, FieldMCPName, "Empresa")
	save(t, m)
	if len(f.added) != 1 || len(f.grafanas) != 0 {
		t.Fatalf("added %v grafanas %v", f.added, f.grafanas)
	}
}
