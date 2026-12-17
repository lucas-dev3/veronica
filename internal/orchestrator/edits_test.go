package orchestrator

import "testing"

func TestRing_EditEnded(t *testing.T) {
	r := NewRing(10)
	call := func(text string) { r.Add(Line{Kind: LineTool, Text: text}) }
	call(`edit_file {"path":"a.go","old":"1"}`) // of an earlier turn, cut short
	r.Add(Line{Kind: LineUser, Text: "oi"})
	call(`edit_file {"path":"a.go","old":"2"}`)
	call(`edit_file {"path":"b.go"}`)
	r.editEnded("edit_file", "edited a.go (line 4)")
	r.editEnded("edit_file", "edited c.go (line 9)")
	want := []string{"", "", "edited a.go (line 4)", ""}
	for i, l := range r.Lines() {
		if l.Result != want[i] {
			t.Errorf("line %d: %q", i, l.Result)
		}
	}
	// Two at once on one file: which is which is not known, so no place.
	r = NewRing(10)
	call(`edit_file {"path":"a.go","old":"1"}`)
	call(`edit_file {"path":"a.go","old":"2"}`)
	r.editEnded("edit_file", "edited a.go (line 4)")
	r.editEnded("edit_file", "edited a.go (line 8)")
	for i, l := range r.Lines() {
		if l.Result != "edited" {
			t.Errorf("twin %d: %q", i, l.Result)
		}
	}
}
