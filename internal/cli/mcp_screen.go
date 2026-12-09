package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/mcpclient"
	"github.com/lucas-dev3/veronica/internal/orchestrator"
	"github.com/lucas-dev3/veronica/internal/tui"
)

// browserTimeout bounds each attempt to open the browser.
const browserTimeout = 10 * time.Second

// screenMCP is the screen's tui.MCPManager over the MCP client. After a
// login, logout or removal reset makes the next turn of every open
// conversation use a new runner, with the tools as they are now. Logins
// end when life (the screen) ends.
type screenMCP struct {
	c     *mcpclient.Client
	reset func()
	life  context.Context
	// agents and alter serve Rename: alter holds an agent while fn runs
	// (orchestrator.Manager.Alter); nil runs fn directly.
	agents agentdef.Store
	alter  alterFunc
	wsl    bool
	look   func(string) (string, error)
	run    func(ctx context.Context, name string, args ...string) error
}

// alterFunc is orchestrator.Manager.Alter.
type alterFunc func(path string, fn func() (string, error)) (string, error)

// newScreenMCP is screenMCP over d's client; nil without one.
func newScreenMCP(d Deps, life context.Context, reset func(), alter alterFunc) tui.MCPManager {
	if d.MCP == nil {
		return nil
	}
	env := d.getenv()
	look := d.LookPath
	if look == nil {
		look = exec.LookPath
	}
	return &screenMCP{c: d.MCP, reset: reset, life: life, agents: d.Agents, alter: alter,
		wsl:  env("WSL_DISTRO_NAME") != "" || env("WSL_INTEROP") != "",
		look: look, run: runQuiet}
}

func (s *screenMCP) List() ([]tui.MCPServer, error) { return mcpAccounts(s.c.Servers) }

// mcpAccounts is the registered accounts ordered by service, keeping the
// order of mcp.yaml within each.
func mcpAccounts(servers mcpclient.Servers) ([]tui.MCPServer, error) {
	list, err := servers.List()
	var out []tui.MCPServer
	for _, srv := range list {
		a := tui.MCPServer{Name: srv.Name, Service: srv.Service()}
		if srv.Kind == mcpclient.KindGrafana {
			a.URL = srv.URL
		}
		out = append(out, a)
	}
	slices.SortStableFunc(out, func(a, b tui.MCPServer) int { return strings.Compare(a.Service, b.Service) })
	return out, err
}

// Add registers the Atlassian server as name. A name longer than
// mcpclient.MaxServerName would leave tools out: refused.
func (s *screenMCP) Add(name string) error {
	if n := mcpclient.MaxServerName(); len(name) > n {
		return tui.FieldError{Field: tui.FieldMCPName, Msg: fmt.Sprintf("nome longo demais: até %d caracteres", n)}
	}
	if err := s.c.Servers.Add(mcpclient.Server{Name: name, URL: mcpclient.AtlassianURL}); err != nil {
		return tui.FieldError{Field: tui.FieldMCPName, Msg: strings.TrimPrefix(err.Error(), "mcp: ")}
	}
	return nil
}

// AddGrafana registers a Grafana and stores its token; when the token
// cannot be stored nothing stays registered.
func (s *screenMCP) AddGrafana(name, address, token string) error {
	if n := mcpclient.MaxServerName(); len(name) > n {
		return tui.FieldError{Field: tui.FieldMCPName, Msg: fmt.Sprintf("nome longo demais: até %d caracteres", n)}
	}
	u, err := mcpclient.GrafanaURL(address)
	if err != nil {
		return tui.FieldError{Field: tui.FieldMCPURL, Msg: err.Error()}
	}
	if err := s.c.Servers.Add(mcpclient.Server{Name: name, Kind: mcpclient.KindGrafana, URL: u}); err != nil {
		return tui.FieldError{Field: tui.FieldMCPName, Msg: strings.TrimPrefix(err.Error(), "mcp: ")}
	}
	if err := s.SetToken(name, token); err != nil {
		return errors.Join(err, s.c.Servers.Remove(name))
	}
	return nil
}

// SetToken replaces the token of a Grafana account.
func (s *screenMCP) SetToken(name, token string) error {
	if err := s.c.SetToken(name, token); err != nil {
		return tui.FieldError{Field: tui.FieldMCPToken, Msg: strings.TrimPrefix(err.Error(), "mcp: ")}
	}
	s.reset()
	return nil
}

// Rename renames an account, keeping its login, and the mcp field of every
// agent using it. Those agents are held for the whole change, so one that is
// working refuses it before anything is written, and each reopens with the
// new name. What could not be updated is in note.
func (s *screenMCP) Rename(old, name string) (note string, err error) {
	if n := mcpclient.MaxServerName(); len(name) > n {
		return "", tui.FieldError{Field: tui.FieldMCPName, Msg: fmt.Sprintf("nome longo demais: até %d caracteres", n)}
	}
	defs, problems, err := s.agents.List()
	if err != nil {
		return "", err
	}
	var using []string
	for _, d := range defs {
		if slices.Contains(d.MCP, old) {
			using = append(using, d.Path)
		}
	}
	var notes []string
	// Named by agent, not by file path and parse error, to fit the screen.
	var broken []string
	for _, p := range problems {
		var le *agentdef.LoadError
		if errors.As(p, &le) && !le.Space {
			broken = append(broken, le.Name)
		}
	}
	if len(broken) > 0 {
		notes = append(notes, "confira o campo mcp dos agentes com arquivo inválido: "+strings.Join(broken, ", "))
	}
	renamed := false
	write := func() error {
		if err := s.c.Rename(old, name); err != nil {
			return tui.FieldError{Field: tui.FieldMCPName, Msg: strings.TrimPrefix(err.Error(), "mcp: ")}
		}
		renamed = true
		for _, p := range using {
			if err := s.renameInAgent(p, old, name); err != nil {
				notes = append(notes, fmt.Sprintf("o agente %s não foi atualizado: %v", p, err))
			}
		}
		return nil
	}
	var hold func(i int) error
	hold = func(i int) error {
		if i == len(using) {
			return write()
		}
		if s.alter == nil {
			return hold(i + 1)
		}
		called := false
		_, err := s.alter(using[i], func() (string, error) {
			called = true
			return using[i], hold(i + 1)
		})
		switch {
		case !called && errors.Is(err, orchestrator.ErrUnknownAgent):
			return hold(i + 1) // not listed yet, so nothing of it is open
		case !called && errors.Is(err, orchestrator.ErrBusy):
			return fmt.Errorf("o agente %s está ocupado; renomeie quando ele terminar", using[i])
		}
		return err
	}
	err = hold(0)
	if renamed {
		s.reset()
		if err != nil { // only the agent list failed to reload
			notes = append(notes, err.Error())
		}
		err = nil
	}
	return strings.Join(notes, "; "), err
}

