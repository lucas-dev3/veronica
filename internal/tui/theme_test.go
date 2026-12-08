package tui

import (
	"fmt"
	"io"
	"regexp"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/lucas-dev3/veronica/internal/orchestrator"
)

// profileRenderer makes the default lipgloss renderer use color profile p
// for the rest of the test.
func profileRenderer(t *testing.T, p termenv.Profile) {
	t.Helper()
	old := lipgloss.DefaultRenderer()
	r := lipgloss.NewRenderer(io.Discard)
	r.SetColorProfile(p)
	lipgloss.SetDefaultRenderer(r)
	t.Cleanup(func() { lipgloss.SetDefaultRenderer(old) })
}

var allStates = []orchestrator.State{
	orchestrator.StateWorking, orchestrator.StateWaiting, orchestrator.StateIdle,
	orchestrator.StateDone, orchestrator.StateFailed, orchestrator.StateBusy,
}

func TestTheme_StateColorsDifferAndAreStable(t *testing.T) {
	profileRenderer(t, termenv.TrueColor)
	th, again := newTheme(), newTheme()
	seen := map[string]orchestrator.State{}
	for _, s := range allStates {
		got := th.State(s).Render("x")
		if got == "x" {
			t.Fatalf("estado %q sem cor sob TrueColor", s)
		}
		if prev, dup := seen[got]; dup {
			t.Fatalf("estados %q e %q com o mesmo estilo %q", prev, s, got)
		}
		seen[got] = s
		if a := again.State(s).Render("x"); a != got {
			t.Fatalf("estilo de %q instável: %q != %q", s, got, a)
		}
	}
	want := map[orchestrator.State]string{
		orchestrator.StateWorking: "►", orchestrator.StateWaiting: "…", orchestrator.StateIdle: "■",
		orchestrator.StateDone: "✓", orchestrator.StateFailed: "✗", orchestrator.StateBusy: "⊘",
	}
	for s, sym := range want {
		if got := stateSymbol(s); got != sym {
			t.Fatalf("stateSymbol(%q) = %q, quero %q", s, got, sym)
		}
	}
}

func TestTheme_AgentColorStableAndSpread(t *testing.T) {
	profileRenderer(t, termenv.TrueColor)
	th := newTheme()
	colors := map[string]bool{}
	for i := 0; i < 40; i++ {
		p := fmt.Sprintf("metro/espaco%d/agente%d", i%3, i)
		a, b := th.AgentColor(p).Render("x"), newTheme().AgentColor(p).Render("x")
		if a != b {
			t.Fatalf("cor de %q instável: %q != %q", p, a, b)
		}
		if a == "x" {
			t.Fatalf("agente %q sem cor", p)
		}
		colors[a] = true
	}
	if len(colors) < 5 {
		t.Fatalf("só %d cores distintas em 40 agentes", len(colors))
	}
}

// boxBody is a body of styled rows, one of them wider than any box.
func boxBody(th theme) []string {
	return []string{
		th.OK.Render("▶ rodando") + " tarefa",
		th.Err.Render("✗ " + strings.Repeat("falha longa ", 8)),
		"漢字 largo",
	}
}

func TestBox_ExactSizeAtManySizes(t *testing.T) {
	asciiRenderer(t)
	th := newTheme()
	for w := 0; w <= 40; w++ {
		for h := -1; h <= 12; h++ {
			got := th.box([2]string{"título comprido da caixa", "título"}, boxBody(th), w, h)
			if len(got) != max(h, 0) {
				t.Fatalf("w=%d h=%d: %d linhas", w, h, len(got))
			}
			for i, l := range got {
				if lw := lipgloss.Width(l); lw != w {
					t.Fatalf("w=%d h=%d linha %d: %d células: %q", w, h, i, lw, l)
				}
			}
			if h == 1 && w >= 3 && !strings.HasPrefix(got[0], "┌") {
				t.Fatalf("w=%d h=1: não é a borda de cima: %q", w, got[0])
			}
		}
	}
}

func TestBox_TitleCutAndSanitizedByCaller(t *testing.T) {
	asciiRenderer(t)
	th := newTheme()
	title := "título bem comprido 漢字漢字漢字 com runas largas"
	for w := 3; w <= 40; w++ {
		got := th.box([2]string{title}, nil, w, 3)
		top := got[0]
		if lw := lipgloss.Width(top); lw != w {
			t.Fatalf("w=%d: borda com %d células: %q", w, lw, top)
		}
		if w >= 8 && !strings.Contains(top, "…") {
			t.Fatalf("w=%d: título sem marca de corte: %q", w, top)
		}
	}
	// A title that fits is shown whole.
	if top := th.box([2]string{"logs"}, nil, 20, 2)[0]; top != "┌─ logs ───────────┐" {
		t.Fatalf("borda: %q", top)
	}
}

