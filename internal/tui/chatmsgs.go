package tui

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/lucas-dev3/veronica/internal/orchestrator"
)

// The messages between agents in the conversation screen. What another
// agent sent to the agent of the chat is a block of its own, under the name
// of who sent it; what the agent of the chat sent shows inside its own
// block, at the send_message call. Both say what kind of message it is (a
// request, a notice, an answer) and show its text, cut at a few rows.

// quietTool is the tool an agent calls to end in silence a turn that read a
// notice with nothing new for the user.
const quietTool = "no_update"

const (
	maxMsgRows  = 12 // rows of a received message shown in the chat
	maxSentRows = 8  // rows of a sent message shown in the chat
)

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

// clipRows is lines cut at limit rows, with a row that says how many are
// left out.
func (m *model) clipRows(lines []styledLine, limit int) []styledLine {
	if len(lines) <= limit {
		return lines
	}
	more := len(lines) - limit
	return append(lines[:limit:limit], styledLine{{fmt.Sprintf("… mais %d %s (a mensagem inteira está em /logs)", more, pluralRows(more)), m.th.Muted}})
}

func pluralRows(n int) string {
	if n == 1 {
		return "linha"
	}
	return "linhas"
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
	bar := seg{"│ ", m.th.Muted}
	for _, l := range m.clipRows(m.agentText(key, in.Text, max(1, cw-2)), maxSentRows) {
		out = append(out, append(styledLine{bar}, l...))
	}
	return out, true
}
