package orchestrator

// Report puts in the inbox of the agent at path a report about work of its
// own that ran apart from its chat (a task it started): text, already
// written for the model, is read by the agent's next delivery turn as it
// is, and label names the work in the transcript. A report is owed no
// answer, never joins a running turn and is not counted against MaxInbox,
// so a result is not lost to a full inbox; reports that wait together are
// read in one turn. ErrUnknownAgent, ErrBusy (agent being released or
// moved) and ErrClosed refuse it.
//
// more says that other work of the agent still runs and will report too:
// an answer the agent holds for that work (held.go) waits for the last
// report.
func (m *Manager) Report(path, label, text string, more bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.agents[path]
	switch {
	case m.closed:
		return ErrClosed
	case !ok && m.broken[path]:
		return brokenAgentError(path)
	case !ok:
		return ErrUnknownAgent
	case a.releasing:
		return ErrBusy
	}
	// A chain of its own, as a turn of the user has: Stop cuts what the
	// turn that reads the report sends.
	m.chainSeq++
	a.inbox = append(a.inbox, Message{ID: m.newIDLocked(), From: path, To: path, Text: text, Report: label, More: more, Chains: []uint64{m.chainSeq}})
	if !a.running && !a.hasPending && !a.inboxQueued && !a.holding() {
		m.scheduleInboxLocked(a)
	}
	m.notifyLocked()
	return nil
}

// reportsOnly reports whether every message of msgs is a report.
func reportsOnly(msgs []Message) bool {
	for _, msg := range msgs {
		if msg.Report == "" {
			return false
		}
	}
	return len(msgs) > 0
}
