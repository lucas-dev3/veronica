package orchestrator

import (
	"encoding/json"
	"strings"
)

// maxEditLineRunes is how much of a call that changes a file its line keeps:
// the chat shows the change. A longer one is cut, and shows as any call.
const maxEditLineRunes = 24000

// changesFile reports whether the tool name changes a file by its input.
func changesFile(name string) bool { return name == "edit_file" || name == "write_file" }

// editPath is the file that line l, a call of the tool name, changes.
func editPath(l *Line, name string) (string, bool) {
	input, ok := strings.CutPrefix(l.Text, name+" ")
	if l.Kind != LineTool || l.Result != "" || !ok {
		return "", false
	}
	var in struct {
		Path string `json:"path"`
	}
	if json.Unmarshal([]byte(input), &in) != nil {
		return "", false
	}
	return in.Path, true
}

// editEnded gives the line of the call of name that just succeeded its
// result. The end of a call does not say which one it was, so the line is
// the newest open one on the file that result names. With more than one
// open on that file the place in result may be of the other: it is dropped.
func (r *Ring) editEnded(name, result string) {
	var open []*Line
	for i := r.n - 1; i >= 0; i-- {
		l := &r.buf[(r.head+i)%len(r.buf)]
		if l.Kind == LineUser {
			break // an earlier turn
		}
		if path, ok := editPath(l, name); ok && strings.Contains(result, " "+path+" (") {
			open = append(open, l)
		}
	}
	if len(open) == 0 {
		return
	}
	for _, l := range open {
		l.twin = l.twin || len(open) > 1
	}
	if open[0].twin && name == "edit_file" {
		result = "edited"
	}
	open[0].Result = result
}
