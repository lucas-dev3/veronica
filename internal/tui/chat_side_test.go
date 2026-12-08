package tui

import (
	"regexp"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/orchestrator"
)

// sideFake is chatFake with the data of the right column: atlas (backend
// given) in metro with usage totals and memory, two other agents of metro,
// one agent of another space and a loose one.
func sideFake(backend string) *fakeOrch {
	f := chatFake()
	f.set(
		orchestrator.Summary{Name: "atlas", Path: chatPath, Space: "metro", Responsabilidade: "coordena o projeto", Backend: backend, State: orchestrator.StateWorking, Started: chatNow},
		orchestrator.Summary{Name: "nick", Space: "metro", Responsabilidade: "planejamento", State: orchestrator.StateIdle},
		orchestrator.Summary{Name: "coulson", Space: "metro", Responsabilidade: "execução", State: orchestrator.StateIdle},
		orchestrator.Summary{Name: "longe", Space: "vendas", Responsabilidade: "vende", State: orchestrator.StateIdle},
		orchestrator.Summary{Name: "solto", Responsabilidade: "faz de tudo", State: orchestrator.StateIdle},
	)
	sn := f.snaps[chatPath]
	sn.Usage = orchestrator.UsageTotals{Input: 1200, CacheRead: 7000, CacheWrite: 500, Output: 12400,
		CostUSD: 0.0123, DurationMS: 88_000, Turns: 3, ContextUsed: 42_100, ContextWindow: 200_000}
	sn.Memory = orchestrator.MemoryInfo{
		Tools:             []string{"read_file", "bash", "write_file", "list_dir"},
		Workdir:           "/home/maria/projetos/exemplos/metro-app",
		InstructionsChars: 1234,
		Contexts:          []agentdef.InheritedContext{{Space: "metro", Chars: 412}},
	}
	f.snaps[chatPath] = sn
	return f
}

// sideModel opens the conversation with metro/atlas at w x h.
func sideModel(t *testing.T, f *fakeOrch, w, h int) tea.Model {
	t.Helper()
	m := sized(t, New(f, Options{Version: "v0.1.0", Clock: func() time.Time { return chatNow }}), w, h)
	m, cmd := typeLine(m, "/chat "+chatPath)
	m = runCmd(t, m, cmd)
	if mode(t, m) != modeChat || mm(t, m).chat != chatPath {
		t.Fatalf("conversation with %s not open", chatPath)
	}
	return m
}

// sideCol is the right column (the last 40 cells) of the conversation rows
// of a plain screen.
func sideCol(lines []string, g chatGeom) []string {
	var out []string
	for i := g.titleH; i < g.titleH+g.convH && i < len(lines); i++ {
		rs := []rune(lines[i])
		if len(rs) >= g.sideW {
			out = append(out, string(rs[len(rs)-g.sideW:]))
		}
	}
	return out
}

func matchRow(t *testing.T, rows []string, pattern string) {
	t.Helper()
	re := regexp.MustCompile(pattern)
	for _, r := range rows {
		if re.MatchString(r) {
			return
		}
	}
	t.Errorf("no row matches %q:\n%s", pattern, strings.Join(rows, "\n"))
}

func noRow(t *testing.T, rows []string, pattern string) {
	t.Helper()
	re := regexp.MustCompile(pattern)
	for _, r := range rows {
		if re.MatchString(r) {
			t.Errorf("row %q must not match %q", r, pattern)
		}
	}
}

