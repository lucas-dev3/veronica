package ui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/lucas-dev3/veronica/internal/claudecode"
	"github.com/lucas-dev3/veronica/internal/llm/anthropic"
)

func TestDescribeRunError_IsExportedForOtherScreens(t *testing.T) {
	cases := []struct {
		err         error
		interrupted bool
		want        string
	}{
		{fmt.Errorf("x: %w", claudecode.ErrResumeFailed), false, "/clear"},
		{anthropic.ErrStreamTruncated, false, "a resposta foi cortada no meio"},
		{fmt.Errorf("%w: init lists \"Bash\"", claudecode.ErrUnexpectedTools), false, "motivo:"},
		{context.Canceled, true, "(interrompido)"},
		{errors.New("falhou\n\x1b[2J"), false, `erro: falhou \x1b[2J`},
	}
	for _, c := range cases {
		if got := DescribeRunError(c.err, c.interrupted); !strings.Contains(got, c.want) {
			t.Errorf("DescribeRunError(%v, %v) = %q, want it to contain %q", c.err, c.interrupted, got, c.want)
		}
	}
}