var ansiSeq = regexp.MustCompile("\x1b\\[[0-9;]*m")

func TestBox_SameGeometryAcrossColorProfiles(t *testing.T) {
	render := func(p termenv.Profile) [][]string {
		profileRenderer(t, p)
		th := newTheme()
		var out [][]string
		for _, sz := range [][2]int{{2, 3}, {10, 4}, {25, 6}, {40, 8}} {
			out = append(out, th.box([2]string{"título comprido da caixa", "título"}, boxBody(th), sz[0], sz[1]))
		}
		return out
	}
	ascii := render(termenv.Ascii)
	for _, p := range []termenv.Profile{termenv.TrueColor, termenv.ANSI256, termenv.ANSI} {
		got := render(p)
		for b := range ascii {
			for i := range ascii[b] {
				if lipgloss.Width(got[b][i]) != lipgloss.Width(ascii[b][i]) {
					t.Fatalf("perfil %v caixa %d linha %d: %d != %d células", p, b, i,
						lipgloss.Width(got[b][i]), lipgloss.Width(ascii[b][i]))
				}
				if plain := ansiSeq.ReplaceAllString(got[b][i], ""); plain != ascii[b][i] {
					t.Fatalf("perfil %v caixa %d linha %d: texto %q != %q", p, b, i, plain, ascii[b][i])
				}
			}
		}
	}
}

