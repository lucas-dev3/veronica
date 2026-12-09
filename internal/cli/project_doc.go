package cli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/lucas-dev3/veronica/internal/agentdef"
)

// maxProjectDoc caps how many bytes of a CLAUDE.md reach the instructions:
// they travel in the claude command line.
const maxProjectDoc = 40 << 10

// withProjectDoc adds the CLAUDE.md of the agent's working directory (the
// current one when it has none) to the instructions of def. Only the text is
// read: the project's Claude Code settings and hooks stay out. A missing,
// empty or unreadable file changes nothing, and so does a link that leaves
// the folder or points to something other than a .md file: a cloned project
// must not send a key file to the model.
func withProjectDoc(def agentdef.Definition) agentdef.Definition {
	path, err := filepath.Abs(filepath.Join(def.Workdir, "CLAUDE.md"))
	if err != nil {
		return def
	}
	dir, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		return def
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return def
	}
	if rel, err := filepath.Rel(dir, real); err != nil || !filepath.IsLocal(rel) || !strings.EqualFold(filepath.Ext(real), ".md") {
		return def
	}
	// Stat first: opening a pipe with that name would block.
	if fi, err := os.Stat(real); err != nil || !fi.Mode().IsRegular() {
		return def
	}
	f, err := os.Open(real)
	if err != nil {
		return def
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxProjectDoc+1))
	if err != nil {
		return def
	}
	note := ""
	if len(b) > maxProjectDoc {
		n := maxProjectDoc
		for n > 0 && !utf8.RuneStart(b[n]) {
			n--
		}
		b, note = b[:n], "\n\n(arquivo cortado; leia o resto em "+path+")"
	}
	text := strings.TrimSpace(strings.ToValidUTF8(strings.ReplaceAll(string(b), "\x00", ""), ""))
	if text == "" {
		return def
	}
	def.Instructions += fmt.Sprintf("\n\n## Instruções do projeto (%s)\n\n%s%s", path, text, note)
	return def
}
