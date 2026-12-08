package orchestrator

// Clear erases the conversation of the agent at path: it releases the agent
// as Alter does (with the same refusals), runs fn, which removes what is
// saved, and then forgets what is in memory. When fn fails nothing is
// forgotten. The task records of Runs are kept.
func (m *Manager) Clear(path string, fn func() error) error {
	a, err := m.beginRelease(path)
	if err != nil {
		return err
	}
	_, err = callAlter(func() (string, error) { return path, fn() })
	m.mu.Lock()
	defer m.mu.Unlock()
	a.releasing = false
	if err == nil {
		a.history, a.loaded, a.opened, a.usage = nil, 0, false, UsageTotals{}
		a.lines = NewRing(m.o.BufferLines)
		a.textOpen, a.textRunes = false, 0
		a.state, a.err, a.task, a.lastTool = StateIdle, "", "", ""
		a.question, a.inbox = nil, nil
	}
	m.notifyLocked()
	return err
}
