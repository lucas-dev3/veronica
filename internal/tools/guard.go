package tools

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// errSecretsDenied refuses a file tool on veronica's key files. Fixed text:
// it never holds a path's content.
var errSecretsDenied = errors.New("acesso negado: arquivo de chaves da Veronica")

// Option configures NewDefaultRegistry.
type Option func(*options)

type options struct{ guard *secretsGuard }

// DenySecrets makes the file tools (read_file, write_file, edit_file)
// refuse veronica's key files at paths (secrets.yaml, mcp_tokens.yaml): each
// file, the files named "<name>.*" beside it (its .bad-* backups and its
// lock) and the temp files of its atomic write (".<stem>-*", e.g.
// ".secrets-*" for secrets.yaml), however the path is spelled (relative,
// "..", symbolic links). It is partial protection: shell and the other
// tools are not covered, and a link swapped between the check and the use
// is not caught. Empty paths deny nothing.
func DenySecrets(paths ...string) Option {
	return func(o *options) {
		for _, path := range paths {
			if path == "" {
				continue
			}
			abs, err := filepath.Abs(path)
			if err != nil {
				continue
			}
			if o.guard == nil {
				o.guard = &secretsGuard{}
			}
			name := filepath.Base(abs)
			o.guard.files = append(o.guard.files, guardedFile{
				name:      name,
				tmpPrefix: "." + strings.TrimSuffix(name, filepath.Ext(name)) + "-",
				dirs:      dirForms(filepath.Dir(abs)),
			})
		}
	}
}

// secretsGuard is the deny list of the key files.
type secretsGuard struct{ files []guardedFile }

// guardedFile is one key file: the files named after name, or starting with
// tmpPrefix, in any spelling of its folder.
type guardedFile struct {
	name, tmpPrefix string
	dirs            []string // the folder as given and with its links resolved
}

// dirForms is dir cleaned and, when it differs, with its links resolved.
func dirForms(dir string) []string {
	out := []string{filepath.Clean(dir)}
	if r := realPath(dir); r != out[0] {
		out = append(out, r)
	}
	return out
}

// realPath resolves the links of the longest existing prefix of p (made
// absolute and clean) and joins the rest, so a file not created yet is
// placed where it would be created.
func realPath(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		return filepath.Clean(p)
	}
	var rest []string
	cur := abs
	for {
		if r, err := filepath.EvalSymlinks(cur); err == nil {
			return filepath.Join(append([]string{r}, rest...)...)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return abs
		}
		rest = append([]string{filepath.Base(cur)}, rest...)
		cur = parent
	}
}

// denied reports whether p (already joined onto the workdir) is, or lies
// under, one of the key files.
func (g *secretsGuard) denied(p string) bool {
	if g == nil {
		return false
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return true // fail closed
	}
	for _, cand := range []string{filepath.Clean(abs), realPath(abs)} {
		for _, f := range g.files {
			for _, dir := range f.dirs {
				rel, err := filepath.Rel(dir, cand)
				if err != nil || rel == "." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || rel == ".." {
					continue
				}
				first := strings.SplitN(rel, string(os.PathSeparator), 2)[0]
				if first == f.name || strings.HasPrefix(first, f.name+".") || strings.HasPrefix(first, f.tmpPrefix) {
					return true
				}
			}
		}
	}
	return false
}