func (s *screenMCP) renameInAgent(path, old, name string) error {
	d, err := s.agents.Load(path)
	if err != nil {
		return err
	}
	if i := slices.Index(d.MCP, old); i >= 0 {
		if slices.Contains(d.MCP, name) && old != name {
			d.MCP = slices.Delete(d.MCP, i, i+1) // a name listed twice is invalid
		} else {
			d.MCP[i] = name
		}
	}
	return s.agents.Save(d)
}

// Remove forgets the token first, so a failure never leaves a token of a
// server no longer listed; then unregisters it.
func (s *screenMCP) Remove(name string) error {
	if err := s.c.Logout(name); err != nil {
		return err
	}
	defer s.reset()
	return s.c.Servers.Remove(name)
}

func (s *screenMCP) Logout(name string) error {
	defer s.reset()
	return s.c.Logout(name)
}

// Check connects for real: a stored token the server refuses is "sem
// login", whatever the file says.
func (s *screenMCP) Check(ctx context.Context, name string) tui.MCPStatus {
	sess, err := s.c.Connect(ctx, name)
	switch {
	case errors.Is(err, mcpclient.ErrNoLogin):
		detail := "aperte l para fazer o login"
		if s.service(name) == "Grafana" {
			detail = "aperte l para informar o token"
		}
		return tui.MCPStatus{State: tui.MCPNoLogin, Detail: detail}
	case err != nil:
		return tui.MCPStatus{State: tui.MCPError, Detail: unavailableReason(err)}
	}
	defer sess.Close()
	got, _ := sess.Tools()
	if len(got) == 0 {
		// Connected, but an agent would get nothing: not "conectado".
		return tui.MCPStatus{State: tui.MCPError, Detail: "nenhuma ferramenta de leitura disponível"}
	}
	if miss := sess.Missing(); len(miss) > 0 {
		return tui.MCPStatus{State: tui.MCPConnected, Detail: fmt.Sprintf("%d de %d ferramentas de leitura; ausentes: %s",
			len(got), sess.Total(), strings.Join(miss, ", "))}
	}
	return tui.MCPStatus{State: tui.MCPConnected, Detail: fmt.Sprintf("%d ferramentas de leitura", len(got))}
}

// service is the service of the registered account name.
func (s *screenMCP) service(name string) string { return mcpService(s.c, name) }

func (s *screenMCP) Login(ctx context.Context, name string, showURL func(string)) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(s.life, cancel)
	defer stop()
	if err := s.c.Login(ctx, name, showURL); err != nil {
		return err
	}
	s.reset()
	return nil
}

func (s *screenMCP) OpenURL(u string) error {
	return openBrowser(u, runtime.GOOS, s.wsl, s.look, s.run)
}

// openBrowser tries to open u: on WSL with wslview, then with Windows'
// PowerShell; on macOS with open; elsewhere with xdg-open. u is always one argument of its own,
// never a shell line; for PowerShell, whose -Command is a line, it goes in
// single quotes and only URL characters without quotes are accepted.
func openBrowser(u, goos string, wsl bool, look func(string) (string, error), run func(context.Context, string, ...string) error) error {
	if !browserSafe(u) {
		return errors.New("URL com caracteres inesperados")
	}
	type try struct {
		prog string
		args []string
	}
	var tries []try
	if wsl {
		tries = []try{
			{"wslview", []string{u}},
			{"powershell.exe", []string{"-NoProfile", "-NonInteractive", "-Command", "Start-Process '" + u + "'"}},
		}
	} else if goos == "darwin" {
		tries = []try{{"open", []string{u}}}
	} else {
		tries = []try{{"xdg-open", []string{u}}}
	}
	err := errors.New("nenhum programa para abrir o navegador")
	for _, t := range tries {
		path, lerr := look(t.prog)
		if lerr != nil {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), browserTimeout)
		err = run(ctx, path, t.args...)
		cancel()
		if err == nil {
			return nil
		}
	}
	return err
}

// browserSafe accepts an https URL made only of letters, digits and
// -._~:/?#&=%+,@: no quote, $, parenthesis, ; or space, so it stays one
// literal even if a launcher (wslview, PowerShell) quotes it again.
func browserSafe(u string) bool {
	for _, r := range u {
		ok := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' ||
			strings.ContainsRune("-._~:/?#&=%+,@", r)
		if !ok {
			return false
		}
	}
	p, err := url.Parse(u)
	return err == nil && p.Scheme == "https" && p.Host != ""
}

// runQuiet runs a program with no input or output.
func runQuiet(ctx context.Context, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, io.Discard, io.Discard
	return cmd.Run()
}