func TestChatSide_ShownOnlyFrom110Columns(t *testing.T) {
	asciiRenderer(t)
	m := sideModel(t, sideFake("claude-code"), 109, 30)
	v := strings.Join(plainLines(m), "\n")
	if strings.Contains(v, "Contexto") || strings.Contains(v, "Custo da conversa") {
		t.Errorf("109 columns must not show the right column:\n%s", v)
	}
	if g := chatGeometry(109, 30); g.sideW != 0 || g.convW != 109 || g.cw != 106 {
		t.Errorf("109x30 geometry: %+v", g)
	}

	m = sideModel(t, sideFake("claude-code"), 110, 30)
	lines := plainLines(m)
	g := chatGeometry(110, 30)
	if g.sideW != 40 || g.convW != 69 || g.cw != 66 {
		t.Fatalf("110x30 geometry: %+v", g)
	}
	// Title bar and input box keep the full width.
	if !strings.HasPrefix(lines[0], "Veronica v0.1.0") || lipgloss.Width(lines[0]) != 110 || strings.HasSuffix(lines[0], " ") {
		t.Errorf("title bar: %q", lines[0])
	}
	if !strings.HasPrefix(lines[27], "┌──") || !strings.HasSuffix(lines[27], "┐") || strings.Contains(lines[27], "┐ ┌") {
		t.Errorf("input box must keep the full width: %q", lines[27])
	}
	// The conversation box: 69 cells, a gap, then the column.
	top := []rune(lines[1])
	if string(top[68]) != "┐" || top[69] != ' ' || string(top[70]) != "┌" || string(top[109]) != "┐" {
		t.Errorf("conversation top row: %q", lines[1])
	}
	if !strings.HasPrefix(string(top[70:]), "┌─ Contexto ") {
		t.Errorf("column top: %q", string(top[70:]))
	}
	bottom := []rune(lines[1+g.convH-1])
	if string(bottom[0]) != "└" || string(bottom[68]) != "┘" || string(bottom[70]) != "└" {
		t.Errorf("last conversation row: %q", lines[1+g.convH-1])
	}
}

func TestChatSide_ContextoFields(t *testing.T) {
	asciiRenderer(t)
	for _, tc := range []struct{ backend, model, modelWant, mode string }{
		{"claude-code", "", "padrão", "conta Claude"},
		{"api", "", "—", "API"},
		{"api", "claude-sonnet-4", "claude-sonnet-4", "API"},
	} {
		f := sideFake(tc.backend)
		sn := f.snaps[chatPath]
		sn.Model = tc.model
		f.snaps[chatPath] = sn
		m := sideModel(t, f, 160, 45)
		g := chatGeometry(160, 45)
		col := sideCol(plainLines(m), g)
		if !strings.HasPrefix(col[0], "┌─ Contexto ") {
			t.Fatalf("Contexto box top: %q", col[0])
		}
		ctx := col[1:8]
		matchRow(t, ctx, `^│ Espaço\s+: metro\s+│$`)
		matchRow(t, ctx, `^│ Resp\.\s+: coordena o projeto\s+│$`)
		matchRow(t, ctx, `^│ Caminho\s+: metro/atlas\s+│$`)
		matchRow(t, ctx, `^│ Modelo\s+: `+regexp.QuoteMeta(tc.modelWant)+`\s+│$`)
		matchRow(t, ctx, `^│ Modo\s+: `+tc.mode+`\s+│$`)
		matchRow(t, ctx, `^│ Pasta\s+: …\S*metro-app\s+│$`)
		matchRow(t, ctx, `^│ Agente ativo : atlas\s+│$`)
		// Colons in one column.
		c0 := cellOf(ctx[0], " : ")
		for _, r := range ctx {
			if cellOf(r, " : ") != c0 {
				t.Errorf("colon not aligned: %q", r)
			}
		}
		if !strings.HasPrefix(col[8], "└") {
			t.Errorf("Contexto must be 9 rows at 160x45: %q", col[8])
		}
	}
	// A loose agent without a space shows "—".
	mo := sideModel(t, sideFake("api"), 160, 45).(*model)
	mo.chat = "solto"
	mo.snap = orchestrator.Snapshot{Summary: orchestrator.Summary{Name: "solto", Path: "solto", Responsabilidade: "faz de tudo", Backend: "api"}}
	rows := mo.contextoRows(37, 7)
	plain := make([]string, len(rows))
	for i, r := range rows {
		plain[i] = ansiSeq.ReplaceAllString(r, "")
	}
	matchRow(t, plain, `^Espaço\s+: —`)
	matchRow(t, plain, `^Resp\.\s+: faz de tudo`)

	// The agent name is in the agent color.
	profileRenderer(t, termenv.TrueColor)
	m := sideModel(t, sideFake("claude-code"), 160, 45)
	want := mm(t, m).th.AgentColor(chatPath).Render("atlas")
	if !strings.Contains(m.View(), "Agente ativo") || !strings.Contains(m.View(), want) {
		t.Errorf("Agente ativo not in the agent color %q", want)
	}
}

