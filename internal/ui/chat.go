package ui

import (
	"context"
	"errors"
	"strings"

	"github.com/lucas-dev3/veronica/internal/claudecode"
	"github.com/lucas-dev3/veronica/internal/llm/anthropic"
)

// DescribeRunError is the user-facing text of a failed turn, in Portuguese,
// with advice for the known failures (e.g. /clear when a claude session
// cannot be resumed). It is sanitized; it may span two lines.
func DescribeRunError(err error, interrupted bool) string {
	switch {
	case interrupted && (errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)):
		return "(interrompido)"
	case errors.Is(err, anthropic.ErrStreamTruncated):
		return "(a resposta foi cortada no meio e nada foi salvo para ela; tente de novo)"
	case errors.Is(err, claudecode.ErrResumeFailed):
		return safeText("(a sessão do Claude Code não pôde ser retomada; abra a conversa e use /clear)")
	case errors.Is(err, claudecode.ErrUnexpectedTools):
		return safeText("(o claude expõe ferramentas que não são da Veronica; atualize a Veronica ou use o modo api)\n  motivo: " + oneLine(err.Error()))
	default:
		return "erro: " + safeText(oneLine(err.Error()))
	}
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