// dashBeforeTheme is the Ascii dashboard of panelFake captured before the
// theme refactor and updated on purpose for the header and the summary
// strip of the visual fidelity design (task 3) and for the mascot beside
// them at 120x30 (task 4: the top 8 rows; task 5: they now hold working
// frame 0 of the animated mascot, as an agent of panelFake works) and for
// the tree table of the agents (task 6: its title, group headers and
// connectors) and for the final review (the table columns and state words,
// the agent labels of the logs and results); the rest of it must not change
// a byte.
var dashBeforeTheme = map[string][]string{
	"120x30": {
		"         ██▄  > veronica │ múltiplos espaços • agentes personalizados • execução em paralelo    [ dom, 29 nov 14:05:09 ]",
		"  ▄████▄▀▄▀▀  ┌─ visão geral (agentes) ─┐┌─ tarefas (últimas 24h) ─┐┌─ progresso geral ──────┐┌─ totais ───────────────┐",
		" ████████     │ ocupados              1 ││ concluídas            0 ││ ░░░░░░░░░░░░░░░░░   -- ││ ▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁ │",
		" ███▄██▄█ █   │ rodando               1 ││ em execução           0 ││ ativos    ██░░░░░  20% ││ tarefas concluídas   0 │",
		"▄██▄██▄██▄█   │ na fila               1 ││ com falha             0 ││ na fila   █░░░░░░  20% ││ tempo total         0s │",
		"▀████████▀    │ pausados              2 ││ interrompidas         0 ││ pausados  ███░░░░  40% ││ execuções hoje       0 │",
		" ▀ ██▀██      │ com falha             1 ││ total ─────────────── 0 ││ com falha █░░░░░░  20% ││                        │",
		"  ▄█▀ ▀█▄     └─────────────────────────┘└─────────────────────────┘└────────────────────────┘└────────────────────────┘",
		"┌─ espaços / agentes (6) ──────────────────────────────────────────────┐ ┌─ logs recentes (tempo real) ────────────────┐",
		"│ nome         função         estado      tarefa atual tempo  atividade│ │ 14:04:09 [vendas@metro] ▸ faça o relatório  │",
		"│ ▼ metro (2 agentes)                                                  │ │ 14:04:39 [contas] → Bash ls extratos        │",
		"│ ├─ vendas     vende         … na fila   relatório s… 10s    ·        │ │ 14:04:49 [quebrado] ✗ conexão recusada      │",
		"│ └─ ▼ financeiro (1 agente)                                           │ │ 14:05:04 [contas] São 42 lançamentos        │",
		"│    └─ contas  paga as con…  ► rodando   conciliar e… 1m35s  ⠋ Bash   │ │                                             │",
		"│ outro                       ⊘ ocupado                       ·        │ │                                             │",
		"│ pronto                      ✓ concluído                     ·        │ │                                             │",
		"│ quebrado                    ✗ com falha                     ·        │ │                                             │",
		"│ solto         faz de tudo   ■ pausado                       · Read   │ └─────────────────────────────────────────────┘",
		"│                                                                      │ ┌─ resultados de execução (últimas tarefas) ──┐",
		"│                                                                      │ │ ✓ [contas] conciliar outubro         (1m05s)│",
		"│                                                                      │ │ ✗ [quebrado] importar notas — boom      (3s)│",
		"│                                                                      │ │ ■ [vendas@metro] planilha            (2h00m)│",
		"│                                                                      │ │                                             │",
		"│                                                                      │ │                                             │",
		"│                                                                      │ │                                             │",
		"│                                                                      │ │                                             │",
		"│                                                                      │ │                                             │",
		"└──────────────────────────────────────────────────────────────────────┘ └─────────────────────────────────────────────┘",
		"Tab navega · Enter abre · /runs /logs · /help ajuda                                   modo: orquestração · paralelo: 1/4",
		"> ▏                                                                                                                     ",
	},
	"100x24": {
		"> veronica │ múltiplos espaços • agentes personalizados • execução em paralelo      [ dom 14:05:09 ]",
		"┌─ agentes ─────────────┐┌─ tarefas 24h ─────────┐┌─ progresso geral ─────┐┌─ totais ──────────────┐",
		"│ ocupados            1 ││ concluídas          0 ││ ░░░░░░░░░░░░░░░░   -- ││ ▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁ │",
		"│ rodando             1 ││ em execução         0 ││ ativos    █░░░░░  20% ││ tarefas concluídas  0 │",
		"│ na fila             1 ││ com falha           0 ││ na fila   █░░░░░  20% ││ tempo total        0s │",
		"│ pausados            2 ││ interrompidas       0 ││ pausados  ███░░░  40% ││ execuções hoje      0 │",
		"│ com falha           1 ││ total ───────────── 0 ││ com falha █░░░░░  20% ││                       │",
		"└───────────────────────┘└───────────────────────┘└───────────────────────┘└───────────────────────┘",
		"┌─ espaços / agentes (6) ──────────────────────────────────┐ ┌─ logs recentes (tempo real) ────────┐",
		"│ nome         estado      tarefa atual    tempo  atividade│ │ 14:04:09 [vendas] ▸ faça o relatório│",
		"│ ▼ metro (2 agentes)                                      │ │ 14:04:39 [contas] → Bash ls extratos│",
		"│ ├─ vendas    … na fila   relatório sema… 10s    ·        │ │ 14:04:49 [quebrado] ✗ conexão recus…│",
		"│ └─ ▼ financeiro (1 agente)                               │ │ 14:05:04 [contas] São 42 lançamentos│",
		"│    └─ contas ► rodando   conciliar extr… 1m35s  ⠋ Bash   │ │                                     │",
		"│ outro        ⊘ ocupado                          ·        │ └─────────────────────────────────────┘",
		"│ pronto       ✓ concluído                        ·        │ ┌─ resultados de execução ────────────┐",
		"│ quebrado     ✗ com falha                        ·        │ │ ✓ [contas] conciliar outubro (1m05s)│",
		"│ solto        ■ pausado                          · Read   │ │ ✗ [quebrado] importar notas     (3s)│",
		"│                                                          │ │ ■ [vendas] planilha          (2h00m)│",
		"│                                                          │ │                                     │",
		"│                                                          │ │                                     │",
		"└──────────────────────────────────────────────────────────┘ └─────────────────────────────────────┘",
		"Tab navega · Enter abre · /runs /logs · /help ajuda               modo: orquestração · paralelo: 1/4",
		"> ▏                                                                                                 ",
	},
}

func TestDashboard_UnchangedInAsciiAfterRefactor(t *testing.T) {
	asciiRenderer(t)
	for _, sz := range [][2]int{{120, 30}, {100, 24}} {
		key := fmt.Sprintf("%dx%d", sz[0], sz[1])
		got := strings.Split(dashModel(t, panelFake(), Options{}, sz[0], sz[1]).View(), "\n")
		want := dashBeforeTheme[key]
		if len(got) != len(want) {
			t.Fatalf("%s: %d linhas, quero %d", key, len(got), len(want))
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("%s linha %d:\n got %q\nwant %q", key, i, got[i], want[i])
			}
		}
	}
}