func TestChatSide_MemoriaItemsAndRelatedAgents(t *testing.T) {
	asciiRenderer(t)
	f := sideFake("claude-code")
	sn := f.snaps[chatPath]
	sn.Memory.Contexts = append([]agentdef.InheritedContext{{Space: "raiz", Chars: 2500}}, sn.Memory.Contexts...)
	f.snaps[chatPath] = sn
	m := sideModel(t, f, 160, 45)
	g := chatGeometry(160, 45)
	col := sideCol(plainLines(m), g)
	if !strings.HasPrefix(col[g.ctxH], "┌─ Memória / contexto carregado ") {
		t.Fatalf("Memória box top: %q", col[g.ctxH])
	}
	mem := strings.Join(col[g.ctxH+1:g.ctxH+g.memH-1], "\n")
	for _, want := range []string{
		"│ ● Contexto do espaço raiz", "│   + 2.5k caracteres",
		"│ ● Contexto do espaço metro", "│   + 412 caracteres",
		"│ ● Instruções do agente", "│   + 1.2k caracteres",
		"│ ● Ferramentas", "│   + read_file, bash, write_file,", "│     list_dir",
		"│ ● Agentes relacionados", "nick", "(planejamento)", "coulson (execução)",
	} {
		if !strings.Contains(mem, want) {
			t.Errorf("Memória missing %q:\n%s", want, mem)
		}
	}
	// Outermost space first; the related agents are only those of metro.
	if strings.Index(mem, "espaço raiz") > strings.Index(mem, "espaço metro") {
		t.Error("contexts out of order")
	}
	for _, bad := range []string{"longe", "solto", "atlas ("} {
		if strings.Contains(mem, bad) {
			t.Errorf("Memória must not list %q:\n%s", bad, mem)
		}
	}
	// The related list wraps with a deeper indent.
	if !regexp.MustCompile(`(?m)^│     \S`).MatchString(mem) {
		t.Errorf("related agents not wrapped under the detail:\n%s", mem)
	}

	// No tools: "nenhuma"; more than 4 related agents: "+N".
	mo := mm(t, m)
	mo.snap.Memory.Tools = nil
	var sums []orchestrator.Summary
	for _, n := range []string{"a1", "a2", "a3", "a4", "a5", "a6"} {
		sums = append(sums, orchestrator.Summary{Name: n, Path: "metro/" + n, Space: "metro"})
	}
	mo.list = append(mo.list, sums...)
	plain := func(rows []string) string {
		return ansiSeq.ReplaceAllString(strings.Join(rows, "\n"), "")
	}
	all := plain(mo.memoriaRows(37, 40))
	if !strings.Contains(all, "+ nenhuma") {
		t.Errorf("no tools must say nenhuma:\n%s", all)
	}
	if !strings.Contains(all, "+4") {
		t.Errorf("8 related agents must show 4 and +4:\n%s", all)
	}
	// A loose agent has no related agents.
	mo.snap.Space = ""
	if s := plain(mo.memoriaRows(37, 40)); strings.Contains(s, "Agentes relacionados") {
		t.Errorf("loose agent with related agents:\n%s", s)
	}
	// Short: later items dropped whole, never half an item.
	mo.snap.Space = "metro"
	for n := 0; n <= 12; n++ {
		rows := mo.memoriaRows(37, n)
		if len(rows) > n {
			t.Errorf("n=%d: %d rows", n, len(rows))
		}
		if len(rows) > 0 && strings.Contains(plain(rows[len(rows)-1:]), "●") {
			t.Errorf("n=%d: the last row is not a detail row (half an item):\n%s", n, plain(rows))
		}
	}
	// The title is cut to "Memória" when narrow.
	if top := ansiSeq.ReplaceAllString(mo.sideMemoria(24, 6)[0], ""); !strings.Contains(top, "─ Memória ") || strings.Contains(top, "/") {
		t.Errorf("narrow Memória title: %q", top)
	}
}

