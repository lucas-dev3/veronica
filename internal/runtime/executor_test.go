package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/lucas-dev3/veronica/internal/policy"
	"github.com/lucas-dev3/veronica/internal/tools"
)

func newExec(ft *fakeTool, a *memAudit) *Executor {
	return &Executor{Registry: tools.NewRegistry(ft), Audit: a}
}

func TestExecutor_RunsListedToolThroughGateAndAudit(t *testing.T) {
	ft := &fakeTool{name: "echo"}
	a := &memAudit{}
	e := newExec(ft, a)
	content, isErr, err := e.Execute(context.Background(), def("echo"), Call{ID: "1", Name: "echo", Input: json.RawMessage(`{"a":1}`)}, Hooks{})
	if err != nil || isErr || content != "ok:echo" {
		t.Fatalf("got %q %v %v", content, isErr, err)
	}
	if ft.runs != 1 || len(a.entries) != 2 {
		t.Fatalf("runs=%d entries=%d", ft.runs, len(a.entries))
	}
	if a.entries[0].Reason != "started" || a.entries[1].Result != "ok:echo" {
		t.Fatalf("entries = %+v", a.entries)
	}
	for _, en := range a.entries {
		if !en.Allowed || en.Agent != "bot" || en.Tool != "echo" {
			t.Fatalf("entry = %+v", en)
		}
	}
}

func TestExecutor_UnlistedToolIsErrorResultNotExecuted(t *testing.T) {
	ft := &fakeTool{name: "echo"}
	a := &memAudit{}
	e := newExec(ft, a)
	content, isErr, err := e.Execute(context.Background(), def(), Call{ID: "1", Name: "echo", Input: json.RawMessage(`{}`)}, Hooks{})
	if err != nil || !isErr || !strings.Contains(content, "unknown tool") || ft.runs != 0 {
		t.Fatalf("got %q %v %v runs=%d", content, isErr, err, ft.runs)
	}
	if len(a.entries) != 1 || a.entries[0].Allowed {
		t.Fatalf("entries = %+v", a.entries)
	}
	// Empty ID is also unknown.
	_, isErr, _ = e.Execute(context.Background(), def("echo"), Call{Name: "echo", Input: json.RawMessage(`{}`)}, Hooks{})
	if !isErr || ft.runs != 0 {
		t.Fatalf("empty id ran the tool")
	}
}

func TestExecutor_GateDenyIsErrorResultNotExecuted(t *testing.T) {
	ft := &fakeTool{name: "echo"}
	a := &memAudit{}
	e := newExec(ft, a)
	e.Gate = denyGate{"echo": true}
	content, isErr, err := e.Execute(context.Background(), def("echo"), Call{ID: "1", Name: "echo", Input: json.RawMessage(`{}`)}, Hooks{})
	if err != nil || !isErr || content != "denied: nope" || ft.runs != 0 {
		t.Fatalf("got %q %v %v runs=%d", content, isErr, err, ft.runs)
	}
	if len(a.entries) != 1 || a.entries[0].Allowed || a.entries[0].Reason != "nope" {
		t.Fatalf("entries = %+v", a.entries)
	}
}

func TestExecutor_InvalidInputIsErrorResultNotExecuted(t *testing.T) {
	ft := &fakeTool{name: "echo"}
	a := &memAudit{}
	e := newExec(ft, a)
	plain, isErr, err := e.Execute(context.Background(), def("echo"), Call{ID: "1", Name: "echo", Input: json.RawMessage(`{bad`), InputInvalid: true}, Hooks{})
	if err != nil || !isErr || !strings.Contains(plain, "not valid JSON") {
		t.Fatalf("got %q %v %v", plain, isErr, err)
	}
	cut, isErr, err := e.Execute(context.Background(), def("echo"), Call{ID: "2", Name: "echo", Input: json.RawMessage(`{bad`), InputInvalid: true, Cut: true}, Hooks{})
	if err != nil || !isErr || !strings.Contains(cut, "max_tokens") || cut == plain {
		t.Fatalf("got %q %v %v", cut, isErr, err)
	}
	if ft.runs != 0 {
		t.Fatalf("tool ran")
	}
	if !json.Valid(a.entries[0].Input) {
		t.Fatalf("audit input not valid JSON: %s", a.entries[0].Input)
	}
}

