package claudecode

import (
	"bufio"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/lucas-dev3/veronica/internal/llm"
)

func readEvents(t *testing.T, name string) []event {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 16<<20)
	var evs []event
	for n := 1; sc.Scan(); n++ {
		ev, err := parseEvent(sc.Bytes())
		if err != nil {
			t.Fatalf("%s:%d: %v", name, n, err)
		}
		if ev.Type == "" {
			t.Fatalf("%s:%d: no type", name, n)
		}
		evs = append(evs, ev)
	}
	return evs
}

// assemble feeds events (up to the first result) to an assembler.
func assemble(t *testing.T, evs []event) ([]llm.Message, []string, event) {
	t.Helper()
	var msgs []llm.Message
	var text []string
	a := newAssembler(func(m llm.Message) error { msgs = append(msgs, m); return nil }, func(s string) { text = append(text, s) })
	for _, ev := range evs {
		if ev.Type == "result" {
			if err := a.finish(); err != nil {
				t.Fatal(err)
			}
			return msgs, text, ev
		}
		if err := a.feed(ev); err != nil {
			t.Fatal(err)
		}
	}
	t.Fatal("no result event")
	return nil, nil, event{}
}

func TestEvents_ParsesRecordedFixtures(t *testing.T) {
	files, _ := filepath.Glob("testdata/*.jsonl")
	n := 0
	for _, f := range files {
		base := filepath.Base(f)
		if strings.HasPrefix(base, "mcp_requests_") || strings.HasPrefix(base, "mcp_server_") {
			continue // MCP server logs, not claude output
		}
		readEvents(t, base)
		n++
	}
	if n < 20 {
		t.Fatalf("only %d stream fixtures parsed", n)
	}

	t.Run("init", func(t *testing.T) {
		ev := readEvents(t, "tool_turn.jsonl")[0]
		in, err := ev.init()
		if err != nil {
			t.Fatal(err)
		}
		if ev.SessionID != "<SESSION_ID_1>" || !reflect.DeepEqual(in.Tools, []string{"mcp__veronica__echo", "mcp__veronica__sleep"}) ||
			len(in.MCPServers) != 1 || in.MCPServers[0].Name != "veronica" || in.MCPServers[0].Status != "connected" {
			t.Fatalf("init = %+v %+v", ev, in)
		}
	})

	t.Run("tool turn", func(t *testing.T) {
		msgs, text, res := assemble(t, readEvents(t, "tool_turn.jsonl"))
		want := []llm.Message{
			// The transcript uses veronica's tool names, as in the api backend.
			{Role: "assistant", StopReason: "tool_use", Blocks: []llm.Block{{ToolUse: &llm.ToolUse{ID: "toolu_000000000000000000000013", Name: "echo", Input: []byte(`{"text":"oi"}`)}}}},
			{Role: "user", Blocks: []llm.Block{{ToolResult: &llm.ToolResult{ToolUseID: "toolu_000000000000000000000013", Content: "oi"}}}},
			{Role: "assistant", StopReason: "end_turn", Blocks: []llm.Block{{Text: "pronto"}}},
		}
		if !reflect.DeepEqual(msgs, want) {
			t.Fatalf("messages =\n%+v\nwant\n%+v", dump(msgs), dump(want))
		}
		if !reflect.DeepEqual(text, []string{"pronto"}) {
			t.Fatalf("text = %q", text)
		}
		r, _ := res.result()
		if res.Subtype != "success" || r.IsError {
			t.Fatalf("result = %+v", r)
		}
	})

	t.Run("parallel tools, results out of order", func(t *testing.T) {
		msgs, text, _ := assemble(t, readEvents(t, "tool_errors_soft_and_rpc_parallel.jsonl"))
		if len(msgs) != 3 || len(msgs[0].ToolUses()) != 3 {
			t.Fatalf("messages = %v", dump(msgs))
		}
		var got []llm.ToolResult
		for _, b := range msgs[1].Blocks {
			got = append(got, *b.ToolResult)
		}
		want := []llm.ToolResult{
			{ToolUseID: "toolu_000000000000000000000010", Content: "oi"},
			{ToolUseID: "toolu_000000000000000000000011", Content: "denied: not allowed by policy", IsError: true},
			{ToolUseID: "toolu_000000000000000000000012", Content: "boom", IsError: true},
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("results = %+v", got)
		}
		if strings.Join(text, "") != msgs[2].Blocks[0].Text {
			t.Fatalf("deltas %q != assistant text %q", strings.Join(text, ""), msgs[2].Blocks[0].Text)
		}
	})

	t.Run("interrupt", func(t *testing.T) {
		msgs, _, res := assemble(t, readEvents(t, "interrupt_during_tool_then_reuse.jsonl"))
		r, _ := res.result()
		if !r.IsError || r.TerminalReason != "aborted_tools" {
			t.Fatalf("result = %+v", r)
		}
		if len(msgs) != 2 || msgs[1].Blocks[0].ToolResult == nil || !msgs[1].Blocks[0].ToolResult.IsError {
			t.Fatalf("messages = %v", dump(msgs))
		}
	})

	t.Run("cut before result", func(t *testing.T) {
		var msgs []llm.Message
		a := newAssembler(func(m llm.Message) error { msgs = append(msgs, m); return nil }, nil)
		for _, ev := range readEvents(t, "cancel_sigkill_pgroup_during_tool.jsonl") {
			a.feed(ev)
		}
		a.finish()
		if len(msgs) != 2 || msgs[1].Blocks[0].ToolResult.Content != llm.CancelledResult {
			t.Fatalf("messages = %v", dump(msgs))
		}
	})

	t.Run("resume missing", func(t *testing.T) {
		ev := readEvents(t, "resume_missing.jsonl")[0]
		r, err := ev.result()
		if err != nil || ev.Type != "result" || !r.IsError || r.NumTurns != 0 || !isResumeFailure(r) {
			t.Fatalf("result = %+v (%v)", r, err)
		}
		if r2, _ := readEvents(t, "resume_invalid_id.jsonl")[0].result(); !isResumeFailure(r2) {
			t.Fatalf("invalid id not a resume failure: %+v", r2)
		}
	})

	t.Run("control responses", func(t *testing.T) {
		evs := readEvents(t, "control_initialize_and_mcp_status.jsonl")
		c, err := evs[1].control()
		if err != nil || c.RequestID != "st1" || c.Subtype != "success" {
			t.Fatalf("control = %+v (%v)", c, err)
		}
		def := testDef("echo", "sleep")
		if err := checkMCPStatus(c, def); err != nil {
			t.Fatal(err)
		}
		for name, wantOK := range map[string]bool{"control_pre_turn_tools_empty.jsonl": true, "control_pre_turn_tools_default.jsonl": false} {
			for _, ev := range readEvents(t, name) {
				c, _ := ev.control()
				if c.RequestID != "b" { // get_context_usage
					continue
				}
				if err := checkContextUsage(c, def); (err == nil) != wantOK {
					t.Fatalf("%s: check = %v, want ok=%v", name, err, wantOK)
				}
			}
		}
	})

	t.Run("not JSON", func(t *testing.T) {
		if _, err := parseEvent([]byte("Error: something")); err == nil {
			t.Fatal("accepted non-JSON")
		}
	})
}

func dump(msgs []llm.Message) string {
	var b strings.Builder
	for _, m := range msgs {
		b.WriteString(m.Role + "[" + m.StopReason + "]:")
		for _, bl := range m.Blocks {
			switch {
			case bl.ToolUse != nil:
				b.WriteString(" use(" + bl.ToolUse.ID + " " + bl.ToolUse.Name + " " + string(bl.ToolUse.Input) + ")")
			case bl.ToolResult != nil:
				b.WriteString(" result(" + bl.ToolResult.ToolUseID + " " + bl.ToolResult.Content + ")")
			default:
				b.WriteString(" text(" + bl.Text + ")")
			}
		}
		b.WriteString("\n")
	}
	return b.String()
}