func TestChatSide_CustoFormatsAndEquivLabelOnlyForClaudeCode(t *testing.T) {
	asciiRenderer(t)
	g := chatGeometry(160, 45)
	custo := func(m tea.Model) []string {
		col := sideCol(plainLines(m), g)
		start := g.ctxH + g.memH
		if !strings.HasPrefix(col[start], "┌─ Custo da conversa ") {
			t.Fatalf("Custo box top: %q", col[start])
		}
		return col[start+1 : start+g.costH-1]
	}
	c := custo(sideModel(t, sideFake("claude-code"), 160, 45))
	if len(c) != 5 {
		t.Errorf("Custo must have 5 inner rows: %d", len(c))
	}
	matchRow(t, c, `^│ Tokens de entrada  : 1\.7k\s+│$`)
	matchRow(t, c, `^│ Tokens de saída    : 12\.4k\s+│$`)
	matchRow(t, c, `^│ Custo \(equiv\. API\) : US\$0\.012\s+│$`)
	matchRow(t, c, `^│ Duração            : 1m28s\s+│$`)
	matchRow(t, c, `^│ Janela de contexto : 42\.1k/200k\s+│$`)
	noRow(t, c, `Custo estimado`)

	// API: no cost, no equiv label; tokens shown.
	c = custo(sideModel(t, sideFake("api"), 160, 45))
	matchRow(t, c, `^│ Custo estimado\s+: —\s+│$`)
	matchRow(t, c, `^│ Tokens de entrada\s+: 1\.7k\s+│$`)
	noRow(t, c, `equiv`)

	// claude-code with zero cost: "—"; unknown window used: only the size;
	// no duration: "—".
	f := sideFake("claude-code")
	sn := f.snaps[chatPath]
	sn.Usage.CostUSD, sn.Usage.ContextUsed, sn.Usage.DurationMS = 0, 0, 0
	f.snaps[chatPath] = sn
	c = custo(sideModel(t, f, 160, 45))
	matchRow(t, c, `^│ Custo estimado\s+: —\s+│$`)
	matchRow(t, c, `^│ Janela de contexto : 200k\s+│$`)
	matchRow(t, c, `^│ Duração\s+: —\s+│$`)
	noRow(t, c, `equiv`)
	sn.Usage.ContextWindow = 0
	sn.Usage.CostUSD = 2.5
	f.snaps[chatPath] = sn
	c = custo(sideModel(t, f, 160, 45))
	matchRow(t, c, `^│ Janela de contexto : —\s+│$`)
	matchRow(t, c, `^│ Custo \(equiv\. API\) : US\$2\.50\s+│$`)

	// The cost is green.
	profileRenderer(t, termenv.TrueColor)
	m := sideModel(t, sideFake("claude-code"), 160, 45)
	if want := mm(t, m).th.OK.Render("US$0.012"); !strings.Contains(m.View(), want) {
		t.Errorf("cost not in OK style %q", want)
	}
}

func TestChatSide_NoDataShowsPlaceholder(t *testing.T) {
	asciiRenderer(t)
	f := sideFake("claude-code")
	sn := f.snaps[chatPath]
	sn.Usage = orchestrator.UsageTotals{}
	f.snaps[chatPath] = sn
	m := sideModel(t, f, 160, 45)
	g := chatGeometry(160, 45)
	col := sideCol(plainLines(m), g)
	body := col[g.ctxH+g.memH+1 : g.ctxH+g.memH+g.costH-1]
	if !strings.HasPrefix(body[0], "│ sem dados ainda ") {
		t.Errorf("no usage: %q", body[0])
	}
	for _, r := range body[1:] {
		if strings.Trim(r, "│ ") != "" {
			t.Errorf("no usage must be one line only: %q", r)
		}
	}
	// Turns == 0 wins even with stray numbers.
	sn.Usage = orchestrator.UsageTotals{Output: 5}
	f.snaps[chatPath] = sn
	m = sideModel(t, f, 160, 45)
	if v := strings.Join(plainLines(m), "\n"); !strings.Contains(v, "sem dados ainda") || strings.Contains(v, "Tokens de saída") {
		t.Errorf("Turns == 0 must show the placeholder")
	}
}

func TestChatSide_FormatTokens(t *testing.T) {
	for n, want := range map[int]string{
		0: "0", 999: "999", 1000: "1.0k", 8700: "8.7k", 12400: "12.4k", 999_999: "1.0M",
		1_000_000: "1.0M", 1_250_000: "1.3M", -5: "0", 412: "412", 1234: "1.2k",
	} {
		if got := fmtTokens(n); got != want {
			t.Errorf("fmtTokens(%d) = %q, want %q", n, got, want)
		}
	}
	for n, want := range map[int]string{200_000: "200k", 128_000: "128k", 1_000_000: "1M", 32_768: "32.8k", 500: "500"} {
		if got := fmtWindow(n); got != want {
			t.Errorf("fmtWindow(%d) = %q, want %q", n, got, want)
		}
	}
	for v, want := range map[float64]string{0.0123: "US$0.012", 0.5: "US$0.500", 1: "US$1.00", 12.346: "US$12.35", 0.9996: "US$1.00"} {
		if got := fmtUSD(v); got != want {
			t.Errorf("fmtUSD(%v) = %q, want %q", v, got, want)
		}
	}
}

