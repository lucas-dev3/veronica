package tui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"regexp"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/lucas-dev3/veronica/internal/ask"
	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/orchestrator"
	"github.com/lucas-dev3/veronica/internal/skills"
)

// The conversation screen (modeChat) is full screen (Esc goes back): a
// title bar, the conversation box (with the right column of chatside.go
// beside it from chatSideMinW columns), the status row and the input box.

// partKind is the kind of a piece of a conversation block.
type partKind int

const (
	partText    partKind = iota // a text segment (Markdown for the agent)
	partTool                    // a tool call: name and input summary
	partToolErr                 // a failed tool result
	partInfo                    // a notice of the session (LineInfo)
	partErr                     // an error of the session (LineError)
	partAsk                     // a question to the user (ask.Text)
	partMsgTag                  // what kind of message of another agent this is (chatmsgs.go)
	partMsg                     // the text of a message of another agent
)

// chatPart is one piece of a block; text is raw (sanitized when laid out).
type chatPart struct {
	kind partKind
	name string // tool name (partTool)
	text string
	// from and sys are those of the message a partMsgTag opens, in a folded
	// run (chatfold.go).
	from string
	sys  bool
	// abs and at are the line a live part came from.
	abs uint64
	at  time.Time
	// when is when it happened, live or saved; zero when not known.
	when time.Time
	// result is what a finished call that changes a file returned (diff.go).
	result string
}

// chatBlock is one message of the conversation as shown: a user message,
// or a run of agent messages (its text, tool calls and failures). key is
// stable while the message is the same one, for the row cache.
type chatBlock struct {
	key string
	// abs is the absolute index of the first line of a live block (see
	// Snapshot.LinesTotal); it orders the live blocks across buffer drops.
	abs  uint64
	user bool
	// from is the agent that wrote the block, when it is a message another
	// agent sent to the agent of the chat; sys marks a text of veronica
	// itself (chatmsgs.go).
	from  string
	sys   bool
	at    time.Time
	parts []chatPart
	// fold marks a run of work behind the conversation, open when its
	// details show, now what the agent is doing in it; cont marks a block
	// that goes on with the message before it (chatfold.go).
	fold, open, cont bool
	now              string
	// team are the requests made to other agents in the run (team.go).
	team team
}

// sum is a hash of the block content, so a cached layout of a block that
// changed (a streaming reply) is rebuilt.
func (b chatBlock) sum() uint64 {
	h := fnv.New64a()
	fmt.Fprintf(h, "%s\x00%t\x00%t\x00%t\x00%t\x00%s\x00", b.from, b.sys, b.fold, b.open, b.cont, b.now)
	fmt.Fprintf(h, "%v\x00", b.team)
	for _, p := range b.parts {
		fmt.Fprintf(h, "%d\x00%s\x00%s\x00%d\x00", p.kind, p.name, p.result, len(p.text))
		h.Write([]byte(p.text))
	}
	return h.Sum64()
}

// historyBlocks turns saved messages into blocks: each user text message is
// one block; assistant messages and the tool results between them form one
// agent block. Successful tool results are not shown; messages left without
// anything to show are dropped. base is the index of msgs[0] in the history
// (for the keys).
func historyBlocks(msgs []llm.Message, base int) []chatBlock {
	var out []chatBlock
	names := map[string]string{} // tool use id -> name
	edits := map[string]int{}    // tool use id -> its part in cur
	var cur *chatBlock
	// quiet is set once the block said it has nothing for the user
	// (no_update, accepted): what the agent wrote after it is not shown,
	// as in the live chat.
	quiet := false
	flush := func() {
		if cur != nil && len(cur.parts) > 0 {
			out = append(out, *cur)
		}
		cur, quiet = nil, false
		clear(edits)
	}
	for i, msg := range msgs {
		user := msg.Role == "user"
		if user {
			hasText, delivery := false, false
			for _, b := range msg.Blocks {
				hasText = hasText || (b.ToolResult == nil && b.Text != "")
				delivery = delivery || (b.ToolResult == nil && orchestrator.IsDelivery(b.Text))
			}
			if delivery {
				// What other agents sent: one block each, under the name
				// of who sent it; the agent's answer is a new block.
				flush()
				for j, b := range msg.Blocks {
					if b.ToolResult == nil && orchestrator.IsDelivery(b.Text) {
						out = append(out, deliveryBlocks(fmt.Sprintf("h%d.%d", base+i, j), msg.At, b.Text)...)
					}
				}
				continue
			}
			user = hasText
		}
		if user || cur == nil {
			flush()
			cur = &chatBlock{key: fmt.Sprintf("h%d", base+i), user: user, at: msg.At}
		}
		if cur.at.IsZero() {
			cur.at = msg.At
		}
		for _, b := range msg.Blocks {
			switch {
			case b.ToolUse != nil:
				names[b.ToolUse.ID] = b.ToolUse.Name
				if b.ToolUse.Name == ask.ToolName {
					if qs, err := ask.Parse(b.ToolUse.Input); err == nil {
						cur.parts = append(cur.parts, chatPart{kind: partAsk, text: ask.Text(qs)})
						continue
					}
				}
				edits[b.ToolUse.ID] = len(cur.parts)
				cur.parts = append(cur.parts, chatPart{kind: partTool, name: b.ToolUse.Name, text: string(b.ToolUse.Input), when: msg.At})
			case b.ToolResult != nil:
				if names[b.ToolResult.ToolUseID] == quietTool && !b.ToolResult.IsError {
					quiet = true
				}
				if at, ok := edits[b.ToolResult.ToolUseID]; ok && !b.ToolResult.IsError && changesFile(cur.parts[at].name) {
					cur.parts[at].result = b.ToolResult.Content
				}
				if b.ToolResult.IsError {
					text := b.ToolResult.Content
					if n := names[b.ToolResult.ToolUseID]; n != "" {
						text = n + ": " + text
					}
					cur.parts = append(cur.parts, chatPart{kind: partToolErr, text: text})
				}
			case b.Text != "" && !(quiet && !user):
				cur.parts = append(cur.parts, chatPart{kind: partText, text: b.Text})
			}
		}
		if user {
			flush()
		}
	}
	flush()
	return out
}

