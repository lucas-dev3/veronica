package agenttools

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/lucas-dev3/veronica/internal/agentdef"
)

func askTool(t *testing.T, fb *fakeBus, self agentdef.Definition) interface {
	Name() string
} {
	t.Helper()
	for _, tl := range Tools(self, fb) {
		if tl.Name() == "ask_user" {
			return tl
		}
	}
	t.Fatal("sem ask_user")
	return nil
}

const oneQuestion = `{"questions":[{"question":"Onde?","options":[{"label":"a"},{"label":"b"}]}]}`

func TestAskUserCallsBus(t *testing.T) {
	fb := &fakeBus{}
	self := agentdef.Definition{Name: "dev", Path: "time/dev", Space: "time"}
	tool := newAskUser(self, fb)
	out, err := tool.Run(userCtx(7), []byte(oneQuestion))
	if err != nil || !strings.Contains(out, "Encerre sua vez") {
		t.Fatalf("%q %v", out, err)
	}
	if len(fb.askCalls) != 1 || fb.askCalls[0].From != "time/dev" || fb.askCalls[0].Questions[0].Question != "Onde?" || !fb.askCalls[0].Turn.FromUser {
		t.Fatalf("%+v", fb.askCalls)
	}
	fb.askErr = errors.New("já há uma pergunta")
	if _, err := tool.Run(userCtx(7), []byte(oneQuestion)); err == nil || !strings.Contains(err.Error(), "já há uma pergunta") {
		t.Fatal(err)
	}
}

func TestAskUserInvalid(t *testing.T) {
	fb := &fakeBus{}
	if _, err := newAskUser(agentdef.Definition{Name: "a"}, fb).Run(userCtx(1), []byte(`{"questions":[]}`)); err == nil || !strings.HasPrefix(err.Error(), "ask_user: ") {
		t.Fatal(err)
	}
	if len(fb.askCalls) != 0 {
		t.Fatal("bus chamado")
	}
}

func TestToolsAlwaysAskUser(t *testing.T) {
	off := false
	def := agentdef.Definition{Name: "a", FalaComAgentes: &off}
	askTool(t, &fakeBus{}, def)
	if got := ExtraNames(def); !slices.Equal(got, []string{"start_task", "message_task", "close_task", "remember", "forget_memory", "search_memories", "history_search", "history_read", "start_new_chat", "ask_user"}) {
		t.Fatalf("ExtraNames = %v", got)
	}
}
