package tui

import (
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"

	"github.com/lucas-dev3/veronica/internal/blocks"
	"github.com/lucas-dev3/veronica/internal/orchestrator"
)

// The requests the agent of the chat made to other agents, as a tree in the
// run they were made in: who was asked what and how it ended. It comes from
// the messages delivered and the state of the agents, never from what an
// agent says. While one is still owed it shows with the run closed too.

const teamMaxRows = 10

// team is the requests of one run.
type team struct {
	asker string // who the agent works for; "" when not known
	reqs  []teamReq
	live  bool // an answer is still expected
}

// teamReq is one request: to whom, what, and how it stands.
type teamReq struct {
	to, text string
	at       time.Time
	state    blocks.State
	note     string
	done     bool
}

// excerptRe finds the start of each request a message answers, quoted after
// its id: m1 ("como está").
var excerptRe = regexp.MustCompile(`\(("(?:[^"\\]|\\.)*")\)`)

// sameAgent reports whether name, as a model wrote it, is the agent path.
func sameAgent(path, name string) bool {
	return path == name || !strings.Contains(name, "/") && shortName(path) == name
}

// answers reports whether ref, the requests a message names, has r. Without
// quotes to tell, any request may be the one.
func (r teamReq) answers(ref string) bool {
	quotes := excerptRe.FindAllStringSubmatch(ref, -1)
	for _, q := range quotes {
		s, err := strconv.Unquote(q[1])
		if s = oneLine(strings.TrimSuffix(s, "…")); err == nil && strings.HasPrefix(oneLine(strings.Join(strings.Fields(r.text), " ")), s) {
			return true
		}
	}
	return len(quotes) == 0
}

// markTeams fills the requests of every run of the conversation.
func (m *model) markTeams() {
	type place struct{ block, req int }
	asker := ""
	var open []place
	at := func(p place) *teamReq { return &m.blockPtr(p.block).team.reqs[p.req] }
	for i := range m.blockCount() {
		b := m.blockPtr(i)
		if b.user {
			asker = "você"
			continue
		}
		if !b.fold {
			continue
		}
		b.team = team{}
		lastCall := 0 // requests of the newest send_message
		for _, p := range b.parts {
			switch {
			case p.kind == partTool:
				lastCall = 0
				if p.name != "send_message" {
					continue
				}
				var in struct {
					Text         string `json:"text"`
					ExpectsReply *bool  `json:"expectsReply"`
					ReplyTo      string `json:"replyTo"`
				}
				if json.Unmarshal([]byte(p.text), &in) != nil || in.ReplyTo != "" || in.ExpectsReply != nil && !*in.ExpectsReply {
					continue
				}
				if len(b.team.reqs) == 0 {
					b.team.asker = asker
				}
				for _, to := range messageTo(p.text) {
					b.team.reqs = append(b.team.reqs, teamReq{to: to, text: in.Text, at: p.when})
					open = append(open, place{i, len(b.team.reqs) - 1})
					lastCall++
				}
			case p.kind == partToolErr && strings.HasPrefix(p.text, "send_message") && lastCall > 0:
				// Not sent.
				b.team.reqs = b.team.reqs[:len(b.team.reqs)-lastCall]
				open = open[:len(open)-lastCall]
				lastCall = 0
			case p.kind == partMsgTag && p.from != "":
				if strings.HasPrefix(p.text, "pedido") && !p.sys {
					asker = p.from
					continue
				}
				if !p.sys && !strings.HasPrefix(p.text, "resposta") {
					continue
				}
				open = slices.DeleteFunc(open, func(o place) bool {
					r := at(o)
					if r.done || !sameAgent(p.from, r.to) || !r.answers(p.text) {
						return false
					}
					r.done, r.state, r.note = true, blocks.OK, "respondeu"
					if p.sys {
						r.state, r.note = blocks.Fail, "parou sem entregar"
					} else if !p.when.IsZero() && !r.at.IsZero() && !p.when.Before(r.at) {
						r.note += " em " + fmtDur(p.when.Sub(r.at))
					}
					return true
				})
			}
		}
	}
	for _, o := range open {
		r := at(o)
		r.state, r.note = blocks.None, "sem resposta nesta conversa"
		for _, path := range m.snap.WaitsFor {
			if sameAgent(path, r.to) {
				r.state, r.note = m.owedBy(path)
				m.blockPtr(o.block).team.live = true
			}
		}
	}
}