func TestChatSide_BoxesHideFromTheBottomWhenShort(t *testing.T) {
	for _, tc := range []struct{ h, ctx, mem, cost int }{
		// convH = h-5 from 12 rows (h-4 below: no title bar).
		{45, 9, 24, 7}, {33, 9, 12, 7}, {32, 8, 12, 7}, {31, 8, 11, 7}, {30, 7, 11, 7},
		{24, 7, 5, 7}, {23, 7, 4, 7}, {22, 7, 10, 0}, {16, 7, 4, 0}, {15, 10, 0, 0},
		{12, 7, 0, 0}, {11, 7, 0, 0}, {10, 0, 0, 0}, {5, 0, 0, 0},
	} {
		g := chatGeometry(120, tc.h)
		if g.ctxH != tc.ctx || g.memH != tc.mem || g.costH != tc.cost {
			t.Errorf("120x%d: ctx %d mem %d cost %d, want %d %d %d", tc.h, g.ctxH, g.memH, g.costH, tc.ctx, tc.mem, tc.cost)
		}
		if g.ctxH > 0 && g.ctxH+g.memH+g.costH != g.convH {
			t.Errorf("120x%d: boxes %d rows, convH %d", tc.h, g.ctxH+g.memH+g.costH, g.convH)
		}
		if (g.sideW > 0) != (g.ctxH > 0) {
			t.Errorf("120x%d: sideW %d with ctxH %d", tc.h, g.sideW, g.ctxH)
		}
	}
	asciiRenderer(t)
	m := sideModel(t, sideFake("claude-code"), 120, 22)
	v := strings.Join(plainLines(m), "\n")
	if !strings.Contains(v, "┌─ Contexto") || !strings.Contains(v, "┌─ Memória") || strings.Contains(v, "Custo da conversa") {
		t.Errorf("120x22: Custo must go first:\n%s", v)
	}
	m = sideModel(t, sideFake("claude-code"), 120, 15)
	v = strings.Join(plainLines(m), "\n")
	if !strings.Contains(v, "┌─ Contexto") || strings.Contains(v, "Memória") || !strings.Contains(v, "Resp.") {
		t.Errorf("120x15: only Contexto (with Resp.):\n%s", v)
	}
	m = sideModel(t, sideFake("claude-code"), 120, 10)
	if v = strings.Join(plainLines(m), "\n"); strings.Contains(v, "Contexto") {
		t.Errorf("120x10: the column must be dropped:\n%s", v)
	}
}