// liveBlocks turns this session's lines into blocks: a LineUser line is a
// user block; the lines after it form one agent block. total is
// Snapshot.LinesTotal: blocks are keyed by the absolute index of their
// first line, so a block keeps its key (and cached layout) when the buffer
// drops older lines.
func liveBlocks(lines []orchestrator.Line, total uint64) []chatBlock {
	base := uint64(0)
	if total >= uint64(len(lines)) {
		base = total - uint64(len(lines))
	}
	var out []chatBlock
	var cur *chatBlock
	flush := func() {
		if cur != nil && len(cur.parts) > 0 {
			out = append(out, *cur)
		}
		cur = nil
	}
	for i, l := range lines {
		abs := base + uint64(i)
		if l.Kind == orchestrator.LineUser {
			flush()
			out = append(out, chatBlock{key: fmt.Sprintf("l%d", abs), abs: abs, user: true, at: l.At,
				parts: []chatPart{{kind: partText, text: l.Text}}})
			continue
		}
		if l.Kind == orchestrator.LineAgent {
			// A message from another agent is a block of its own; what
			// follows is a new block, the agent's answer.
			flush()
			out = append(out, msgBlock(fmt.Sprintf("l%d", abs), l.At, l.Delivered()))
			out[len(out)-1].abs = abs
			continue
		}
		had := 0
		if cur != nil {
			had = len(cur.parts)
		}
		if cur == nil {
			cur = &chatBlock{key: fmt.Sprintf("l%d", abs), abs: abs, at: l.At}
		}
		switch l.Kind {
		case orchestrator.LineText:
			if l.Text != "" {
				cur.parts = append(cur.parts, chatPart{kind: partText, text: l.Text})
			}
		case orchestrator.LineTool:
			name, input, _ := strings.Cut(l.Text, " ")
			cur.parts = append(cur.parts, chatPart{kind: partTool, name: name, text: input, result: l.Result})
		case orchestrator.LineToolErr:
			cur.parts = append(cur.parts, chatPart{kind: partToolErr, text: l.Text})
		case orchestrator.LineInfo:
			cur.parts = append(cur.parts, chatPart{kind: partInfo, text: l.Text})
		case orchestrator.LineError:
			cur.parts = append(cur.parts, chatPart{kind: partErr, text: l.Text})
		case orchestrator.LineAsk:
			cur.parts = append(cur.parts, chatPart{kind: partAsk, text: l.Text})
		}
		for i := had; i < len(cur.parts); i++ {
			cur.parts[i].abs, cur.parts[i].at, cur.parts[i].when = abs, l.At, l.At
		}
	}
	flush()
	return out
}

// --- geometry ---------------------------------------------------------------

// Sizes of the conversation screen.
const (
	chatMsgGap    = 2  // blank rows between messages
	chatListInd   = 2  // indent of the Markdown list items
	chatTitleMinH = 12 // below this the title bar is dropped
	chatBoxMinW   = 30 // below this the conversation has no borders
	chatInputBoxH = 8  // from this height (and chatBoxMinW) the input is boxed

	chatInputMaxRows = 8 // text rows the input grows to
	chatConvMinH     = 3 // rows the conversation keeps while the input grows
)

// chatGeom is the geometry of the conversation screen of w x h. Every
// height is >= 0 and they sum to h.
type chatGeom struct {
	w, h                   int
	titleH, convH, statusH int
	askH, inputH           int  // askH: the pending question, over the input
	boxed                  bool // the conversation has a border
	cw, vh                 int  // message area: width and visible rows
	// convW is the width of the conversation box; with the right column
	// (sideW > 0) it is followed by a gap of chatSideGap cells and the
	// column, whose boxes (Contexto, Memória, Custo, top to bottom) take
	// ctxH, memH and costH rows of the convH rows (0: hidden).
	convW, sideW      int
	ctxH, memH, costH int
}

