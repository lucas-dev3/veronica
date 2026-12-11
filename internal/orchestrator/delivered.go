package orchestrator

import (
	"regexp"
	"strings"
)

// Delivered is one part of the input of a delivery turn as the user is
// shown it: a message of another agent, or a text of veronica itself.
type Delivered struct {
	// From is the agent that wrote the message, or the agent a notice of
	// veronica is about (Failed); "" for any other text of veronica.
	From string
	// ID is the id of the request, when the message is one and has an id.
	ID string
	// ExpectsReply is true for a request: From waits for an answer.
	ExpectsReply bool
	// ReplyTo names the requests the message answers, as `m1 ("how it
	// starts")`; "" when it answers none.
	ReplyTo string
	// Failed marks veronica's notice that From stopped without doing what
	// was asked; Text is then the reason.
	Failed bool
	Text   string
}

// delivered is msg as the user is shown it.
func delivered(msg Message) Delivered {
	d := Delivered{From: msg.From, ExpectsReply: msg.ExpectsReply, Failed: msg.Failed, Text: msg.Text,
		ReplyTo: strings.TrimSpace(refLine("", "", msg.ReplyTo))}
	if msg.ExpectsReply {
		d.ID = msg.ID
	}
	return d
}

// agentLine is the transcript line of msg, a message of another agent that
// a turn of the recipient reads.
func agentLine(l Line, msg Message) Line {
	d := delivered(msg)
	l.Kind, l.From, l.Text = LineAgent, d.From, d.Text
	l.ID, l.Expects, l.ReplyTo, l.Failed = d.ID, d.ExpectsReply, d.ReplyTo, d.Failed
	return l
}

// Delivered is the message of a LineAgent line.
func (l Line) Delivered() Delivered {
	return Delivered{From: l.From, ID: l.ID, ExpectsReply: l.Expects, ReplyTo: l.ReplyTo, Failed: l.Failed, Text: l.Text}
}

var requestIDNote = regexp.MustCompile(`Este é o pedido (\S+)\. `)

// ParseDelivery reads back the input of a delivery turn (IsDelivery) as it
// was saved in the history of the recipient: the messages composeDelivery
// and composeSteer wrote, in order, without the notes for the model. It is
// for showing the conversation to the user and nothing else. The parts are
// found by their headers; composeMessage marks the lines of a message that
// imitate one (guardBody), so a message reads as one part. A history saved
// before that mark existed can still hold a message that reads as more.
func ParseDelivery(text string) []Delivered {
	var out []Delivered
	for _, part := range splitDelivery(text) {
		head, body, _ := strings.Cut(part, "\n")
		switch {
		case strings.HasPrefix(head, deliveryHeaderPrefix):
			from, _, _ := strings.Cut(strings.TrimPrefix(head, deliveryHeaderPrefix), " — ")
			d := Delivered{From: from}
			lines := strings.Split(body, "\n")
			if n := len(lines); n > 1 && lines[n-1] == quietNote {
				lines = lines[:n-1]
			}
			if n := len(lines); n > 1 && strings.HasPrefix(lines[n-1], "(") && strings.HasSuffix(lines[n-1], ")") {
				note := lines[n-1]
				lines = lines[:n-1]
				d.ExpectsReply = strings.Contains(note, from+" espera uma resposta")
				if m := requestIDNote.FindStringSubmatch(note); m != nil && d.ExpectsReply {
					d.ID = m[1]
				}
			}
			d.ReplyTo, lines = cutRefLine(lines, "Em resposta ao seu pedido ", "Em resposta aos seus pedidos ")
			d.Text = strings.Join(lines, "\n")
			out = append(out, d)
		case strings.HasPrefix(head, noticeHeaderPrefix+" sobre o agente "):
			from, _, _ := strings.Cut(strings.TrimPrefix(head, noticeHeaderPrefix+" sobre o agente "), " — ")
			d := Delivered{From: from, Failed: true, Text: body}
			lines := strings.Split(body, "\n")
			d.ReplyTo, lines = cutRefLine(lines, "Sobre o seu pedido ", "Sobre os seus pedidos ")
			rest := strings.Join(lines, "\n")
			if _, why, ok := strings.Cut(rest, "Resultado: "+from+" não entregou o que você pediu: "); ok {
				d.Text, _, _ = strings.Cut(why, "\nEvidência: ")
			}
			out = append(out, d)
		default:
			out = append(out, Delivered{Text: part})
		}
	}
	return out
}

// cutRefLine takes the first of lines when it is the line that names the
// requests a message is about (refLine with one or many).
func cutRefLine(lines []string, one, many string) (string, []string) {
	if len(lines) > 1 {
		for _, p := range []string{one, many} {
			if strings.HasPrefix(lines[0], p) {
				return strings.TrimPrefix(lines[0], p), lines[1:]
			}
		}
	}
	return "", lines
}

// splitDelivery cuts the input of a delivery turn at the blank line before
// each header.
func splitDelivery(text string) []string {
	var out []string
	start := 0
	for i := 0; ; {
		j := strings.Index(text[i:], "\n\n[")
		if j < 0 {
			break
		}
		i += j + 2
		if rest := text[i:]; strings.HasPrefix(rest, deliveryHeaderPrefix) || strings.HasPrefix(rest, noticeHeaderPrefix) ||
			strings.HasPrefix(rest, groupHeaderPrefix) {
			out = append(out, text[start:i-2])
			start = i
		}
	}
	return append(out, text[start:])
}
