package mcpclient

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestServers_OnlyAtlassian(t *testing.T) {
	s := Servers{Path: filepath.Join(t.TempDir(), "mcp.yaml")}
	if s.Add(Server{Name: "x", URL: "https://example.com/mcp"}) == nil {
		t.Fatal("outra URL aceita")
	}
	if err := s.Add(Server{Name: "atlassian", URL: AtlassianURL}); err != nil {
		t.Fatal(err)
	}
	if s.Add(Server{Name: "atlassian", URL: AtlassianURL}) == nil {
		t.Fatal("nome repetido aceito")
	}
}

func TestServers_ListAddRemove(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "mcp.yaml")
	s := Servers{Path: path}
	if l, err := s.List(); err != nil || len(l) != 0 {
		t.Fatalf("arquivo ausente: %v %v", l, err)
	}
	for _, n := range []string{"atlassian", "outro-site"} {
		if err := s.Add(Server{Name: n, URL: AtlassianURL}); err != nil {
			t.Fatal(err)
		}
	}
	fi, err := os.Stat(path)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("modo: %v %v", fi, err)
	}
	if data, _ := os.ReadFile(path); !strings.Contains(string(data), "nome: atlassian") {
		t.Fatalf("formato: %s", data)
	}
	if err := s.Remove("atlassian"); err != nil {
		t.Fatal(err)
	}
	l, err := s.List()
	if err != nil || len(l) != 1 || l[0] != (Server{Name: "outro-site", URL: AtlassianURL}) {
		t.Fatalf("lista: %v %v", l, err)
	}
	if s.Remove("atlassian") == nil {
		t.Fatal("apagar nome inexistente aceito")
	}
}

func TestServers_InvalidName(t *testing.T) {
	s := Servers{Path: filepath.Join(t.TempDir(), "mcp.yaml")}
	for _, n := range []string{"", "../x", "Com Espaço"} {
		if s.Add(Server{Name: n, URL: AtlassianURL}) == nil {
			t.Errorf("nome %q aceito", n)
		}
	}
}

func TestServers_InvalidFile(t *testing.T) {
	ok := "- nome: a\n  url: " + AtlassianURL + "\n"
	for name, data := range map[string]string{
		"outra URL":      "- nome: a\n  url: https://example.com/mcp\n",
		"nome inválido":  "- nome: ../a\n  url: " + AtlassianURL + "\n",
		"nome repetido":  ok + ok,
		"campo estranho": ok + "  token: x\n",
		"yaml quebrado":  "- nome: [\n",
		"dois docs":      ok + "---\n" + ok,
	} {
		path := filepath.Join(t.TempDir(), "mcp.yaml")
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		s := Servers{Path: path}
		if _, err := s.List(); err == nil {
			t.Errorf("%s: List aceitou", name)
		}
		if s.Add(Server{Name: "b", URL: AtlassianURL}) == nil {
			t.Errorf("%s: Add sobrescreveu", name)
		}
		if got, _ := os.ReadFile(path); string(got) != data {
			t.Errorf("%s: arquivo alterado", name)
		}
	}
}

func TestServers_UppercaseName(t *testing.T) {
	s := Servers{Path: filepath.Join(t.TempDir(), "mcp.yaml")}
	if err := s.Add(Server{Name: "Metro", URL: AtlassianURL}); err != nil {
		t.Fatal(err)
	}
	if err := s.Add(Server{Name: "metro", URL: AtlassianURL}); err == nil || !strings.Contains(err.Error(), "já existe") {
		t.Fatalf("mesmo nome em outra caixa: %v", err)
	}
	if ServiceName(AtlassianURL) != "Atlassian" || ServiceName("https://example.com") != "" {
		t.Fatal("ServiceName")
	}
}

func TestServers_Rename(t *testing.T) {
	s := Servers{Path: filepath.Join(t.TempDir(), "mcp.yaml")}
	for _, n := range []string{"metro", "pontoverde"} {
		if err := s.Add(Server{Name: n, URL: AtlassianURL}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Rename("metro", "Metro"); err != nil {
		t.Fatal(err)
	}
	l, err := s.List()
	if err != nil || len(l) != 2 || l[0] != (Server{Name: "Metro", URL: AtlassianURL}) {
		t.Fatalf("lista: %v %v", l, err)
	}
	if err := s.Rename("Metro", "PontoVerde"); err == nil || !strings.Contains(err.Error(), "já existe") {
		t.Fatalf("nome de outra conta: %v", err)
	}
	if err := s.Rename("nada", "x"); err == nil || !strings.Contains(err.Error(), "não existe") {
		t.Fatalf("origem ausente: %v", err)
	}
}

func TestClient_RenameKeepsToken(t *testing.T) {
	f := newFake(t)
	c := newTestClient(t, f, t.TempDir())
	login(t, f, c)
	if err := c.Rename("atlassian", "Metro"); err != nil {
		t.Fatal(err)
	}
	if !c.LoggedIn("Metro") || c.LoggedIn("atlassian") {
		t.Fatal("token não acompanhou o nome")
	}
	if fi, err := os.Stat(c.TokensPath); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("modo: %v %v", fi, err)
	}
}

func TestClient_RenameRefusedLeavesBoth(t *testing.T) {
	f := newFake(t)
	c := newTestClient(t, f, t.TempDir())
	login(t, f, c)
	if err := c.Servers.Add(Server{Name: "outra", URL: AtlassianURL}); err != nil {
		t.Fatal(err)
	}
	servers, _ := os.ReadFile(c.Servers.Path)
	tokens, _ := os.ReadFile(c.TokensPath)
	if c.Rename("atlassian", "Outra") == nil {
		t.Fatal("nome repetido aceito")
	}
	s2, _ := os.ReadFile(c.Servers.Path)
	t2, _ := os.ReadFile(c.TokensPath)
	if string(s2) != string(servers) || string(t2) != string(tokens) {
		t.Fatal("arquivos alterados")
	}
}
