package orchestrator

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"time"
)

// MailStore keeps the messages between agents across runs of veronica: what
// waits in an inbox, what a turn was working on and the answers held for a
// request sent to several agents. mailstore.Store satisfies it.
type MailStore interface {
	// Load returns what Save last wrote; nil when nothing was saved.
	Load() ([]byte, error)
	Save(data []byte) error
}

// mailFile is what the MailStore holds.
type mailFile struct {
	Version  int
	ChainSeq uint64 // the newest chain id given, so new chains never reuse one
	Agents   map[string]mailBox
	Groups   []mailGroup
}

// mailBox is the mail of one agent: Inbox waits to be read, Working was
// being read by the turn that ran when the file was written.
type mailBox struct {
	Inbox   []Message `json:",omitempty"`
	Working []Message `json:",omitempty"`
	// Held are the answers the agent owes and left for when what it waits
	// for arrives (held.go).
	Held []HeldDebt `json:",omitempty"`
	// Got are the requests the agent read, oldest first: it answers each
	// by id (replyTo), also after veronica closed and opened.
	Got []GotRequest `json:",omitempty"`
}

// GotRequest is a request an agent read, as saved: its id, who sent it and
// how it starts.
type GotRequest struct {
	ID, From string
	Excerpt  string `json:",omitempty"`
}

// mailGroup is a group (group.go) as saved.
type mailGroup struct {
	From    string
	Members []string
	Pending []string
	Held    []Message `json:",omitempty"`
	Chains  []uint64  `json:",omitempty"`
}

const mailVersion = 1

// mailWriteDelay is how long the writer waits after a change before it
// saves, so a burst of changes is one write. A crash loses at most this.
var mailWriteDelay = 150 * time.Millisecond

// mailSnapshotLocked is the mail of every agent, as the bytes to save.
func (m *Manager) mailSnapshotLocked() []byte {
	f := mailFile{Version: mailVersion, ChainSeq: m.chainSeq, Agents: map[string]mailBox{}}
	for path, a := range m.agents {
		var box mailBox
		// A steer the turn did not take yet is still to be read.
		box.Inbox = slices.Concat(slices.DeleteFunc(slices.Clone(a.steers), func(msg Message) bool { return msg.From == "" || msg.Notice }), a.inbox)
		if a.running {
			box.Working = slices.Clone(a.delivered)
		}
		box.Held = slices.Clone(a.held)
		for _, id := range a.gotOrder {
			box.Got = append(box.Got, GotRequest{ID: id, From: a.got[id].from, Excerpt: a.got[id].excerpt})
		}
		if len(box.Inbox)+len(box.Working)+len(box.Held)+len(box.Got) > 0 {
			f.Agents[path] = box
		}
	}
	ids := make([]uint64, 0, len(m.groups))
	for id := range m.groups {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		g := m.groups[id]
		pending := make([]string, 0, len(g.pending))
		for p := range g.pending {
			pending = append(pending, p)
		}
		sort.Strings(pending)
		f.Groups = append(f.Groups, mailGroup{From: g.from, Members: g.members, Pending: pending, Held: g.held, Chains: g.chains})
	}
	data, err := json.Marshal(f)
	if err != nil { // plain strings, numbers and booleans: cannot happen
		return nil
	}
	return data
}

// mailWriter saves the mail a little after each change, until the Manager
// closes; Close writes the last state itself.
func (m *Manager) mailWriter() {
	defer m.wg.Done()
	var last []byte
	for {
		select {
		case <-m.root.Done():
			return
		case <-m.mailKick:
		}
		select {
		case <-m.root.Done():
			return
		case <-time.After(mailWriteDelay):
		}
		m.mu.Lock()
		if m.closed || !m.mailRestored {
			// Closing: Close saves. Not restored yet: saving now would
			// erase what the last run left.
			m.mu.Unlock()
			continue
		}
		data := m.mailSnapshotLocked()
		m.mu.Unlock()
		if data == nil || bytes.Equal(data, last) {
			continue
		}
		if m.saveMail(data) {
			last = data
		}
	}
}

// saveMail writes data and keeps a failure for StoreErr.
func (m *Manager) saveMail(data []byte) bool {
	err := m.o.Mail.Save(data)
	m.mu.Lock()
	defer m.mu.Unlock()
	if err != nil {
		m.mailErr = storeErrText("caixa de entrada não gravada", err.Error())
		return false
	}
	m.mailErr = ""
	return true
}

// loadMail reads the saved mail, once: nil when there is no store, it was
// already restored or nothing usable was saved. Disk I/O: called without m.mu.
func (m *Manager) loadMail() *mailFile {
	if m.o.Mail == nil {
		return nil
	}
	m.mu.Lock()
	done := m.mailRestored
	m.mu.Unlock()
	if done {
		return nil
	}
	f := &mailFile{}
	data, err := m.o.Mail.Load()
	if err == nil && len(data) > 0 {
		err = json.Unmarshal(data, f)
	}
	if err == nil && f.Version > mailVersion {
		err = fmt.Errorf("versão %d, de uma Veronica mais nova", f.Version)
	}
	if err != nil {
		m.mu.Lock()
		m.mailErr = storeErrText("caixa de entrada não lida", err.Error())
		m.mu.Unlock()
		return &mailFile{}
	}
	return f
}

