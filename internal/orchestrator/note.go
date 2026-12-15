package orchestrator

import "strings"

// Note adds an informative line to the transcript of the agent at path, so
// its conversation and the central list of recent lines show it. The text is
// cut at maxToolLineRunes. ErrUnknownAgent when there is no such agent.
func (m *Manager) Note(path, text string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.agents[path]
	if !ok {
		return ErrUnknownAgent
	}
	a.addLine(Line{At: m.o.Now(), Kind: LineInfo, Text: capRunes(text, maxToolLineRunes)})
	m.notifyLocked()
	return nil
}

// Aside leaves text for the agent at path to read at the start of its next
// turn, whatever starts it, as a notice of veronica. It starts no turn, and
// is not kept when veronica closes.
func (m *Manager) Aside(path, text string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.agents[path]
	if !ok {
		return ErrUnknownAgent
	}
	a.aside = append(a.aside, text)
	return nil
}

// asideNote is what the turn reads of the notices left with Aside.
func asideNote(texts []string) string {
	return noticeHeaderPrefix + " — não é o usuário]\n" + strings.Join(texts, "\n")
}
