package cli

import (
	"errors"
	"strings"
	"testing"

	"github.com/lucas-dev3/veronica/internal/tui"
)

// The /edit form's save checks like update_agent, writes the new content and
// keeps the history; a rename moves the agent with it.
func TestScreenUpdate_SavesChangesAndRenames(t *testing.T) {
	e, m, _, b := adminEnv(t)
	cur, err := e.d.Agents.Load("metro/bot")
	if err != nil {
		t.Fatal(err)
	}
	cur.Description = "nova descrição"
	np, err := b.ScreenUpdate("metro/bot", cur)
	if err != nil || np != "metro/bot" {
		t.Fatalf("update: %q %v", np, err)
	}
	got, _ := e.d.Agents.Load("metro/bot")
	if got.Description != "nova descrição" || got.Instructions != cur.Instructions {
		t.Errorf("saved %+v", got)
	}

	cur.Name, cur.Path = "robo", "metro/robo"
	np, err = b.ScreenUpdate("metro/bot", cur)
	if err != nil || np != "metro/robo" {
		t.Fatalf("rename: %q %v", np, err)
	}
	if e.histLen(t, "metro/robo") != 1 {
		t.Error("history did not follow the rename")
	}
	if l := listed(m); !strings.Contains(strings.Join(l, " "), "metro/robo") || strings.Contains(strings.Join(l, " "), "metro/bot") {
		t.Errorf("listed %v", l)
	}
}

// Invalid content comes back as FieldErrors for the form and nothing is saved.
func TestScreenUpdate_InvalidContentIsFieldErrors(t *testing.T) {
	e, _, _, b := adminEnv(t)
	cur, _ := e.d.Agents.Load("metro/bot")
	cur.Instructions = " "
	cur.Tools = []string{"rm_rf"}
	_, err := b.ScreenUpdate("metro/bot", cur)
	var fe tui.FieldError
	if err == nil || !errors.As(err, &fe) {
		t.Fatalf("err %v", err)
	}
	if !strings.Contains(err.Error(), "instruções") || !strings.Contains(err.Error(), "rm_rf") {
		t.Errorf("err %v", err)
	}
	if got, _ := e.d.Agents.Load("metro/bot"); strings.TrimSpace(got.Instructions) == "" || len(got.Tools) != 1 || got.Tools[0] != "read_file" {
		t.Errorf("saved despite the errors: %+v", got)
	}
}

// A name already taken is the name's error.
func TestScreenUpdate_NameTakenIsRefused(t *testing.T) {
	e, _, _, b := adminEnv(t)
	cur, _ := e.d.Agents.Load("metro/bot")
	cur.Name, cur.Path, cur.Space = "alfa", "alfa", ""
	_, err := b.ScreenUpdate("metro/bot", cur)
	if err == nil || !strings.Contains(err.Error(), "já existe") {
		t.Fatalf("err %v", err)
	}
	if _, lerr := e.d.Agents.Load("metro/bot"); lerr != nil {
		t.Errorf("agent lost: %v", lerr)
	}
}