func chatGeometry(w, h int) chatGeom { return chatGeometryRows(w, h, 1, 0) }

// chatInputBoxed reports whether the input has a border at w x h.
func chatInputBoxed(w, h int) bool { return h >= chatInputBoxH && w >= chatBoxMinW }

// chatInputTextW is the cells of one row of the typed text: the screen less
// the border, the "> " prompt and the cursor.
func chatInputTextW(w, h int) int {
	if chatInputBoxed(w, h) {
		w -= 4
	}
	return max(1, w-3)
}

// chatGeometryRows is chatGeometry with an input of rows rows of text and a
// pending question of ask rows.
func chatGeometryRows(w, h, rows, ask int) chatGeom {
	g := chatGeom{w: max(0, w), h: max(0, h)}
	if g.w == 0 || g.h == 0 {
		return g
	}
	g.inputH = 1
	if chatInputBoxed(g.w, g.h) {
		g.inputH = 3
	}
	if g.h >= g.inputH+1 {
		g.statusH = 1
	}
	if g.h >= chatTitleMinH {
		g.titleH = 1
	}
	extra := min(rows, chatInputMaxRows) - 1
	g.inputH += max(0, min(extra, g.h-g.inputH-g.statusH-g.titleH-chatConvMinH))
	// The question takes rows of the conversation; on a tiny screen it keeps
	// at least two of its own.
	room := max(0, g.h-g.inputH-g.statusH-g.titleH)
	g.askH = max(0, min(ask, room-chatConvMinH), min(ask, room, 2))
	g.convH = room - g.askH
	g.boxed = g.w >= chatBoxMinW && g.convH >= 3
	g.convW = g.w
	sideRows(&g)
	g.cw, g.vh = g.convW, g.convH
	if g.boxed {
		g.cw, g.vh = g.convW-3, g.convH-2
	}
	return g
}

// chatGeomNow is the geometry at the current screen size.
func (m *model) chatGeomNow() chatGeom {
	w, h := m.width, m.height
	if !m.sized {
		w, h = defaultWidth, defaultHeight
	}
	return m.chatGeomAt(w, h)
}

// chatGeomAt is the geometry at w x h with the text now typed.
func (m *model) chatGeomAt(w, h int) chatGeom {
	g := chatGeometryRows(w, h, len(m.layout(chatInputTextW(w, h))), len(m.askPanel(w, h)))
	if m.sideOff {
		hideSide(&g)
	}
	return g
}

// chatName is the agent's short name, sanitized.
func (m *model) chatName() string {
	name := m.snap.Name
	if name == "" || m.snap.Path != m.chat {
		name = shortName(m.chat)
	}
	return oneLine(name)
}

// --- rows -------------------------------------------------------------------

// chatRowEntry is the cached layout of one block.
type chatRowEntry struct {
	cw   int
	sum  uint64
	rows []string
}

// blockAt is block i of the conversation: the history blocks, then the
// live ones.
func (m *model) blockAt(i int) chatBlock {
	if i < len(m.histBlocks) {
		return m.histBlocks[i]
	}
	return m.liveBlocks[i-len(m.histBlocks)]
}

func (m *model) blockCount() int { return len(m.histBlocks) + len(m.liveBlocks) }

// blockRows is the layout of block i in rows of exactly cw cells, from the
// row cache when the block and the width are unchanged.
func (m *model) blockRows(i, cw int) []string {
	b := m.blockAt(i)
	b.open = b.fold && m.foldOpen(b.key)
	sum := b.sum()
	if e, ok := m.chatRows[b.key]; ok && e.cw == cw && e.sum == sum {
		return e.rows
	}
	m.chatBuilds++
	rows := m.layoutBlock(b, cw)
	if m.chatRows == nil {
		m.chatRows = map[string]*chatRowEntry{}
	}
	m.chatRows[b.key] = &chatRowEntry{cw: cw, sum: sum, rows: rows}
	return rows
}

// mdListMarker matches the marker of a rendered list item.
var mdListMarker = regexp.MustCompile(`^(• |\d+[.)] )$`)

// layoutBlock lays block b out in rows of cw cells: "[hh:mm] who", a blank
// row and the text at the left edge. A folded run has a layout of its own,
// and a block that goes on with a message has no header.
func (m *model) layoutBlock(b chatBlock, cw int) []string {
	if cw <= 0 {
		return nil
	}
	if b.fold {
		return m.layoutFold(b, cw)
	}
	var out []string
	if !b.cont {
		who := seg{"Você", m.th.You}
		if !b.user {
			who = seg{"◆ " + m.chatName(), m.th.AgentColor(m.chat).Bold(true)}
		}
		out = append(out, renderSegs([]seg{{"[" + m.stamp(b.at) + "]", m.th.Muted}, {" ", lipgloss.NewStyle()}, who}, cw),
			strings.Repeat(" ", cw))
	}
	for pi, p := range b.parts {
		for _, l := range m.partLines(b, pi, p, cw) {
			out = append(out, renderSegs(l, cw))
		}
	}
	return out
}

