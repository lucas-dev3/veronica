// Package skills finds the skills installed in a provider account's folder
// and hands them to agents.
package skills

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

// PromptLimit caps, in characters, the catalog added to the system prompt.
const PromptLimit = 16000

const (
	mainFile    = "SKILL.md"
	maxFileSize = 100 << 10
)

var nameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*(:[A-Za-z0-9][A-Za-z0-9_.-]*)?$`)

// Skill is one installed skill.
type Skill struct {
	Name           string // "plugin:skill" for a plugin's
	Description    string // one line, without control characters
	Dir            string // resolved folder; reads never leave it
	ModelInvocable bool   // false: disable-model-invocation
	UserInvocable  bool   // false: user-invocable: false
}

// Catalog is the skills of one account, sorted by name.
type Catalog []Skill

// Discover reads the skills of the account folders homes: skills/*,
// skills/synced/*/* and the plugins enabled in settings.json of each. A name
// found twice is the first one's. What cannot be read is left out. An empty
// home has no skills.
func Discover(homes ...string) Catalog {
	var c Catalog
	seen := map[string]bool{}
	add := func(prefix, dir string) {
		s, ok := load(prefix, dir)
		if ok && !seen[s.Name] {
			seen[s.Name] = true
			c = append(c, s)
		}
	}
	for _, home := range homes {
		// A relative folder would resolve against the working directory,
		// which may be an untrusted repository. Plugin paths are held to
		// the same.
		if !filepath.IsAbs(home) {
			continue
		}
		base := filepath.Join(home, "skills")
		for _, d := range children(base) {
			add("", d)
		}
		for _, a := range children(filepath.Join(base, "synced")) {
			for _, d := range children(a) {
				add("", d)
			}
		}
		for _, p := range plugins(home) {
			for _, d := range children(filepath.Join(p.path, "skills")) {
				add(p.name+":", d)
			}
		}
	}
	slices.SortFunc(c, func(a, b Skill) int { return strings.Compare(a.Name, b.Name) })
	return c
}

// children lists the entries of dir; a missing dir has none.
func children(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, filepath.Join(dir, e.Name()))
	}
	return out
}

type plugin struct{ name, path string }

// plugins are the installed plugins of home that settings.json enables.
func plugins(home string) []plugin {
	var settings struct {
		Enabled map[string]any `json:"enabledPlugins"`
	}
	var installed struct {
		Plugins map[string][]struct {
			Scope string `json:"scope"`
			Path  string `json:"installPath"`
		} `json:"plugins"`
	}
	if !readJSON(filepath.Join(home, "settings.json"), &settings) ||
		!readJSON(filepath.Join(home, "plugins", "installed_plugins.json"), &installed) {
		return nil
	}
	var out []plugin
	for key, versions := range installed.Plugins {
		if on, _ := settings.Enabled[key].(bool); !on || len(versions) == 0 {
			continue
		}
		pick := versions[len(versions)-1]
		for _, v := range versions {
			if v.Scope == "user" {
				pick = v
			}
		}
		name, _, _ := strings.Cut(key, "@")
		if filepath.IsAbs(pick.Path) {
			out = append(out, plugin{name, pick.Path})
		}
	}
	// By name, then path: the same plugin name from two marketplaces
	// resolves the same way every time.
	slices.SortFunc(out, func(a, b plugin) int { return strings.Compare(a.name+a.path, b.name+b.path) })
	return out
}

func readJSON(path string, v any) bool {
	b, err := os.ReadFile(path)
	return err == nil && json.Unmarshal(b, v) == nil
}

// load reads the skill in dir; ok is false without a readable SKILL.md with
// valid frontmatter.
func load(prefix, dir string) (Skill, bool) {
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return Skill{}, false
	}
	b, err := readInside(real, mainFile)
	if err != nil {
		return Skill{}, false
	}
	head, _, ok := split(string(b))
	if !ok {
		return Skill{}, false
	}
	var meta struct {
		Name         string `yaml:"name"`
		Description  string `yaml:"description"`
		DisableModel bool   `yaml:"disable-model-invocation"`
		User         *bool  `yaml:"user-invocable"`
	}
	if yaml.Unmarshal([]byte(head), &meta) != nil {
		return Skill{}, false
	}
	name := meta.Name
	if name == "" {
		name = filepath.Base(dir)
	}
	name = prefix + name
	if !nameRe.MatchString(name) {
		return Skill{}, false
	}
	return Skill{
		Name: name, Description: oneLine(meta.Description), Dir: real,
		ModelInvocable: !meta.DisableModel,
		UserInvocable:  meta.User == nil || *meta.User,
	}, true
}

// readInside reads the regular file at rel inside dir, up to one byte past
// maxFileSize. os.Root refuses paths and symlinks that leave dir.
func readInside(dir, rel string) ([]byte, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	// Stat first: opening a FIFO would block.
	info, err := root.Stat(rel)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s não é um arquivo", rel)
	}
	f, err := root.Open(rel)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, maxFileSize+1))
}

// split separates the frontmatter from the body.
func split(s string) (head, body string, ok bool) {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	rest, ok := strings.CutPrefix(s, "---\n")
	if !ok {
		return "", "", false
	}
	head, body, ok = strings.Cut(rest, "\n---")
	if !ok {
		return "", "", false
	}
	return head, strings.TrimLeft(body, "-\n"), true
}

func oneLine(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return ' '
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

// Lookup finds a skill by its name, or by the name without the plugin when
// only one skill has it. Case is ignored.
func (c Catalog) Lookup(name string) (Skill, bool) {
	for _, s := range c {
		if strings.EqualFold(s.Name, name) {
			return s, true
		}
	}
	var found []Skill
	for _, s := range c {
		if _, short, ok := strings.Cut(s.Name, ":"); ok && strings.EqualFold(short, name) {
			found = append(found, s)
		}
	}
	if len(found) == 1 {
		return found[0], true
	}
	return Skill{}, false
}

const promptHeader = "\n\n## Skills\n\nSkills são instruções prontas. Quando uma servir ao pedido, chame a ferramenta skill com o nome dela antes de agir. Use só as ferramentas que você tem.\n"

// Prompt is the block of the system prompt listing the skills the agent may
// load by itself, in at most limit characters while the names fit; "" when
// there is none.
func (c Catalog) Prompt(limit int) string {
	var list []Skill
	names := utf8.RuneCountInString(promptHeader)
	for _, s := range c {
		if s.ModelInvocable {
			list = append(list, s)
			names += utf8.RuneCountInString("\n- " + s.Name)
		}
	}
	if len(list) == 0 {
		return ""
	}
	// What the names leave, shared equally; ": " is part of each share.
	share := (limit-names)/len(list) - 2
	var b strings.Builder
	b.WriteString(promptHeader)
	for _, s := range list {
		b.WriteString("\n- " + s.Name)
		if d := []rune(s.Description); share > 0 && len(d) > 0 {
			b.WriteString(": " + string(d[:min(share, len(d))]))
		}
	}
	return b.String()
}
