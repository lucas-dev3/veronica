package tui

import (
	"testing"

	"github.com/lucas-dev3/veronica/internal/agentdef"
)

func TestEdit_EffortIsShownAndSaved(t *testing.T) {
	r := &editRec{}
	o := r.opts()
	o.LoadAgent = func(string) (agentdef.Definition, error) {
		d := savedBot()
		d.Effort = "high"
		return d, nil
	}
	asciiRenderer(t)
	m := openForm(t, sized(t, New(editFake(), o), 120, 40), "/edit metro/bot")
	if v := mm(t, m).form.values()[FieldEffort]; v != "high" {
		t.Fatalf("form effort = %q", v)
	}
	save(t, m)
	if r.def.Effort != "high" {
		t.Errorf("saved effort = %q", r.def.Effort)
	}
}