// stamp is the hour of a message.
func (m *model) stamp(at time.Time) string {
	if at.IsZero() {
		return "--:--"
	}
	return at.In(m.now().Location()).Format("15:04")
}

// partLines lays part pi of block b out in rows of up to cw cells.
func (m *model) partLines(b chatBlock, pi int, p chatPart, cw int) []styledLine {
	plain := lipgloss.NewStyle()
	var lines []styledLine
	switch {
	case p.kind == partText && b.user:
		// A "/skill" message shows as typed, the skill in blue.
		text, command := p.text, ""
		if name, rest, ok := skills.Typed(p.text); ok {
			text, command = rest, "/"+name
		}
		for i, src := range strings.Split(text, "\n") {
			src = mdSanitize(src)
			if i == 0 && command != "" {
				segs := []seg{{command, m.th.Info}}
				if src != "" {
					segs = append(segs, linkSegs(" "+src, plain)...)
				}
				for _, l := range mdLayout(nil, nil, segs, cw) {
					lines = append(lines, mdClamp(l, cw))
				}
				continue
			}
			if src == "" {
				lines = append(lines, styledLine{})
				continue
			}
			for _, l := range mdLayout(nil, nil, linkSegs(src, plain), cw) {
				lines = append(lines, mdClamp(l, cw))
			}
		}
	case p.kind == partText:
		lines = append(lines, m.agentText(b.key+":"+fmt.Sprint(pi), p.text, cw)...)
	case p.kind == partMsgTag:
		lines = append(lines, m.tagLine(p, cw))
	case p.kind == partMsg:
		lines = append(lines, m.barred(b.key+":"+fmt.Sprint(pi), p.text, cw)...)
	case p.kind == partTool:
		if p.name == "send_message" {
			if sent, ok := m.sentLines(b.key+":"+fmt.Sprint(pi), p.text, cw); ok {
				lines = append(lines, sent...)
				break
			}
		}
		if c, ok := readChange(p); ok {
			lines = append(lines, m.changeLines(c, cw)...)
			break
		}
		if s, ok := agentToolSummary(p.name, p.text); ok {
			lines = append(lines, styledLine{{"→ ", m.th.Accent}, {clip(s, cw), m.th.Label}})
			break
		}
		segs := []seg{{"→ ", m.th.Accent}, {clip(p.name, cw), m.th.Label}}
		if s := clip(compactJSON(p.text), cw); s != "" {
			segs = append(segs, seg{" " + s, m.th.Muted})
		}
		lines = append(lines, styledLine(segs))
	case p.kind == partToolErr:
		lines = append(lines, styledLine{{"✗ falha: " + clip(p.text, cw), m.th.Err}})
	case p.kind == partInfo:
		lines = append(lines, styledLine{{"· " + clip(p.text, cw), m.th.Muted}})
	case p.kind == partAsk:
		for _, src := range strings.Split(p.text, "\n") {
			style := m.th.Muted
			if strings.HasPrefix(src, "? ") {
				style = m.th.Warn
			}
			if src == "" {
				lines = append(lines, styledLine{})
				continue
			}
			// The options keep their indent under the question.
			src = mdSanitize(src)
			text := strings.TrimLeft(src, " ")
			ind := mdSpaces(len(src)-len(text), plain)
			for _, l := range mdLayout(ind, ind, []seg{{text, style}}, cw) {
				lines = append(lines, mdClamp(l, cw))
			}
		}
	case p.kind == partErr:
		// Wrapped, not cut: what to do about it is usually at the end.
		for _, l := range mdLayout(nil, nil, []seg{{"✗ " + mdSanitize(clip(p.text, 8*cw)), m.th.Err}}, cw) {
			lines = append(lines, mdClamp(l, cw))
		}
	}
	return lines
}

// compactJSON is s without the spaces between JSON tokens when s is a
// (not too long) JSON value; otherwise s as is.
// spaceSummary words a space tool call: verb plus the space, or a generic
// object when the model sent no path.
func spaceSummary(verb, generic, path string) string {
	if path == "" {
		return verb + " " + generic
	}
	return verb + " o espaço " + oneLine(path)
}

