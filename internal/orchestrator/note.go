package orchestrator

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
