// Package ask is a multiple choice question an agent asks the user: its
// shape (the one of Claude Code's question tool), its limits and the texts
// that show it and answer it.
package ask

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// ToolName is the tool an agent asks with.
const ToolName = "ask_user"

const (
	maxQuestions, minOptions, maxOptions = 4, 2, 4

	maxQuestionRunes, maxHeaderRunes, maxLabelRunes, maxDescriptionRunes = 500, 30, 100, 300
)

// Option is one choice of a question.
type Option struct {
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

// Question is one question with its choices.
type Question struct {
	Question    string   `json:"question"`
	Header      string   `json:"header,omitempty"`
	Options     []Option `json:"options"`
	MultiSelect bool     `json:"multiSelect,omitempty"`
}

// Pending is the questions of an agent that waits for the user.
type Pending struct {
	Questions []Question `json:"questions"`
	// Waiting are the agents that wait for the result of the task.
	Waiting []string  `json:"waiting,omitempty"`
	At      time.Time `json:"at"`
}

// Answer is the user's choice for one question: indexes into its options
// and, or, a free text.
type Answer struct {
	Picked []int
	Other  string
}

// Parse reads the tool input {"questions":[...]} and validates it.
func Parse(input json.RawMessage) ([]Question, error) {
	var in struct {
		Questions []Question `json:"questions"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return nil, fmt.Errorf("entrada JSON inválida: %w", err)
	}
	return Validate(in.Questions)
}

// Validate returns a copy of qs with every text trimmed and on one line, or
// why it cannot be asked.
func Validate(qs []Question) ([]Question, error) {
	if len(qs) < 1 || len(qs) > maxQuestions {
		return nil, fmt.Errorf("envie de 1 a %d perguntas", maxQuestions)
	}
	out := make([]Question, len(qs))
	for i, q := range qs {
		fail := func(why string) ([]Question, error) {
			return nil, fmt.Errorf("pergunta %d: %s", i+1, why)
		}
		q.Question, q.Header = oneLine(q.Question), oneLine(q.Header)
		switch {
		case q.Question == "":
			return fail("o texto está vazio")
		case long(q.Question, maxQuestionRunes):
			return fail(fmt.Sprintf("o texto passa de %d caracteres", maxQuestionRunes))
		case long(q.Header, maxHeaderRunes):
			return fail(fmt.Sprintf("o header passa de %d caracteres", maxHeaderRunes))
		case len(q.Options) < minOptions || len(q.Options) > maxOptions:
			return fail(fmt.Sprintf("dê de %d a %d opções", minOptions, maxOptions))
		}
		opts := make([]Option, len(q.Options))
		seen := map[string]bool{}
		for j, o := range q.Options {
			o.Label, o.Description = oneLine(o.Label), oneLine(o.Description)
			var err error
			switch {
			case o.Label == "":
				err = errors.New("há uma opção sem label")
			case seen[o.Label]:
				err = errors.New("há opções com o mesmo label")
			case long(o.Label, maxLabelRunes):
				err = fmt.Errorf("um label passa de %d caracteres", maxLabelRunes)
			case long(o.Description, maxDescriptionRunes):
				err = fmt.Errorf("uma description passa de %d caracteres", maxDescriptionRunes)
			}
			if err != nil {
				return fail(err.Error())
			}
			seen[o.Label] = true
			opts[j] = o
		}
		q.Options = opts
		out[i] = q
	}
	return out, nil
}

// Text is the questions as shown in a transcript.
func Text(qs []Question) string {
	var b strings.Builder
	for i, q := range qs {
		if i > 0 {
			b.WriteString("\n\n")
		}
		b.WriteString("? " + q.Question)
		for j, o := range q.Options {
			fmt.Fprintf(&b, "\n  %d. %s", j+1, o.Label)
			if o.Description != "" {
				b.WriteString(" — " + o.Description)
			}
		}
	}
	return b.String()
}

// Format is the message that answers qs: each question and what was chosen.
func Format(qs []Question, answers []Answer) string {
	parts := make([]string, 0, len(qs))
	for i, q := range qs {
		var a Answer
		if i < len(answers) {
			a = answers[i]
		}
		var picked []string
		for _, p := range a.Picked {
			if p >= 0 && p < len(q.Options) {
				picked = append(picked, q.Options[p].Label)
			}
		}
		if a.Other != "" {
			picked = append(picked, a.Other)
		}
		parts = append(parts, q.Question+"\n→ "+strings.Join(picked, ", "))
	}
	return strings.Join(parts, "\n\n")
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

func long(s string, n int) bool { return utf8.RuneCountInString(s) > n }