// agentToolSummary is the line the chat shows for a call of an agent tool
// (send_message, list_agents, create_agent, update_agent, delete_agent and the space tools) in place of its
// name and JSON input; ok is false for any other tool. The names in it come
// from the model, so they go through oneLine.
func agentToolSummary(name, input string) (string, bool) {
	var in struct {
		To    json.RawMessage `json:"to"` // a name, or the list of send_message
		Name  string          `json:"name"`
		Agent string          `json:"agent"`
		File  string          `json:"file"`
		Space string          `json:"space"`
		Path  string          `json:"path"`
	}
	_ = json.Unmarshal([]byte(input), &in)
	var tos []string
	var to string
	if json.Unmarshal(in.To, &to) == nil {
		tos = []string{to}
	} else {
		_ = json.Unmarshal(in.To, &tos)
	}
	for i := range tos {
		tos[i] = oneLine(tos[i])
	}
	to = strings.Join(tos, ", ")
	if n := len(tos); n > 1 {
		to = strings.Join(tos[:n-1], ", ") + " e " + tos[n-1]
	}
	switch name {
	case skills.ToolName:
		switch {
		case in.Name == "":
			return "carregou uma skill", true
		case in.File != "":
			return "leu " + oneLine(in.File) + " da skill " + oneLine(in.Name), true
		}
		return "carregou a skill " + oneLine(in.Name), true
	case "send_message":
		if to == "" {
			return "enviou uma mensagem a outro agente", true
		}
		return "enviou uma mensagem a " + to, true
	case "list_agents":
		return "consultou a lista de agentes", true
	case "no_update":
		return "nada de novo para você: terminou sem responder", true
	case "create_agent":
		if in.Name == "" {
			return "criou um agente", true
		}
		return "criou o agente " + oneLine(in.Name), true
	case "update_agent":
		if in.Agent == "" {
			return "atualizou um agente", true
		}
		return "atualizou o agente " + oneLine(in.Agent), true
	case "delete_agent":
		if in.Agent == "" {
			return "apagou um agente", true
		}
		return "apagou o agente " + oneLine(in.Agent), true
	case "list_models":
		return "consultou a lista de modelos", true
	case "list_spaces":
		return "consultou a lista de espaços", true
	case "create_space":
		return spaceSummary("criou", "um espaço", in.Path), true
	case "update_space":
		return spaceSummary("atualizou", "um espaço", in.Space), true
	case "delete_space":
		return spaceSummary("apagou", "um espaço", in.Space), true
	case "move_space":
		if in.Space == "" {
			return "moveu um espaço", true
		}
		if to == "" {
			return "moveu o espaço " + oneLine(in.Space) + " para a raiz", true
		}
		return "moveu o espaço " + oneLine(in.Space) + " para " + to, true
	}
	return "", false
}

func compactJSON(s string) string {
	if len(s) > 8<<10 || !json.Valid([]byte(s)) {
		return s
	}
	var b bytes.Buffer
	if json.Compact(&b, []byte(s)) != nil {
		return s
	}
	return b.String()
}

// agentText is an agent text rendered as Markdown in w cells, its list
// items indented by chatListInd cells.
func (m *model) agentText(key, text string, w int) []styledLine {
	mw := max(1, w-chatListInd)
	src := m.md.get(key, mw, m.th, text)
	out := make([]styledLine, 0, len(src))
	ind := seg{strings.Repeat(" ", chatListInd), lipgloss.NewStyle()}
	inList := false
	for _, l := range src {
		switch {
		case len(l) == 0:
			// A blank line keeps the list state.
		case mdListMarker.MatchString(l[0].text) || (len(l) > 1 && strings.TrimLeft(l[0].text, " ") == "" && mdListMarker.MatchString(l[1].text)):
			inList = true
		case inList && strings.HasPrefix(l[0].text, " "):
			// The continuation of a list item.
		default:
			inList = false
		}
		if inList && len(l) > 0 {
			l = append(styledLine{ind}, l...) // a new slice: the cached line stays as is
		}
		out = append(out, l)
	}
	return out
}

// chatTail is at least need of the newest rows of the conversation in cw
// cells, oldest first, with chatMsgGap blank rows between blocks (all of them
// when there are fewer). It builds only the blocks it needs.
func (m *model) chatTail(cw, need int) []string {
	var chunks [][]string
	got := 0
	n := m.blockCount()
	blank := strings.Repeat(" ", max(0, cw))
	for i := n - 1; i >= 0 && got < need; i-- {
		if i < n-1 {
			for range m.gapBefore(i + 1) {
				chunks = append(chunks, []string{blank})
				got++
			}
		}
		r := m.blockRows(i, cw)
		chunks = append(chunks, r)
		got += len(r)
	}
	out := make([]string, 0, got)
	for i := len(chunks) - 1; i >= 0; i-- {
		out = append(out, chunks[i]...)
	}
	return out
}

// --- scroll -----------------------------------------------------------------

// clampChat keeps chatOff between 0 and the rows above the last page.
func (m *model) clampChat() {
	g := m.chatGeomNow()
	if m.chatOff <= 0 || g.vh <= 0 || g.cw <= 0 {
		m.chatOff = max(0, m.chatOff)
		if m.chatOff == 0 {
			m.chatNew = 0
		}
		return
	}
	if total := len(m.chatTail(g.cw, m.chatOff+g.vh)); total < m.chatOff+g.vh {
		m.chatOff = max(0, total-g.vh)
	}
	if m.chatOff == 0 {
		m.chatNew = 0
	}
}

