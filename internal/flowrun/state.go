package flowrun

import (
	"slices"
	"strconv"
	"time"
)

// Step states.
const (
	StepQueued  = "na fila"
	StepRunning = "rodando"
	StepDone    = "concluído"
	StepFailed  = "com falha"
	StepStopped = "parado"
)

// Run states. RunRunning and RunWaiting are open; the others are final.
const (
	RunRunning = "rodando"
	RunWaiting = "aguardando aprovação"
	RunDone    = "concluída"
	RunFailed  = "com falha"
	RunStopped = "parada"
)

// Short pt-BR texts for the errors the engine knows.
const (
	msgTimeout     = "o passo passou do tempo limite"
	msgStopped     = "execução parada"
	msgEmptyResult = "o agente não devolveu nenhum texto"
	msgRejected    = "aprovação rejeitada"
	msgApproved    = "aprovado" // an approved aprovacao step's result
	msgInternal    = "erro interno: a execução foi interrompida"
	maxErrRunes    = 300
)

// RunID identifies a run inside one Engine; ids grow with each Start.
type RunID uint64

// RunSnapshot is a copy of a run's state; changing it never affects the engine.
type RunSnapshot struct {
	ID             RunID
	Flow           string
	State          string
	Started, Ended time.Time
	Steps          []StepSnapshot
	Pending        *Approval
	Err            string
}

// StepSnapshot is the state of one step occurrence. Path is the step id at
// the top level and "block[item]"-style inside para_cada (e.g. avaliar[2]),
// with Item the item index there. Result is the raw (capped) step text:
// callers sanitize it before showing it. Err is already cleaned.
type StepSnapshot struct {
	Path, ID, Tipo, State, Result, Err string
	Item                               int
}

// Approval is the question a run waiting on an aprovacao step shows. Path is
// the step occurrence waiting (e.g. aprovar[3] inside a para_cada).
type Approval struct {
	StepID, Path, Question string
}

// run is the engine's mutable state for one execution; guarded by Engine.mu.
type run struct {
	snap      RunSnapshot
	index     map[string]int // step Path -> position in snap.Steps
	cancel    func()         // cancels the run's context (Stop/Close)
	stoppedAt string         // path where the run failed or was stopped
	// answer receives the Approve decision while snap.Pending is set; Approve
	// clears it so a decision is delivered once.
	answer chan bool
}

func (r *run) open() bool {
	return r.snap.State == RunRunning || r.snap.State == RunWaiting
}

func (r *run) step(path string) *StepSnapshot {
	if i, ok := r.index[path]; ok {
		return &r.snap.Steps[i]
	}
	return nil
}

// addStep appends a queued step occurrence and indexes it by path.
func (r *run) addStep(s StepSnapshot) {
	s.State = StepQueued
	r.index[s.Path] = len(r.snap.Steps)
	r.snap.Steps = append(r.snap.Steps, s)
}

// insertAfter puts queued step occurrences right after path and reindexes.
func (r *run) insertAfter(path string, steps []StepSnapshot) {
	at := r.index[path] + 1
	for i := range steps {
		steps[i].State = StepQueued
	}
	r.snap.Steps = slices.Insert(r.snap.Steps, at, steps...)
	for i := at; i < len(r.snap.Steps); i++ {
		r.index[r.snap.Steps[i].Path] = i
	}
}

// current returns the path of the step the run is on: the last running step
// (a para_cada stays running while its block step runs, and the block step
// comes after it), else the first queued one, else "".
func (r *run) current() string {
	for i := len(r.snap.Steps) - 1; i >= 0; i-- {
		if st := r.snap.Steps[i]; st.State == StepRunning {
			return st.Path
		}
	}
	for _, st := range r.snap.Steps {
		if st.State == StepQueued {
			return st.Path
		}
	}
	return ""
}

// finish ends an open run in state with errText, marking every step still
// queued or running as stopped. at is the path of the step where the run
// failed or was stopped ("" for a run that finished); a stopped step there
// gets the stop notice as its error. It returns false if the run had already
// ended.
func (r *run) finish(state, at, errText string, now time.Time) bool {
	if !r.open() {
		return false
	}
	for i := range r.snap.Steps {
		st := &r.snap.Steps[i]
		if st.State == StepRunning || st.State == StepQueued {
			st.State = StepStopped
			if st.Path == at {
				st.Err = msgStopped
			}
		}
	}
	r.snap.State = state
	r.snap.Err = errText
	r.snap.Pending = nil
	r.answer = nil
	r.snap.Ended = now
	r.stoppedAt = at
	return true
}

func (r *run) copySnap() RunSnapshot {
	s := r.snap
	s.Steps = append([]StepSnapshot(nil), r.snap.Steps...)
	if r.snap.Pending != nil {
		p := *r.snap.Pending
		s.Pending = &p
	}
	return s
}

// cleanErr turns arbitrary error text into one safe line: control characters
// (tab, newline, ESC, ...) are escaped and the result is cut to 300 runes.
func cleanErr(text string) string {
	q := strconv.Quote(text)
	q = q[1 : len(q)-1]
	if r := []rune(q); len(r) > maxErrRunes {
		q = string(r[:maxErrRunes])
	}
	return q
}

// capResult cuts text to limit runes and appends a notice with how many were
// removed.
func capResult(text string, limit int) string {
	r := []rune(text)
	if len(r) <= limit {
		return text
	}
	return string(r[:limit]) + "\n[cortado: " + strconv.Itoa(len(r)-limit) + " caracteres]"
}