func TestChatSide_ExactSizeAndSanitized(t *testing.T) {
	hostile := "\x1b[31mX\x1b]8;;http://e\x07\u202e\r\x9b2J\x00"
	f := sideFake("claude-code")
	f.set(
		orchestrator.Summary{Name: "atlas" + hostile, Path: chatPath, Space: "metro", Responsabilidade: "r" + hostile, Backend: "claude-code", Model: "m" + hostile, State: orchestrator.StateWorking},
		orchestrator.Summary{Name: "nick" + hostile, Space: "metro", Responsabilidade: "p" + hostile},
		orchestrator.Summary{Name: "b", Space: "metro", Responsabilidade: strings.Repeat("longa ", 40) + hostile},
	)
	sn := f.snaps[chatPath]
	sn.Memory.Tools = []string{"ler" + hostile, strings.Repeat("x", 200), "bash"}
	sn.Memory.Workdir = "/tmp/" + hostile + strings.Repeat("/pasta", 30)
	sn.Memory.Contexts = []agentdef.InheritedContext{{Space: "metro" + hostile, Chars: 3}}
	f.snaps[chatPath] = sn
	sizes := [][2]int{{110, 24}, {110, 30}, {120, 30}, {127, 31}, {160, 45}, {300, 80}}
	for _, sz := range sizes {
		w, h := sz[0], sz[1]
		var ascii string
		for _, p := range []termenv.Profile{termenv.Ascii, termenv.TrueColor} {
			profileRenderer(t, p)
			m := sideModel(t, f, w, h)
			v := m.View()
			plain := ansiSeq.ReplaceAllString(v, "")
			if p == termenv.Ascii {
				ascii = v
			} else if plain != ascii {
				t.Errorf("%dx%d: TrueColor and Ascii differ:\n%s\n---\n%s", w, h, plain, ascii)
			}
			lines := strings.Split(plain, "\n")
			if len(lines) != h {
				t.Errorf("%dx%d %v: %d lines", w, h, p, len(lines))
			}
			for i, l := range lines {
				if lw := lipgloss.Width(l); lw != w {
					t.Errorf("%dx%d %v line %d: width %d: %q", w, h, p, i, lw, l)
				}
			}
			for _, r := range plain {
				if (r < 0x20 && r != '\n') || r == 0x7f || (r >= 0x80 && r <= 0x9f) || r == '\u202e' {
					t.Errorf("%dx%d %v: raw control %U on screen", w, h, p, r)
					break
				}
			}
			if !strings.Contains(plain, "Contexto") {
				t.Errorf("%dx%d: no column", w, h)
			}
		}
	}
	// Helpers are safe at any size.
	profileRenderer(t, termenv.Ascii)
	mo := mm(t, sideModel(t, f, 160, 45))
	for w := 0; w <= 45; w++ {
		for h := 0; h <= 12; h++ {
			for name, rows := range map[string][]string{
				"contexto": mo.sideContexto(w, h), "memoria": mo.sideMemoria(w, h), "custo": mo.sideCusto(w, h),
			} {
				if len(rows) != h {
					t.Errorf("%s %dx%d: %d rows", name, w, h, len(rows))
				}
				for _, r := range rows {
					if lipgloss.Width(r) != w {
						t.Errorf("%s %dx%d: width %d: %q", name, w, h, lipgloss.Width(r), r)
					}
				}
			}
		}
	}
	for _, g := range []chatGeom{chatGeometry(110, 8), chatGeometry(0, 0), chatGeometry(300, 80)} {
		if rows := mo.chatSide(g); len(rows) != g.convH*min(1, g.sideW) {
			t.Errorf("chatSide %+v: %d rows", g, len(rows))
		}
	}
}

func TestChatSide_SuggestMenuStillOverlaysTheConversation(t *testing.T) {
	asciiRenderer(t)
	m := sideModel(t, sideFake("claude-code"), 160, 45)
	m = typeText(m, "/")
	if !mm(t, m).menuOpen() {
		t.Fatal("menu not open")
	}
	lines := plainLines(m)
	g := chatGeometry(160, 45)
	r := rowWithText(lines, "── comandos")
	if r < g.titleH || r >= g.titleH+g.convH {
		t.Fatalf("menu not over the conversation (row %d)", r)
	}
	// The menu stays in the conversation's cells; the column is intact.
	for i := r; i < g.titleH+g.convH; i++ {
		if lipgloss.Width(lines[i]) != 160 {
			t.Errorf("row %d width %d", i, lipgloss.Width(lines[i]))
		}
		rs := []rune(lines[i])
		if rs[g.convW] != ' ' || (string(rs[g.convW+1]) != "│" && string(rs[g.convW+1]) != "└" && string(rs[g.convW+1]) != "┌") {
			t.Errorf("row %d: the column was covered: %q", i, lines[i])
		}
	}
	if !strings.Contains(strings.Join(lines, "\n"), "┌─ Custo da conversa") {
		t.Error("Custo box covered by the menu")
	}
	if c := cellOf(lines[r], "── comandos"); c < 0 || c > g.convW {
		t.Errorf("menu rule at cell %d", c)
	}
}

func TestChatSide_NoOrchestratorCallsInView(t *testing.T) {
	asciiRenderer(t)
	c := &countingOrch{fakeOrch: sideFake("claude-code")}
	m := sized(t, New(c, Options{Clock: func() time.Time { return chatNow }}), 160, 45)
	m, cmd := typeLine(m, "/chat "+chatPath)
	m = runCmd(t, m, cmd)
	if mode(t, m) != modeChat {
		t.Fatal("not in the conversation")
	}
	for _, sz := range [][2]int{{160, 45}, {110, 24}, {300, 80}, {120, 16}} {
		m = sized(t, m, sz[0], sz[1])
		before := c.calls
		v := m.View()
		_ = m.View()
		if c.calls != before {
			t.Errorf("%dx%d: View called the Orchestrator %d times", sz[0], sz[1], c.calls-before)
		}
		if !strings.Contains(v, "Contexto") {
			t.Errorf("%dx%d: no column", sz[0], sz[1])
		}
	}
}