// scrollChat moves the conversation by d rows (positive: up, to older
// rows). Leaving the end starts counting the rows that arrive.
func (m *model) scrollChat(d int) {
	was := m.chatOff
	m.chatOff += d
	m.clampChat()
	if was == 0 && m.chatOff > 0 {
		m.chatNew = 0
		m.markLive()
	}
}

// chatEnd goes back to the end of the conversation (following it).
func (m *model) chatEnd() { m.chatOff, m.chatNew = 0, 0 }

// markLive records the newest live block and its rows, so the rows that
// arrive while scrolled up can be counted.
func (m *model) markLive() {
	g := m.chatGeomNow()
	m.chatLiveW, m.chatLastAbs, m.chatLastRows = g.cw, -1, 0
	m.chatMarkTotal = m.liveTotal()
	if n := m.blockCount(); n > len(m.histBlocks) {
		m.chatLastAbs = int64(m.blockAt(n - 1).abs)
		m.chatLastRows = len(m.blockRows(n-1, g.cw))
	}
}

// followNew keeps the rows in view when new live rows arrived while the
// user is scrolled up, counting them for the "↓ N novas" hint. The marked
// block is the one holding the last line seen by markLive (absolute line
// chatMarkTotal-1): it counts the rows it grew by, and the blocks after it
// count whole (each with the blank rows before it). Blocks that dropped off the front
// of the buffer do not count, and only the blocks from the marked one on
// are looked at.
func (m *model) followNew() {
	if m.chatOff <= 0 {
		return
	}
	g := m.chatGeomNow()
	if g.cw == m.chatLiveW {
		d := 0
		for i := m.blockCount() - 1; i >= len(m.histBlocks); i-- {
			b := m.blockAt(i)
			r := len(m.blockRows(i, g.cw))
			if m.chatMarkTotal > 0 && b.abs <= m.chatMarkTotal-1 {
				d += m.markedGrowth(b, r)
				break
			}
			d += r + m.gapBefore(i)
		}
		m.chatOff += d
		m.chatNew += d
	}
	m.markLive()
	m.clampChat()
}

// liveTotal is the absolute count of live lines as liveBlocks numbers
// them: Snapshot.LinesTotal, but never less than the lines held.
func (m *model) liveTotal() uint64 {
	return max(m.snap.LinesTotal, uint64(len(m.snap.Lines)))
}

// markedGrowth is how many rows the marked block b (now r rows) grew by
// since markLive. While its first line is the same, that is r minus the
// rows it had then. When the buffer dropped lines from its front (a block
// bigger than the buffer), it is r minus the rows of its lines that were
// there at the mark, laid out now.
func (m *model) markedGrowth(b chatBlock, r int) int {
	if int64(b.abs) == m.chatLastAbs {
		return max(0, r-m.chatLastRows)
	}
	lines := m.snap.Lines
	base := m.liveTotal() - uint64(len(lines))
	if m.chatMarkTotal <= base {
		return r
	}
	k := int(min(uint64(len(lines)), m.chatMarkTotal-base))
	old := foldBlocks(liveBlocks(lines[:k], m.chatMarkTotal), true)
	if len(old) == 0 || old[len(old)-1].abs != b.abs {
		return r
	}
	prev := old[len(old)-1]
	prev.open = prev.fold && m.foldOpen(prev.key)
	prev.key += "~mark" // its own Markdown cache entries
	return max(0, r-len(m.layoutBlock(prev, m.chatGeomNow().cw)))
}

// jumpAgent scrolls so the start of the next (d > 0) or previous (d < 0)
// agent message is the first visible row.
func (m *model) jumpAgent(d int) {
	g := m.chatGeomNow()
	if g.vh <= 0 || g.cw <= 0 {
		return
	}
	m.clampChat()
	top := m.chatOff + g.vh // rows from the first visible row to the end
	n := m.blockCount()
	below, best := 0, -1
	for i := n - 1; i >= 0; i-- {
		below += len(m.blockRows(i, g.cw))
		if i < n-1 {
			below += m.gapBefore(i + 1)
		}
		if b := m.blockAt(i); b.user || b.fold {
			continue
		}
		if d > 0 {
			if below >= top {
				break
			}
			best = below
		} else if below > top {
			best = below
			break
		}
	}
	if best < 0 && d > 0 && m.chatOff == 0 {
		// Following the end with nothing below: Tab goes to the start of
		// the newest agent message.
		below = 0
		for i := n - 1; i >= 0; i-- {
			below += len(m.blockRows(i, g.cw))
			if i < n-1 {
				below += m.gapBefore(i + 1)
			}
			if b := m.blockAt(i); !b.user && !b.fold {
				best = below
				break
			}
		}
	}
	if best < 0 {
		return
	}
	m.scrollChat(best - g.vh - m.chatOff)
}