// blockPtr is block i of the conversation, to change it.
func (m *model) blockPtr(i int) *chatBlock {
	if i < len(m.histBlocks) {
		return &m.histBlocks[i]
	}
	return &m.liveBlocks[i-len(m.histBlocks)]
}

// owedBy says what the agent path, which owes an answer, is doing.
func (m *model) owedBy(path string) (blocks.State, string) {
	for _, s := range m.list {
		if s.Path != path {
			continue
		}
		switch s.Shown() {
		case orchestrator.StateWorking:
			if s.Started.IsZero() {
				return blocks.Doing, "trabalhando"
			}
			return blocks.Doing, "trabalhando há " + fmtDur(m.now().Sub(s.Started))
		case orchestrator.StateWaiting:
			return blocks.Pending, "na fila"
		case orchestrator.StateAsking:
			return blocks.Warn, "espera a sua resposta a uma pergunta"
		case orchestrator.StateAwaiting:
			return blocks.Doing, "espera " + oneLine(s.Waiting())
		}
	}
	return blocks.Pending, "ainda não respondeu"
}

// teamLines draws t in rows of up to w cells:
//
//	você ─▶ ana ─┬─▶ bia    ✓ respondeu em 2m00s
//	             └─▶ caio   ◉ trabalhando há 40s
func (m *model) teamLines(t team, w int) []styledLine {
	var root styledLine
	if t.asker != "" {
		who := seg{oneLine(t.asker), m.th.AgentColor(t.asker)}
		if t.asker == "você" {
			who.st = m.th.Bold
		}
		root = styledLine{who, {" ─▶ ", m.th.Muted}}
	}
	root = append(root, seg{oneLine(m.chatName()), m.th.AgentColor(m.chat).Bold(true)}, gap(1))
	var out []styledLine
	if segsWidth(root) > w/2 { // the branches go under it
		out, root = append(out, mdClamp(root, w)), nil
	}
	reqs := t.reqs[:min(len(t.reqs), teamMaxRows)]
	more := len(t.reqs) - len(reqs)
	nameW := 0
	for _, r := range reqs {
		nameW = max(nameW, lipgloss.Width(oneLine(r.to)))
	}
	nameW = min(nameW, max(4, w/4))
	ind := segsWidth(root)
	for i, r := range reqs {
		last := i == len(reqs)-1 && more == 0
		branch := "├"
		switch {
		case i == 0 && last && len(root) > 0:
			branch = "─"
		case i == 0 && len(root) > 0:
			branch = "┬"
		case last:
			branch = "└"
		}
		l := append(styledLine{}, root...)
		if i > 0 {
			l = styledLine{gap(ind)}
		}
		if len(root) > 0 {
			lead := "─"
			if i > 0 {
				lead = " "
			}
			branch = lead + branch
		}
		st := m.th.stateStyle(r.state)
		mark := blockMarks[r.state]
		switch r.state {
		case blocks.OK:
			mark = "✓"
		case blocks.None:
			mark, st = "·", m.th.Muted
		}
		l = append(l, seg{branch + "─▶ ", m.th.Muted}, seg{fit(clip(r.to, nameW), nameW), m.th.AgentColor(r.to)},
			seg{"  " + mark + " " + clip(r.note, w), st})
		if room := w - segsWidth(l) - 3; room >= 12 {
			l = append(l, seg{" · ", m.th.Muted}, seg{strings.TrimRight(fit(clip(strings.Join(strings.Fields(r.text), " "), room), room), " "), m.th.Muted})
		}
		out = append(out, mdClamp(l, w))
	}
	if more > 0 {
		lead := ""
		if len(root) > 0 {
			lead = " "
		}
		out = append(out, mdClamp(styledLine{gap(ind), {lead + "└─ +" + count(more, "pedido", "pedidos"), m.th.Muted}}, w))
	}
	return out
}