func TestChatSide_AllThreeBoxesAt110x24And120x24(t *testing.T) {
	asciiRenderer(t)
	for _, w := range []int{110, 120} {
		g := chatGeometry(w, 24)
		if g.ctxH != 7 || g.memH != 5 || g.costH != 7 {
			t.Errorf("%dx24: ctx %d mem %d cost %d, want 7 5 7", w, g.ctxH, g.memH, g.costH)
		}
		col := sideCol(plainLines(sideModel(t, sideFake("claude-code"), w, 24)), g)
		for i, top := range map[int]string{0: "┌─ Contexto ", 7: "┌─ Memória / contexto carregado ", 12: "┌─ Custo da conversa "} {
			if !strings.HasPrefix(col[i], top) {
				t.Errorf("%dx24 row %d: %q, want %q", w, i, col[i], top)
			}
		}
		ctx := col[1:6]
		for _, f := range []string{"Caminho", "Modelo", "Modo", "Pasta", "Agente ativo"} {
			matchRow(t, ctx, `^│ `+f+`\s+: `)
		}
		noRow(t, ctx, `Espaço|Resp\.`)
		custo := col[13:18]
		for _, f := range []string{`Tokens de entrada`, `Tokens de saída`, `Custo \(equiv\. API\)`, `Duração`, `Janela de contexto`} {
			matchRow(t, custo, `^│ `+f+`\s+: \S`)
		}
	}
}

func TestChatSide_ContextoGrowsOnTallScreens(t *testing.T) {
	asciiRenderer(t)
	for _, tc := range []struct {
		h          int
		espaco, rs bool
	}{{45, true, true}, {32, true, false}, {30, false, false}} {
		g := chatGeometry(160, tc.h)
		col := sideCol(plainLines(sideModel(t, sideFake("claude-code"), 160, tc.h)), g)
		ctx := strings.Join(col[1:g.ctxH-1], "\n")
		if strings.Contains(ctx, "Espaço") != tc.espaco || strings.Contains(ctx, "Resp.") != tc.rs {
			t.Errorf("160x%d: Espaço %v Resp. %v, want %v %v:\n%s", tc.h,
				strings.Contains(ctx, "Espaço"), strings.Contains(ctx, "Resp."), tc.espaco, tc.rs, ctx)
		}
		if !strings.Contains(ctx, "Caminho") {
			t.Errorf("160x%d: Caminho must always stay", tc.h)
		}
	}
}

// shortCost is the cost row under the short label, padded to the label
// column.
var shortCost = regexp.MustCompile(`^Custo ≈\s+: `)

func TestChatSide_CostNeverWithoutEquivLabel(t *testing.T) {
	asciiRenderer(t)
	mo := mm(t, sideModel(t, sideFake("claude-code"), 160, 45))
	for cw := 0; cw <= 60; cw++ {
		for n := 0; n <= 6; n++ {
			for _, r := range mo.custoRows(cw, n) {
				r = ansiSeq.ReplaceAllString(r, "")
				if strings.Contains(r, "Custo estimado") {
					t.Errorf("cw=%d n=%d: claude-code cost under the plain label: %q", cw, n, r)
				}
				if strings.Contains(r, "Custo") && !strings.Contains(r, "Custo (equiv. API) :") && !shortCost.MatchString(r) {
					t.Errorf("cw=%d n=%d: cost label cut: %q", cw, n, r)
				}
				if strings.Contains(r, "US") && !strings.Contains(r, "Custo (equiv. API)") && !strings.Contains(r, "Custo ≈") {
					t.Errorf("cw=%d n=%d: cost without its qualifier: %q", cw, n, r)
				}
			}
		}
	}
	// The usual width keeps the full label; a narrow one the short one.
	if s := ansiSeq.ReplaceAllString(strings.Join(mo.custoRows(37, 5), "\n"), ""); !strings.Contains(s, "Custo (equiv. API) : US$0.012") {
		t.Errorf("37 cells:\n%s", s)
	}
	if s := ansiSeq.ReplaceAllString(strings.Join(mo.custoRows(20, 5), "\n"), ""); !strings.Contains(s, "Custo ≈") {
		t.Errorf("20 cells must use the short label:\n%s", s)
	}
}

// withAccount sets the account of atlas in f's snapshot.
func withAccount(f *fakeOrch, provider, label string) {
	sn := f.snaps[chatPath]
	sn.Provider, sn.Account = provider, label
	f.snaps[chatPath] = sn
}