// chatScrollKey handles the scroll and jump keys of the conversation,
// reporting whether k was one of them.
func (m *model) chatScrollKey(k tea.KeyType) bool {
	page := max(1, m.chatGeomNow().vh-1)
	switch k {
	case tea.KeyPgUp:
		m.scrollChat(page)
	case tea.KeyPgDown:
		m.scrollChat(-page)
	case tea.KeyHome:
		m.scrollChat(1 << 30)
	case tea.KeyEnd:
		m.chatEnd()
	case tea.KeyTab, tea.KeyShiftTab:
		if len(m.input) == 0 {
			d := 1
			if k == tea.KeyShiftTab {
				d = -1
			}
			m.jumpAgent(d)
		}
	default:
		return false
	}
	return true
}

// --- view -------------------------------------------------------------------

// chatScreen is the conversation screen of w x h: exactly h lines of
// exactly w cells.
func (m *model) chatScreen(w, h int) string {
	g := m.chatGeomAt(w, h)
	out := make([]string, 0, h)
	if g.titleH > 0 {
		out = append(out, m.chatTitleBar(w))
	}
	if g.convH > 0 {
		// The slash menu covers the conversation box only; the right
		// column stays in view.
		left := m.withSuggest(m.chatBox(g), g.convW)
		if g.sideW > 0 {
			gap := strings.Repeat(" ", chatSideGap)
			for i, r := range m.chatSide(g) {
				left[i] += gap + r
			}
		}
		out = append(out, left...)
	}
	if g.statusH > 0 {
		out = append(out, m.statusLine(w))
	}
	out = append(out, m.askPanel(w, g.askH)...)
	out = append(out, m.chatInput(w, h, g.inputH)...)
	return strings.Join(padLines(out, w, h), "\n")
}

// chatTitleBar is "Veronica v<versão>  │  Conversa com <nome> ───… <estado>":
// when short, the rule goes first, then the state, then the version, then
// the title is cut.
func (m *model) chatTitleBar(w int) string {
	ver := ""
	if m.versionLabel() != "" {
		ver = " " + clip(m.versionLabel(), w)
	}
	conv := "Conversa com " + clip(m.chatName(), w)
	sep := "  │  "
	base := []seg{{"Veronica", m.th.Title}}
	if lipgloss.Width("Veronica"+ver+sep+conv) <= w {
		base = append(base, seg{ver, m.th.Muted})
	}
	base = append(base, seg{sep, m.th.Muted}, seg{conv, m.th.Bold})
	state := seg{stateSymbol(m.snap.Shown()) + " " + oneLine(string(m.snap.Shown())), m.th.State(m.snap.Shown())}
	if left := w - segsWidth(base) - 2 - lipgloss.Width(state.text); left >= 2 && m.snap.State != "" {
		base = append(base, seg{" " + strings.Repeat("─", left) + " ", m.th.Muted}, state)
	} else if left := w - segsWidth(base) - 1; left > 0 {
		base = append(base, seg{" " + strings.Repeat("─", left), m.th.Muted})
	}
	return renderSegs(base, w)
}

// chatBox is the conversation area of g: the box "Chat com <nome>" with the
// visible rows (or the rows alone when too small for a border).
func (m *model) chatBox(g chatGeom) []string {
	body := m.chatBody(g)
	if !g.boxed {
		return padLines(body, g.convW, g.convH)
	}
	titles := [2]string{"Chat com " + m.chatName(), ""}
	if m.hasFolds() {
		titles[1] = titles[0] // when the key does not fit
		if m.foldsOpen {
			titles[0] += " · Ctrl+O recolhe os detalhes"
		} else {
			titles[0] += " · Ctrl+O abre os detalhes"
		}
	}
	return m.th.boxFocus(titles, body, g.convW, g.convH, true)
}

// chatBody is the visible rows of the conversation in g.cw cells: the
// window chatOff rows above the end, or the first rows when everything
// fits; "↓ N novas" on the last one when new rows arrived while scrolled
// up.
func (m *model) chatBody(g chatGeom) []string {
	if g.vh <= 0 || g.cw <= 0 {
		return nil
	}
	if m.blockCount() == 0 {
		return []string{m.th.Muted.Render(fit("nenhuma mensagem ainda; digite para conversar", g.cw))}
	}
	rows := m.chatTail(g.cw, m.chatOff+g.vh)
	off := min(max(0, m.chatOff), max(0, len(rows)-g.vh))
	end := len(rows) - off
	first := max(0, end-g.vh)
	win := m.markSelection(append([]string(nil), rows[first:end]...), first, len(rows))
	if off > 0 && m.chatNew > 0 {
		hint := fmt.Sprintf(" ↓ %d novas ", m.chatNew) // a cell before the border
		if hw := lipgloss.Width(hint); hw < g.cw {
			for len(win) < g.vh {
				win = append(win, fit("", g.cw))
			}
			last := len(win) - 1
			win[last] = cutStyled(win[last], g.cw-hw) + m.th.Accent.Render(hint)
		}
	}
	return win
}