func TestExecutor_AuditFailureReturnsErrorAndDoesNotRunTool(t *testing.T) {
	ft := &fakeTool{name: "echo"}
	a := &memAudit{err: errors.New("disk full"), failAt: 1}
	e := newExec(ft, a)
	var ended []string
	content, isErr, err := e.Execute(context.Background(), def("echo"), Call{ID: "1", Name: "echo", Input: json.RawMessage(`{}`)},
		Hooks{OnToolEnd: func(n, r string, ie bool) { ended = append(ended, r) }})
	if err == nil || !isErr || !strings.Contains(content, "not run: the audit log could not be written") || ft.runs != 0 {
		t.Fatalf("got %q %v %v runs=%d", content, isErr, err, ft.runs)
	}
	if len(ended) != 1 {
		t.Fatalf("OnToolEnd calls = %d", len(ended))
	}
}

func TestExecutor_NilGateAuditNowDefaults(t *testing.T) {
	ft := &fakeTool{name: "echo"}
	e := &Executor{Registry: tools.NewRegistry(ft)}
	content, isErr, err := e.Execute(context.Background(), def("echo"), Call{ID: "1", Name: "echo", Input: json.RawMessage(`{}`)}, Hooks{})
	if err != nil || isErr || content != "ok:echo" {
		t.Fatalf("got %q %v %v", content, isErr, err)
	}
	// A custom clock is used for entries.
	at := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	a := &memAudit{}
	e = &Executor{Registry: tools.NewRegistry(ft), Audit: a, Now: func() time.Time { return at }}
	if _, _, err := e.Execute(context.Background(), def("echo"), Call{ID: "1", Name: "echo", Input: json.RawMessage(`{}`)}, Hooks{}); err != nil {
		t.Fatal(err)
	}
	for _, en := range a.entries {
		if !en.Time.Equal(at) {
			t.Fatalf("time = %v", en.Time)
		}
	}
}

func TestExecutor_HooksCalledForRunAndForDenied(t *testing.T) {
	ft := &fakeTool{name: "echo"}
	e := newExec(ft, &memAudit{})
	e.Gate = denyGate{"echo": true}
	var starts, ends int
	h := Hooks{
		OnToolStart: func(string, json.RawMessage) { starts++ },
		OnToolEnd:   func(string, string, bool) { ends++ },
	}
	call := Call{ID: "1", Name: "echo", Input: json.RawMessage(`{}`)}
	e.Execute(context.Background(), def("echo"), call, h)
	if starts != 0 || ends != 1 {
		t.Fatalf("denied: starts=%d ends=%d", starts, ends)
	}
	e.Gate = nil
	e.Execute(context.Background(), def("echo"), call, h)
	if starts != 1 || ends != 2 {
		t.Fatalf("run: starts=%d ends=%d", starts, ends)
	}
}

// recGate records every action it authorizes.
type recGate struct{ actions []policy.Action }

func (g *recGate) Authorize(_ context.Context, a policy.Action) policy.Decision {
	g.actions = append(g.actions, a)
	return policy.Decision{Allow: true}
}

func TestExecutor_AuditAndGateCarryFullPath(t *testing.T) {
	ft := &fakeTool{name: "echo"}
	a := &memAudit{}
	e := newExec(ft, a)
	g := &recGate{}
	e.Gate = g
	d := def("echo")
	d.Path, d.Space = "metro/financeiro/bot", "metro/financeiro"
	if _, _, err := e.Execute(context.Background(), d, Call{ID: "1", Name: "echo", Input: json.RawMessage(`{}`)}, Hooks{}); err != nil {
		t.Fatal(err)
	}
	if len(g.actions) != 1 || g.actions[0].Agent != "metro/financeiro/bot" {
		t.Fatalf("gate actions = %+v", g.actions)
	}
	if len(a.entries) != 2 {
		t.Fatalf("entries = %+v", a.entries)
	}
	for _, en := range a.entries {
		if en.Agent != "metro/financeiro/bot" {
			t.Fatalf("entry agent = %q, want full path", en.Agent)
		}
	}
}