func TestChatSide_ContextoModoShowsAccountLabel(t *testing.T) {
	asciiRenderer(t)
	for _, tc := range []struct{ backend, provider, label, want string }{
		{"claude-code", "claude", "Claude (conta)", "Claude \\(conta\\)"},
		{"api", "api", "Claude (chave de API)", "Claude \\(chave de API\\)"},
		{"claude-code", "pessoal", "Pessoal (conta)", "Pessoal \\(conta\\)"},
		{"claude-code", "longa", "Claude pessoal (conta)", "Claude pessoal \\(cont…"}, // clipped by the field width
		{"claude-code", "sumiu", "sumiu (conta desconhecida)", "sumiu \\(conta desconh…"},
	} {
		f := sideFake(tc.backend)
		withAccount(f, tc.provider, tc.label)
		m := sideModel(t, f, 160, 45)
		col := sideCol(plainLines(m), chatGeometry(160, 45))
		matchRow(t, col[1:8], `^│ Modo\s+: `+tc.want+`\s+│$`)
		if !strings.HasPrefix(col[8], "└") {
			t.Errorf("%s: Contexto must stay 9 rows at 160x45: %q", tc.provider, col[8])
		}
	}
}

func TestDetails_ShowsAccount(t *testing.T) {
	asciiRenderer(t)
	f := sideFake("claude-code")
	withAccount(f, "pessoal", "Claude pessoal (conta)")
	mo := mm(t, sized(t, New(f, Options{Clock: func() time.Time { return chatNow }}), 100, 30))
	mo.has = true
	mo.snap = f.snaps[chatPath]
	rows := make([]string, 0, 16)
	for _, r := range mo.detailView(60, -1) {
		rows = append(rows, ansiSeq.ReplaceAllString(r, ""))
	}
	modo, conta := -1, -1
	for i, r := range rows {
		if strings.HasPrefix(r, "Modo: ") {
			modo = i
		}
		if strings.HasPrefix(r, "Conta: Claude pessoal (conta)") {
			conta = i
		}
	}
	if modo < 0 || conta != modo+1 {
		t.Fatalf("Conta must follow Modo (modo=%d conta=%d):\n%s", modo, conta, strings.Join(rows, "\n"))
	}
	// Cut short, Conta goes with (just before) Modo, never before Estado.
	short := ansiSeq.ReplaceAllString(strings.Join(mo.detailView(60, 8), "\n"), "")
	if !strings.Contains(short, "Estado:") || !strings.Contains(short, "Caminho:") {
		t.Errorf("cut view lost essentials:\n%s", short)
	}
	// Without an account (summary from elsewhere) there is no row.
	mo.snap.Account = ""
	if v := ansiSeq.ReplaceAllString(strings.Join(mo.detailView(60, -1), "\n"), ""); strings.Contains(v, "Conta:") {
		t.Errorf("empty account must show no row:\n%s", v)
	}
}

func TestSummary_LabelIsSanitizedOnDisplay(t *testing.T) {
	hostile := "\x1b[31mX\x1b]8;;http://e\x07‮\r\x9b2J\x00" + strings.Repeat("longo", 20)
	f := sideFake("claude-code")
	withAccount(f, "pessoal", hostile)
	for _, p := range []termenv.Profile{termenv.Ascii, termenv.TrueColor} {
		profileRenderer(t, p)
		m := sideModel(t, f, 120, 30)
		plain := ansiSeq.ReplaceAllString(m.View(), "")
		for i, l := range strings.Split(plain, "\n") {
			if lw := lipgloss.Width(l); lw != 120 {
				t.Errorf("%v line %d: width %d", p, i, lw)
			}
		}
		for _, r := range plain {
			if (r < 0x20 && r != '\n') || r == 0x7f || (r >= 0x80 && r <= 0x9f) || r == '‮' {
				t.Errorf("%v: raw control %U on screen", p, r)
				break
			}
		}
		mo := mm(t, m)
		mo.has, mo.snap = true, f.snaps[chatPath]
		for _, r := range mo.detailView(60, -1) {
			if lw := lipgloss.Width(r); lw != 60 {
				t.Errorf("%v details row width %d: %q", p, lw, r)
			}
			if strings.ContainsAny(ansiSeq.ReplaceAllString(r, ""), "\x1b\x07\r\x00‮") {
				t.Errorf("%v details row has controls: %q", p, r)
			}
		}
	}
}