// chatChips are the key chips of the input box, left to right.
var chatChips = [][2]string{{"TAB", "Navegar"}, {"ENTER", "Enviar"}, {"Esc", "Sair"}}

// chatChipSets are the chips tried, widest first, when room is short.
var chatChipSets = [][][2]string{chatChips, chatChips[1:], chatChips[1:2]}

// chatInput is the input of the conversation on a w x screenH screen, in h
// rows: boxed with an accent border when the screen allows. One row of text
// keeps the key chips; more rows take the whole width.
func (m *model) chatInput(w, screenH, h int) []string {
	if h <= 0 || w <= 0 {
		return nil
	}
	boxed := chatInputBoxed(w, screenH) && h >= 3
	rows := m.layout(chatInputTextW(w, screenH))
	inner, n := w, h
	if boxed {
		inner, n = w-4, h-2
	}
	var body []string
	if len(rows) == 1 {
		body = []string{m.chatInputRow(inner)}
	} else {
		body = m.chatInputText(rows, inner, n)
	}
	if !boxed {
		return body
	}
	b := m.th.Accent
	out := []string{b.Render("┌" + strings.Repeat("─", w-2) + "┐")}
	for _, row := range body {
		out = append(out, b.Render("│")+" "+row+" "+b.Render("│"))
	}
	return append(out, b.Render("└"+strings.Repeat("─", w-2)+"┘"))
}

// chatInputText is the n rows of a text of several, in w cells each: the
// window that holds the cursor's row.
func (m *model) chatInputText(rows []rowSpan, w, n int) []string {
	cur := m.cursor()
	at := rowAt(rows, cur)
	off := max(0, min(at-n+1, len(rows)-n))
	var out []string
	for i := off; i < len(rows) && i < off+n; i++ {
		r := rows[i]
		above, below := i == off && off > 0, i == off+n-1 && off+n < len(rows)
		prompt := "  "
		switch {
		case above && below:
			prompt = "↕ "
		case above:
			prompt = "↑ "
		case below:
			prompt = "↓ "
		case i == 0:
			prompt = "> "
		}
		var text string
		if i == at {
			c := min(max(cur, r.start), r.end)
			text = renderInput(oneLine(string(m.input[r.start:c])), oneLine(string(m.input[c:r.end])), w-2, m.caretGlyph())
		} else {
			text = fit(oneLine(string(m.input[r.start:r.end])), w-2)
		}
		out = append(out, renderSegs([]seg{{prompt, m.th.Accent.Bold(true)}, {text, lipgloss.NewStyle()}}, w))
	}
	return out
}

// chatInputRow is "> " and the input (or the placeholder) with the chips
// on the right, in exactly w cells.
func (m *model) chatInputRow(w int) string {
	if w <= 0 {
		return ""
	}
	prompt := seg{"> ", m.th.Accent.Bold(true)}
	room := w - 2
	left, right := m.inputParts()
	need := 0
	if len(m.input) > 0 {
		need = min(lipgloss.Width(left)+1+lipgloss.Width(right), room+1)
	} else {
		need = 1 + lipgloss.Width(m.placeholder())
	}
	// The chips that fit beside what the input needs: TAB goes first,
	// then Esc; ENTER, the key a user needs, last.
	var chips []seg
	for _, set := range chatChipSets {
		chips = chips[:0]
		for i, c := range set {
			if i > 0 {
				chips = append(chips, seg{"  ", lipgloss.NewStyle()})
			}
			chips = append(chips, seg{" " + c[0] + " ", m.th.Key}, seg{" " + c[1], m.th.Muted})
		}
		if need+2+segsWidth(chips) <= room {
			break
		}
		chips = chips[:0]
	}
	textW := max(0, room-segsWidth(chips))
	if len(chips) > 0 {
		textW -= 2
	}
	var text []seg
	if len(m.input) > 0 {
		text = []seg{{renderInput(left, right, textW, m.caretGlyph()), lipgloss.NewStyle()}}
	} else if textW > 0 {
		text = []seg{{m.caretGlyph(), lipgloss.NewStyle()}, {fit(m.placeholder(), textW-1), m.th.Muted}}
	}
	segs := append([]seg{prompt}, text...)
	if len(chips) > 0 {
		segs = append(segs, seg{strings.Repeat(" ", max(0, w-segsWidth(segs)-segsWidth(chips))), lipgloss.NewStyle()})
		segs = append(segs, chips...)
	}
	return renderSegs(segs, w)
}

// placeholder is the text of the empty input.
func (m *model) placeholder() string {
	if p, _ := m.pendingAsk(); p != nil {
		return "escolha uma opção ou escreva a resposta…"
	}
	return "Digite sua mensagem para " + m.chatName() + "…"
}