// restoreMailLocked puts the saved mail back, once, after the agents are
// known. A message that waited is read as if veronica had never closed. One
// that a turn was working on is given to the agent again, once, under a
// note; a second time it counts as lost. What cannot be given back (the
// agent is gone, or takes no messages) is lost too: whoever expected an
// answer to it is told.
func (m *Manager) restoreMailLocked(f *mailFile) {
	if f == nil || m.mailRestored {
		return
	}
	m.mailRestored = true
	seq := f.ChainSeq
	see := func(msgs []Message) {
		for _, msg := range msgs {
			for _, c := range msg.Chains {
				seq = max(seq, c)
			}
		}
	}
	for _, g := range f.Groups {
		see(g.Held)
		seq = max(seq, slices.Max(append([]uint64{0}, g.Chains...)))
		if _, ok := m.agents[g.From]; !ok || len(g.Members) < 2 {
			continue
		}
		pending := map[string]bool{}
		for _, p := range g.Pending {
			pending[p] = true
		}
		if m.groups == nil {
			m.groups = map[uint64]*group{}
		}
		m.groupSeq++
		m.groups[m.groupSeq] = &group{from: g.From, members: g.Members, pending: pending, held: g.Held, chains: g.Chains}
	}
	paths := make([]string, 0, len(f.Agents))
	for p, box := range f.Agents {
		paths = append(paths, p)
		see(box.Inbox)
		see(box.Working)
		for _, d := range box.Held {
			see(d.Requests)
			seq = max(seq, slices.Max(append([]uint64{0}, d.Chains...)))
		}
	}
	sort.Strings(paths)
	m.chainSeq = max(m.chainSeq, seq)
	type loss struct {
		msg Message
		why string
	}
	var lost []loss
	for _, path := range paths {
		box := f.Agents[path]
		var back []Message
		for _, msg := range box.Working {
			if msg.Requeued {
				lost = append(lost, loss{msg, "a Veronica foi fechada duas vezes enquanto eu trabalhava neste pedido"})
				continue
			}
			msg.Requeued = true
			back = append(back, msg)
		}
		back = append(back, box.Inbox...)
		a, ok := m.agents[path]
		if !ok || !a.def.EffectiveFala() {
			for _, msg := range back {
				lost = append(lost, loss{msg, "o agente não existe mais ou deixou de receber mensagens de agentes"})
			}
			for _, d := range box.Held {
				for _, msg := range d.Requests {
					msg.To = path
					lost = append(lost, loss{msg, "o agente não existe mais ou deixou de receber mensagens de agentes"})
				}
			}
			continue
		}
		a.held = append(a.held, box.Held...)
		a.restoreGotLocked(box.Got)
		if len(back) == 0 {
			continue
		}
		for i := range back {
			back[i].To = path
		}
		a.inbox = append(a.inbox, back...)
		a.addLine(Line{At: m.o.Now(), Kind: LineInfo,
			Text: fmt.Sprintf("%d mensagem(ns) de outros agentes voltaram da sessão anterior da Veronica", len(back))})
	}
	// Every inbox is back before anybody is told or started: a notice may
	// belong to a group, and a group counts who still owes an answer.
	for _, l := range lost {
		if !l.msg.ExpectsReply {
			continue
		}
		var about []Ref
		if l.msg.ID != "" {
			about = []Ref{{ID: l.msg.ID, Excerpt: excerpt(l.msg.Text)}}
		}
		_ = m.replyLocked(Message{From: l.msg.To, To: l.msg.From, Text: l.why, Chains: l.msg.Chains, Failed: true, ReplyTo: about})
	}
	for _, path := range paths {
		if a, ok := m.agents[path]; ok && !a.running && !a.hasPending && !a.inboxQueued && !a.holding() {
			m.scheduleInboxLocked(a)
		}
	}
	m.sweepGroupsLocked()
}

// requeueNote goes over the messages given again to an agent because
// veronica closed while it worked on them.
const requeueNote = noticeHeaderPrefix + " — não é o usuário]\n" +
	"A Veronica foi fechada enquanto você trabalhava nas mensagens abaixo, e elas estão sendo entregues de novo. " +
	"Parte do trabalho pode já estar feita e aparecer na conversa acima: confira antes de refazer, continue de onde parou e responda. " +
	"Não repita uma ação com efeito fora da conversa (enviar, publicar, pagar, apagar) sem confirmar que ela não foi feita; " +
	"se não der para confirmar, responda parcial a quem pediu, diga o que pode já ter sido feito e deixe a decisão com ele. " +
	"Elas não serão entregues outra vez."
