package tui

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/lucas-dev3/veronica/internal/orchestrator"
)

// The messages between agents in the conversation screen. They are part of
// the work behind the conversation, folded into one row (chatfold.go). Open,
// what another agent sent shows under the name of who sent it, and what the
// agent of the chat sent at its send_message call; both say what kind of
// message it is (a request, a notice, an answer) and show its whole text.

// quietTool is the tool an agent calls to end in silence a turn that read a
// notice with nothing new for the user.
const quietTool = "no_update"

// msgBlock is the block of d, a message delivered to the agent of the
// chat.
func msgBlock(key string, at time.Time, d orchestrator.Delivered) chatBlock {
	b := chatBlock{key: key, at: at, from: d.From, sys: d.From == "" || d.Failed}
	tag, text := "", d.Text
	switch {
	case d.From == "": // a text of veronica: its header says what it is
		head, body, _ := strings.Cut(d.Text, "\n")
		tag, text = strings.Trim(head, "[]"), body
	case d.Failed:
		tag = oneLine(d.From) + " parou sem entregar o que foi pedido"
		if d.ReplyTo != "" {
			tag += ": " + d.ReplyTo
		}
	case d.ReplyTo != "":
		tag = "resposta a " + d.ReplyTo
	case d.ExpectsReply && d.ID != "":
		tag = "pedido " + d.ID + " · espera resposta"
	case d.ExpectsReply:
		tag = "pedido · espera resposta"
	default:
		tag = "aviso · não pede resposta"
	}
	b.parts = append(b.parts, chatPart{kind: partMsgTag, text: oneLine(tag)})
	if strings.TrimSpace(text) != "" {
		b.parts = append(b.parts, chatPart{kind: partMsg, text: text})
	}
	return b
}

// deliveryBlocks are the blocks of text, the saved input of a delivery
// turn; key and at are those of the saved message.
func deliveryBlocks(key string, at time.Time, text string) []chatBlock {
	var out []chatBlock
	for i, d := range orchestrator.ParseDelivery(text) {
		out = append(out, msgBlock(fmt.Sprintf("%s.%d", key, i), at, d))
	}
	return out
}

// tagLine is the first row of a message of another agent in an open run: who
// sent it and what kind of message it is.
func (m *model) tagLine(p chatPart, cw int) styledLine {
	who := seg{"Veronica", m.th.Muted}
	if p.from != "" && !p.sys {
		who = seg{"◆ " + oneLine(p.from), m.th.AgentColor(p.from).Bold(true)}
	}
	who.text = clip(who.text, cw)
	l := styledLine{who}
	if room := cw - segsWidth(l) - 3; room > 0 {
		l = append(l, seg{" · ", m.th.Muted}, seg{clip(p.text, room), m.th.Info})
	}
	return l
}

// barred is text as Markdown behind a bar, in rows of up to cw cells.
func (m *model) barred(key, text string, cw int) []styledLine {
	var out []styledLine
	for _, l := range m.agentText(key, text, max(1, cw-2)) {
		out = append(out, append(styledLine{{"│ ", m.th.Muted}}, l...))
	}
	return out
}

// sentLines are the rows of a send_message call of the agent of the chat:
// to whom, what kind of message, and its text behind a bar. ok is false
// when input cannot be read (the call shows as any other tool call).
func (m *model) sentLines(key, input string, cw int) ([]styledLine, bool) {
	var in struct {
		To           json.RawMessage `json:"to"`
		Text         string          `json:"text"`
		ExpectsReply *bool           `json:"expectsReply"`
		ReplyTo      string          `json:"replyTo"`
	}
	if json.Unmarshal([]byte(input), &in) != nil || strings.TrimSpace(in.Text) == "" {
		return nil, false
	}
	sum, ok := agentToolSummary("send_message", input)
	if !ok {
		return nil, false
	}
	// The verb says what kind of message it is, so a long list of
	// recipients cuts the names and not the kind.
	to := strings.TrimPrefix(sum, "enviou uma mensagem a ")
	var head string
	switch reply := oneLine(strings.TrimSpace(in.ReplyTo)); {
	case reply != "":
		head = "respondeu ao pedido " + reply + " de " + to
	case in.ExpectsReply == nil || *in.ExpectsReply:
		head = "pediu (espera resposta) a " + to
	default:
		head = "avisou (não pede resposta) " + to
	}
	out := []styledLine{{{"→ ", m.th.Accent}, {clip(head, cw), m.th.Label}}}
	out = append(out, m.barred(key, in.Text, cw)...)
	return out, true
}
