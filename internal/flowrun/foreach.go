package flowrun

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/lucas-dev3/veronica/internal/workflows"
)

// itemVar is the variable that holds the current item inside a para_cada block.
const itemVar = "item"

// forEach runs s.Passos once per element of the JSON array in the result of
// step s.Lista, items in sequence. Each item gets its own copy of the
// variables, so block results never reach other items or the steps after the
// loop. A failed block step ends only its item; the para_cada fails when there
// was at least one item and every item failed.
func (x *walker) forEach(s workflows.Step, path string) result {
	items, ok := parseList(x.vars[s.Lista])
	if !ok {
		return result{end: endFail, err: fmt.Sprintf("a lista de \"%s\" não é um JSON array", cleanErr(s.Lista))}
	}
	if limit := x.e.lim.MaxItems; len(items) > limit {
		return result{end: endFail, err: fmt.Sprintf("a lista de \"%s\" tem %d itens; o limite é %d", cleanErr(s.Lista), len(items), limit)}
	}
	if !x.queueItems(s, path, len(items)) {
		return result{end: endStop}
	}

	// A rejected item is neither completed nor failed, so it keeps the loop
	// from failing.
	failed := 0
	for i, item := range items {
		y := *x
		y.vars = make(map[string]string, len(x.vars)+len(s.Passos)+1)
		for k, v := range x.vars {
			y.vars[k] = v
		}
		y.vars[itemVar] = item
		switch y.item(s.Passos, i+1) {
		case endStop:
			return result{end: endStop}
		case endFail:
			failed++
		}
	}
	if len(items) > 0 && failed == len(items) {
		return result{end: endFail, err: fmt.Sprintf("todos os %d itens falharam", len(items))}
	}

	if !x.update(path, func(st *StepSnapshot) { st.State = StepDone }) {
		return result{end: endStop}
	}
	return result{end: endNext}
}

// queueItems adds the queued block step occurrences for n items right after
// the para_cada at path; false if the run is no longer open.
func (x *walker) queueItems(s workflows.Step, path string, n int) bool {
	occ := make([]StepSnapshot, 0, n*len(s.Passos))
	for i := 1; i <= n; i++ {
		for _, b := range s.Passos {
			occ = append(occ, StepSnapshot{Path: itemPath(b.ID, i), ID: b.ID, Tipo: b.Tipo, Item: i})
		}
	}
	e := x.e
	e.mu.Lock()
	defer e.mu.Unlock()
	if !x.r.open() || x.r.step(path) == nil {
		return false
	}
	x.r.insertAfter(path, occ)
	e.notifyLocked()
	return true
}

// item runs one pass of the block for item n (1-based). It returns endNext
// when the item completed (every block step finished, or a condicao jumped to
// fim), endFail when a step failed, endReject when an aprovacao was rejected
// (the rest of the item is then parado) and endStop when the run ended.
func (x *walker) item(steps []workflows.Step, n int) stepEnd {
	pathOf := func(id string) string { return itemPath(id, n) }
	j, res := x.walk(steps, pathOf)
	var ok bool
	switch res.end {
	case endNext, endStop:
		return res.end
	case endFail:
		ok = x.endItem(pathOf(steps[j].ID), StepFailed, res.err, steps[j+1:], n)
	case endReject:
		ok = x.endItem(pathOf(steps[j].ID), StepStopped, msgRejected, steps[j+1:], n)
	}
	if !ok {
		return endStop
	}
	return res.end
}

// endItem puts path in state with errText and the item's remaining block
// steps parado, without ending the run; false if the run already ended.
func (x *walker) endItem(path, state, errText string, rest []workflows.Step, n int) bool {
	return x.update(path, func(st *StepSnapshot) {
		st.State = state
		st.Err = errText
		for _, s := range rest {
			if st := x.r.step(itemPath(s.ID, n)); st != nil {
				st.State = StepStopped
			}
		}
	})
}

func itemPath(id string, n int) string {
	return fmt.Sprintf("%s[%d]", id, n)
}

// parseList reads text as a JSON array, tolerating surrounding whitespace and
// a Markdown code fence. A string element is returned raw (unquoted); any
// other element is its compact JSON text.
func parseList(text string) ([]string, bool) {
	t := unfence(strings.TrimSpace(text))
	if !strings.HasPrefix(t, "[") { // also rules out null, which decodes to a nil slice
		return nil, false
	}
	var raw []json.RawMessage
	if err := json.Unmarshal([]byte(t), &raw); err != nil {
		return nil, false
	}
	items := make([]string, 0, len(raw))
	for _, el := range raw {
		el = bytes.TrimSpace(el)
		if len(el) > 0 && el[0] == '"' {
			var str string
			if err := json.Unmarshal(el, &str); err != nil {
				return nil, false
			}
			items = append(items, str)
			continue
		}
		var b bytes.Buffer
		if err := json.Compact(&b, el); err != nil {
			return nil, false
		}
		items = append(items, b.String())
	}
	return items, true
}

// unfence strips a ```lang ... ``` fence around t (already trimmed), if any.
func unfence(t string) string {
	if len(t) < 6 || !strings.HasPrefix(t, "```") || !strings.HasSuffix(t, "```") {
		return t
	}
	inner := t[3 : len(t)-3]
	// Drop the info string ("json") on the fence line.
	if nl := strings.IndexByte(inner, '\n'); nl >= 0 && !strings.Contains(inner[:nl], "[") {
		inner = inner[nl+1:]
	}
	return strings.TrimSpace(inner)
}
