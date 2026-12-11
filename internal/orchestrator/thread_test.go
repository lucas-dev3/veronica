package orchestrator

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/llm"
)

// threadBackend is a fakeBackend that also runs threads.
type threadBackend struct {
	*fakeBackend
	mu      sync.Mutex
	threads []Thread
	inputs  []string
	slots   []int
	m       *Manager
	err     error
}

func (b *threadBackend) RunThread(_ context.Context, def agentdef.Definition, th Thread, input string) ([]llm.Message, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.threads, b.inputs = append(b.threads, th), append(b.inputs, def.Name+": "+input)
	b.slots = append(b.slots, activeSlots(b.m))
	return []llm.Message{textMsg("assistant", "feito")}, b.err
}

// TH-M1: RunThread runs the turn on the backend with the thread given, in a
// slot of its own, without opening the agent: its direct chat stays free.
func TestRunThreadRunsBesideTheAgent(t *testing.T) {
	b := &threadBackend{fakeBackend: newFakeBackend()}
	m := New(Options{Backend: b, Agents: newFakeDefs("a"), MaxConcurrent: 2})
	b.m = m
	if err := m.Refresh(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = m.Close(context.Background()) }()

	msgs, err := m.RunThread(context.Background(), "a", Thread{Dir: "/salas/time", System: "sala"}, "pedido")
	if err != nil || llm.FinalText(msgs) != "feito" {
		t.Fatalf("msgs %+v, err %v", msgs, err)
	}
	if len(b.threads) != 1 || b.threads[0].Dir != "/salas/time" || b.inputs[0] != "a: pedido" || b.slots[0] != 1 {
		t.Fatalf("threads %+v, inputs %q, slots while running %v", b.threads, b.inputs, b.slots)
	}
	if n := b.opens("a"); n != 0 || activeSlots(m) != 0 {
		t.Fatalf("opened the agent %d times; active %d after the turn", n, activeSlots(m))
	}
	if def, ok := m.Describe("a"); !ok || def.Name != "a" {
		t.Fatalf("Describe = %+v, %v", def, ok)
	}
	if _, ok := m.Describe("fantasma"); ok {
		t.Fatal("Describe knows an agent that does not exist")
	}
}

// TH-M2: what RunThread refuses: an unknown agent, a backend that runs no
// threads, a closed Manager.
func TestRunThreadRefusals(t *testing.T) {
	b := &threadBackend{fakeBackend: newFakeBackend()}
	m := New(Options{Backend: b, Agents: newFakeDefs("a"), MaxConcurrent: 1})
	b.m = m
	if err := m.Refresh(); err != nil {
		t.Fatal(err)
	}
	if _, err := m.RunThread(context.Background(), "fantasma", Thread{}, "x"); !errors.Is(err, ErrUnknownAgent) {
		t.Fatalf("unknown agent: %v", err)
	}
	_ = m.Close(context.Background())
	if _, err := m.RunThread(context.Background(), "a", Thread{}, "x"); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed: %v", err)
	}

	plain, _, _ := newTestManager(t, 1, "a")
	if _, err := New(Options{Backend: struct{ Backend }{newFakeBackend()}, Agents: newFakeDefs("a")}).RunThread(context.Background(), "a", Thread{}, "x"); !errors.Is(err, ErrNoThreadBackend) {
		t.Fatalf("no thread backend: %v", err)
	}
	_ = plain
}
