package skills

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"
)

// ToolName is the name of the tool that loads a skill.
const ToolName = "skill"

type allowKey struct{}

// Tool loads the skills of a catalog for the model. It implements tools.Tool.
type Tool struct {
	Catalog Catalog
	// Home, when set, is read again for a name the catalog lacks: a runner
	// outlives the installation of a skill.
	Home string
}

// Name returns ToolName.
func (Tool) Name() string { return ToolName }

// Description tells the model what the tool does.
func (Tool) Description() string {
	return "Carrega uma skill pelo nome e devolve as instruções dela. Com file, devolve um arquivo da pasta da skill."
}

// Schema is the JSON schema of the input.
func (Tool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"name":{"type":"string","description":"nome da skill"},"file":{"type":"string","description":"caminho relativo dentro da pasta da skill"}},"required":["name"]}`)
}

// Run returns the skill's folder, then its SKILL.md body or the asked file.
func (t Tool) Run(ctx context.Context, input json.RawMessage) (string, error) {
	var in struct{ Name, File string }
	if err := json.Unmarshal(input, &in); err != nil {
		return "", fmt.Errorf("entrada inválida: %w", err)
	}
	s, ok := t.Catalog.Lookup(in.Name)
	if !ok {
		s, ok = Discover(t.Home).Lookup(in.Name)
	}
	if !ok {
		return "", fmt.Errorf("skill desconhecida: %q", in.Name)
	}
	if allowed, _ := ctx.Value(allowKey{}).(string); !s.ModelInvocable && allowed != s.Name {
		return "", fmt.Errorf("a skill %q só pode ser acionada pela pessoa, com /%s", s.Name, s.Name)
	}
	file := in.File
	if file == "" {
		file = mainFile
	}
	if !filepath.IsLocal(file) {
		return "", errors.New("o arquivo precisa estar dentro da pasta da skill")
	}
	b, err := readInside(s.Dir, file)
	if err != nil {
		return "", fmt.Errorf("lendo %q da skill: %w", file, err)
	}
	cut := len(b) > maxFileSize
	if cut {
		b = b[:maxFileSize]
		// Drop only a rune the cut left incomplete at the end.
		for range utf8.UTFMax - 1 {
			if r, size := utf8.DecodeLastRune(b); r != utf8.RuneError || size != 1 {
				break
			}
			b = b[:len(b)-1]
		}
	}
	text := string(b)
	if in.File == "" {
		if _, body, ok := split(text); ok {
			text = body
		}
	}
	text = strings.ReplaceAll(text, "${CLAUDE_SKILL_DIR}", s.Dir)
	if cut {
		text += "\n[truncado em 100 KB]"
	}
	return "Pasta da skill: " + s.Dir + "\n\n" + text, nil
}

const requestMark = "\n\nPedido: "

// directiveFormat is what "/<skill> text" sends to the agent.
const directiveFormat = "Use a skill %q: chame a ferramenta skill com esse nome e siga as instruções."

var (
	directiveRe = regexp.MustCompile(`^Use a skill "([^"]+)": chame a ferramenta skill `)
	slashRe     = regexp.MustCompile(`^/([A-Za-z0-9_.:-]+)(?:\s+|$)`)
)

// Slash splits "/name text"; ok is false for a line that is not of that
// form (a path such as /etc/hosts is not).
func Slash(line string) (name, text string, ok bool) {
	line = strings.TrimSpace(line)
	m := slashRe.FindStringSubmatch(line)
	if m == nil {
		return "", "", false
	}
	return m[1], strings.TrimSpace(line[len(m[0]):]), true
}

// Expand turns "/<skill> text" into the message for the agent; ok is false
// when line does not invoke a skill the person may invoke.
func (c Catalog) Expand(line string) (string, bool) {
	name, text, ok := Slash(line)
	if !ok {
		return "", false
	}
	s, ok := c.Lookup(name)
	if !ok || !s.UserInvocable {
		return "", false
	}
	msg := fmt.Sprintf(directiveFormat, s.Name)
	if text != "" {
		msg += requestMark + text
	}
	return msg, true
}

// Typed is what the person typed for a message made by Expand: "/name
// text". ok is false for any other message.
func Typed(msg string) (name, text string, ok bool) {
	m := directiveRe.FindStringSubmatch(msg)
	if m == nil {
		return "", "", false
	}
	head := fmt.Sprintf(directiveFormat, m[1])
	rest, found := strings.CutPrefix(msg, head)
	if !found {
		return "", "", false
	}
	if rest != "" {
		if rest, found = strings.CutPrefix(rest, requestMark); !found {
			return "", "", false
		}
	}
	return m[1], rest, true
}

// Allow returns the context of a turn the person started with input: when it
// is a directive of Expand, that skill may be loaded even if the model may
// not invoke it by itself. Only call it for input typed by the person.
func Allow(ctx context.Context, input string) context.Context {
	if m := directiveRe.FindStringSubmatch(input); m != nil {
		return context.WithValue(ctx, allowKey{}, m[1])
	}
	return ctx
}
