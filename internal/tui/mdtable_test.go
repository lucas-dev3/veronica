package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
)

func tableLines(lines []styledLine) []string {
	var out []string
	for _, l := range lines {
		var b strings.Builder
		for _, s := range l {
			b.WriteString(s.text)
		}
		out = append(out, strings.TrimRight(b.String(), " "))
	}
	return out
}

func TestMarkdownTable_Aligned(t *testing.T) {
	got := tableLines(renderMarkdown("| Card | Status | Criado em |\n|---|:---:|---:|\n| TASK-795 | Em andamento | 01/12/2026 |\n| TASK-7 | **Testes** | 02/12/2026 |\ndepois", 80, newTheme()))
	mdWant(t, got,
		"Card     │ Status       │ Criado em",
		"─────────┼──────────────┼───────────",
		"TASK-795 │ Em andamento │ 01/12/2026",
		"TASK-7   │ Testes       │ 02/12/2026",
		"depois")
}

func mdWant(t *testing.T, got []string, want ...string) {
	t.Helper()
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// A narrow screen wraps the widest column; short ones stay whole.
func TestMarkdownTable_WrapsTheWidestColumn(t *testing.T) {
	src := "| Card | Título |\n|---|---|\n| TASK-795 | corrigir o erro ao exportar o relatório de exemplo |"
	got := tableLines(renderMarkdown(src, 30, newTheme()))
	mdWant(t, got,
		"Card     │ Título",
		"─────────┼────────────────────",
		"TASK-795 │ corrigir o erro ao",
		"         │ exportar o",
		"         │ relatório de",
		"         │ exemplo")
	for w := 1; w <= 40; w++ {
		for _, l := range renderMarkdown(src, w, newTheme()) {
			if segsWidth(l) > w {
				t.Fatalf("width %d: line too wide: %v", w, l)
			}
		}
	}
}

func TestMarkdownTable_UnevenRowsAndEscapedPipe(t *testing.T) {
	got := tableLines(renderMarkdown("| A | B |\n|--|--|\n| só um |\n| x \\| y | 2 | sobra |", 40, newTheme()))
	mdWant(t, got,
		"A     │ B",
		"──────┼──",
		"só um │",
		"x | y │ 2")
}

// Without the separator line (or while it is still streaming) the text
// stays as it came.
func TestMarkdownTable_NeedsTheSeparator(t *testing.T) {
	mdWant(t, tableLines(renderMarkdown("| A | B |\n| 1 | 2 |", 40, newTheme())), "| A | B |", "| 1 | 2 |")
	mdWant(t, tableLines(renderMarkdown("| A | B |", 40, newTheme())), "| A | B |")
}

func TestMarkdownLinks_AreBlue(t *testing.T) {
	th := newTheme()
	blue := th.Info.GetForeground()
	linked := func(src string) []string {
		var out []string
		for _, l := range renderMarkdown(src, 200, th) {
			for _, s := range l {
				if s.st.GetForeground() == blue && strings.TrimSpace(s.text) != "" {
					out = append(out, s.text)
				}
			}
		}
		return out
	}
	for src, want := range map[string]string{
		"veja [docs](https://x.io/a) agora":   "docs (https://x.io/a)",
		"abra https://x.io/a_b_c. Depois":     "https://x.io/a_b_c",
		"(em http://y.io/z)":                  "http://y.io/z",
		"**https://x.io/negrito**":            "https://x.io/negrito",
		"| L |\n|---|\n| https://x.io/cel |":  "https://x.io/cel",
		"`https://x.io/codigo` e httpbin sem": "",
	} {
		if got := strings.Join(linked(src), "+"); got != want {
			t.Errorf("%q: blue = %q, want %q", src, got, want)
		}
	}
	// The trailing period stays outside the link but on the line.
	mdWant(t, tableLines(renderMarkdown("abra https://x.io/a. Depois", 200, th)), "abra https://x.io/a. Depois")
}

// The user's own text keeps its characters; only addresses turn blue.
func TestUserLinks(t *testing.T) {
	got := linkSegs("veja *isto* em https://x.io/a, ok", lipgloss.NewStyle())
	var text, blue string
	for _, s := range got {
		text += s.text
		if s.st.GetForeground() == newTheme().Info.GetForeground() {
			blue += s.text
		}
	}
	if text != "veja *isto* em https://x.io/a, ok" || blue != "https://x.io/a" {
		t.Errorf("text %q, blue %q", text, blue)
	}
}
