package cli

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/mcpclient"
	"github.com/lucas-dev3/veronica/internal/tools"
	"github.com/lucas-dev3/veronica/internal/ui"
)

// downNote is the line an agent's instructions get for each server listed
// in its mcp that is unavailable for the turn.
const downNote = "\n\nO servidor %s está indisponível neste turno; não afirme que consultou %s."

// noToolsReason is why a server that connected but offered no usable read
// tool is unavailable.
const noToolsReason = "o servidor não ofereceu nenhuma ferramenta de leitura permitida"

// maxReasonRunes caps the reason of an unavailability notice.
const maxReasonRunes = 120

// mcpSetup is what connectMCP set up for one runner or step.
type mcpSetup struct {
	notices []string // for the user, in order: unavailable servers, tools left out
	down    []string // the notices of the unavailable servers only
	close   func()   // closes the sessions; never nil
}

// withMCP connects to every server def.MCP lists and adds their read-only
// tools to copies of def (def.Tools, so the executor and claude's startup
// check accept them) and reg. A server that cannot be used (no login,
// not registered, down, or no usable read tool) is left out: the turn runs
// without its tools, the instructions say so (downNote) and a notice is
// returned. Tools the server offered but that were left out, and read tools
// it did not offer, are noticed too. close ends the sessions; call it when
// the runner closes. The agent file never gets the tool names. An agent
// without mcp connects to nothing.
func withMCP(ctx context.Context, c *mcpclient.Client, def agentdef.Definition, reg *tools.Registry) (agentdef.Definition, *tools.Registry, mcpSetup) {
	return connectMCP(ctx, c, def, reg)
}

func connectMCP(ctx context.Context, c *mcpclient.Client, def agentdef.Definition, reg *tools.Registry) (agentdef.Definition, *tools.Registry, mcpSetup) {
	s := mcpSetup{close: func() {}}
	if len(def.MCP) == 0 {
		return def, reg, s
	}
	names := reg.Names()
	taken := map[string]bool{}
	for _, n := range names {
		taken[n] = true
	}
	var sessions []*mcpclient.Session
	closeAll := func() {
		for _, sess := range sessions {
			sess.Close()
		}
	}
	// A panic midway must not leave the sessions opened so far open.
	done := false
	defer func() {
		if !done {
			closeAll()
		}
	}()
	var extra []tools.Tool
	markDown := func(server, reason string) {
		n := fmt.Sprintf("MCP %s indisponível: %s", server, reason)
		s.notices = append(s.notices, n)
		s.down = append(s.down, n)
		what := "Jira ou Confluence"
		if mcpService(c, server) == "Grafana" {
			what = "o Grafana"
		}
		def.Instructions += fmt.Sprintf(downNote, server, what)
	}
	for _, server := range def.MCP {
		sess, err := connectServer(ctx, c, server)
		if err != nil {
			markDown(server, unavailableReason(err))
			continue
		}
		got, skipped := sess.Tools()
		var notes []string
		for _, n := range skipped {
			notes = append(notes, fmt.Sprintf("MCP %s: ferramenta %s ignorada (nome longo demais ou repetido, ou esquema inválido)", server, n))
		}
		var usable []tools.Tool
		for _, t := range got {
			if taken[t.Name()] {
				notes = append(notes, fmt.Sprintf("MCP %s: ferramenta %s ignorada (nome já usado)", server, t.Name()))
				continue
			}
			usable = append(usable, t)
		}
		if len(usable) == 0 {
			// Connected but useless: the same as down, never a silent turn
			// whose instructions suggest Jira or Confluence can be read.
			sess.Close()
			markDown(server, noToolsReason)
			continue
		}
		sessions = append(sessions, sess)
		s.notices = append(s.notices, notes...)
		if miss := sess.Missing(); len(miss) > 0 {
			s.notices = append(s.notices, fmt.Sprintf("MCP %s: ferramentas de leitura ausentes no servidor: %s", server, strings.Join(miss, ", ")))
		}
		for _, t := range usable {
			taken[t.Name()] = true
			extra = append(extra, t)
		}
	}
	s.close = closeAll
	done = true
	if len(extra) == 0 {
		return def, reg, s
	}
	all := make([]tools.Tool, 0, len(names)+len(extra))
	for _, n := range names {
		t, _ := reg.Get(n)
		all = append(all, t)
	}
	def.Tools = slices.Clone(def.Tools)
	for _, t := range extra {
		all = append(all, t)
		def.Tools = append(def.Tools, t.Name())
	}
	return def, tools.NewRegistry(all...), s
}

// mcpService is the service of the registered server, "" when unknown.
func mcpService(c *mcpclient.Client, server string) string {
	if c == nil {
		return ""
	}
	list, _ := c.Servers.List()
	for _, s := range list {
		if s.Name == server {
			return s.Service()
		}
	}
	return ""
}

func connectServer(ctx context.Context, c *mcpclient.Client, server string) (*mcpclient.Session, error) {
	if c == nil {
		return nil, errors.New("MCP não configurado")
	}
	return c.Connect(ctx, server)
}

// unavailableReason is a short, one-line reason for a failed connection.
// The errors of mcpclient carry no token nor server response.
func unavailableReason(err error) string {
	if errors.Is(err, mcpclient.ErrNoLogin) {
		return "faça login em /mcp"
	}
	r := strings.TrimPrefix(err.Error(), "mcp: ")
	r = strings.Join(strings.Fields(ui.SafeText(r)), " ")
	if utf8.RuneCountInString(r) > maxReasonRunes {
		r = string([]rune(r)[:maxReasonRunes]) + "…"
	}
	return r
}
