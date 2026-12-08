package session

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/lucas-dev3/veronica/internal/llm"
)

func sample() []llm.Message {
	return []llm.Message{
		{Role: "user", Blocks: []llm.Block{{Text: "hi"}}},
		{Role: "assistant", Blocks: []llm.Block{
			{Text: "running"},
			{ToolUse: &llm.ToolUse{ID: "t1", Name: "bash", Input: json.RawMessage(`{"cmd":"ls","n":1}`)}},
		}},
		{Role: "user", Blocks: []llm.Block{
			{ToolResult: &llm.ToolResult{ToolUseID: "t1", Content: "out", IsError: true}},
		}},
	}
}

func TestAppendLoadRoundTrip(t *testing.T) {
	s := Store{Dir: filepath.Join(t.TempDir(), "sessions")}
	want := sample()
	for _, m := range want {
		if err := s.Append("bot", m); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.Load("bot")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(want) {
		t.Fatalf("len = %d", len(got))
	}
	for i := range want {
		if got[i].Role != want[i].Role || len(got[i].Blocks) != len(want[i].Blocks) {
			t.Fatalf("msg %d mismatch: %+v", i, got[i])
		}
	}
	var a, b any
	json.Unmarshal(want[1].Blocks[1].ToolUse.Input, &a)
	json.Unmarshal(got[1].Blocks[1].ToolUse.Input, &b)
	if !reflect.DeepEqual(a, b) {
		t.Fatalf("input %v != %v", a, b)
	}
	if !reflect.DeepEqual(got[2].Blocks[0].ToolResult, want[2].Blocks[0].ToolResult) {
		t.Fatalf("tool result mismatch")
	}
	fi, _ := os.Stat(filepath.Join(s.Dir, "bot.jsonl"))
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", fi.Mode())
	}
}

func TestLoad_NoFileIsEmpty(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	got, err := s.Load("none")
	if err != nil || len(got) != 0 {
		t.Fatalf("got %v, %v", got, err)
	}
}

func TestLoad_IgnoresTruncatedLastLine(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	for _, m := range sample()[:2] {
		if err := s.Append("bot", m); err != nil {
			t.Fatal(err)
		}
	}
	f, _ := os.OpenFile(filepath.Join(s.Dir, "bot.jsonl"), os.O_APPEND|os.O_WRONLY, 0o600)
	f.WriteString(`{"Role":"user","Blo`)
	f.Close()
	got, err := s.Load("bot")
	if err != nil || len(got) != 2 {
		t.Fatalf("got %d, %v", len(got), err)
	}
}

func TestLoad_CorruptMiddleLineIsError(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	good, _ := json.Marshal(sample()[0])
	data := string(good) + "\n{not json\n" + string(good) + "\n"
	os.WriteFile(filepath.Join(s.Dir, "bot.jsonl"), []byte(data), 0o600)
	_, err := s.Load("bot")
	if err == nil || !strings.Contains(err.Error(), "line 2") {
		t.Fatalf("err = %v", err)
	}
}

func TestLoad_CorruptTerminatedLastLineIsError(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	good, _ := json.Marshal(sample()[0])
	os.WriteFile(filepath.Join(s.Dir, "bot.jsonl"), []byte(string(good)+"\n{bad\n"), 0o600)
	if _, err := s.Load("bot"); err == nil {
		t.Fatal("want error")
	}
}

func TestLoad_LargeMessage(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	big := strings.Repeat("x", 1<<20)
	if err := s.Append("bot", llm.Message{Role: "user", Blocks: []llm.Block{{Text: big}}}); err != nil {
		t.Fatal(err)
	}
	s.Append("bot", sample()[0])
	got, err := s.Load("bot")
	if err != nil || len(got) != 2 || got[0].Blocks[0].Text != big {
		t.Fatalf("err=%v len=%d", err, len(got))
	}
}

func TestAppend_Concurrent(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := s.Append("bot", sample()[1]); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	got, err := s.Load("bot")
	if err != nil || len(got) != 50 {
		t.Fatalf("err=%v len=%d", err, len(got))
	}
}

func TestReset_RemovesFileAndMissingIsOK(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	if err := s.Reset("bot"); err != nil {
		t.Fatal(err)
	}
	s.Append("bot", sample()[0])
	if err := s.Reset("bot"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(s.Dir, "bot.jsonl")); !os.IsNotExist(err) {
		t.Fatalf("file still there: %v", err)
	}
}

func TestInvalidAgentName(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	if err := s.Append("../x", sample()[0]); err == nil {
		t.Fatal("Append: want error")
	}
	if _, err := s.Load("../x"); err == nil {
		t.Fatal("Load: want error")
	}
	if err := s.Reset("../x"); err == nil {
		t.Fatal("Reset: want error")
	}
}

func appendRaw(t *testing.T, s Store, agent, data string) {
	t.Helper()
	f, err := os.OpenFile(filepath.Join(s.Dir, agent+".jsonl"), os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(data); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestAppend_RepairsPartialTail(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	msgs := sample()
	if err := s.Append("bot", msgs[0]); err != nil {
		t.Fatal(err)
	}
	appendRaw(t, s, "bot", `{"Role":"user","Blo`)
	if err := s.Append("bot", msgs[1]); err != nil {
		t.Fatal(err)
	}
	if err := s.Append("bot", msgs[2]); err != nil {
		t.Fatal(err)
	}
	got, err := s.Load("bot")
	if err != nil || len(got) != 3 {
		t.Fatalf("err=%v len=%d", err, len(got))
	}
	if got[1].Role != "assistant" || got[2].Role != "user" {
		t.Fatalf("order wrong: %+v", got)
	}
}

func TestAppend_PartialTailOnlyLine(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	if err := os.WriteFile(filepath.Join(s.Dir, "bot.jsonl"), []byte(`{"Role":"us`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.Append("bot", sample()[0]); err != nil {
		t.Fatal(err)
	}
	got, err := s.Load("bot")
	if err != nil || len(got) != 1 {
		t.Fatalf("err=%v len=%d", err, len(got))
	}
}

func TestAppend_KeepsCompleteTailWithoutNewline(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	msgs := sample()
	if err := s.Append("bot", msgs[0]); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(msgs[1])
	if err != nil {
		t.Fatal(err)
	}
	appendRaw(t, s, "bot", string(b))
	if err := s.Append("bot", msgs[2]); err != nil {
		t.Fatal(err)
	}
	got, err := s.Load("bot")
	if err != nil || len(got) != 3 {
		t.Fatalf("err=%v len=%d", err, len(got))
	}
	if got[0].Role != "user" || got[1].Role != "assistant" || got[2].Role != "user" {
		t.Fatalf("order wrong: %+v", got)
	}
}

func TestStore_FlatPathsUnchanged(t *testing.T) {
	s := Store{Dir: filepath.Join(t.TempDir(), "sessions")}
	if err := s.Append("bot", sample()[0]); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveMarker("bot", Marker{Backend: "claude-code"}); err != nil {
		t.Fatal(err)
	}
	unlock, err := s.Lock("bot")
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	ents, err := os.ReadDir(s.Dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range ents {
		names = append(names, e.Name())
	}
	want := []string{"bot.claude.json", "bot.jsonl", "bot.lock"}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("files = %v, want %v", names, want)
	}
}

func TestStore_NestedPathCreatesDirsAndIsolatesSameShortName(t *testing.T) {
	s := Store{Dir: filepath.Join(t.TempDir(), "sessions")}
	if err := s.Append("a/x", sample()[0]); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveMarker("a/x", Marker{Backend: "claude-code", ClaudeSessionID: "s-a"}); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"a/x.jsonl", "a/x.claude.json"} {
		if _, err := os.Stat(filepath.Join(s.Dir, filepath.FromSlash(p))); err != nil {
			t.Fatalf("%s: %v", p, err)
		}
	}
	if fi, err := os.Stat(filepath.Join(s.Dir, "a")); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("space dir: %v %v", fi, err)
	}
	// b/x shares the short name but nothing else
	if got, err := s.Load("b/x"); err != nil || len(got) != 0 {
		t.Fatalf("b/x history = %v, %v", got, err)
	}
	if m, err := s.LoadMarker("b/x"); err != nil || m.Backend != "api" {
		t.Fatalf("b/x marker = %+v, %v", m, err)
	}
	if got, err := s.Load("x"); err != nil || len(got) != 0 {
		t.Fatalf("x history = %v, %v", got, err)
	}
	unlockA, err := s.Lock("a/x")
	if err != nil {
		t.Fatal(err)
	}
	defer unlockA()
	unlockB, err := s.Lock("b/x")
	if err != nil {
		t.Fatalf("b/x locked by a/x: %v", err)
	}
	defer unlockB()
	if _, err := s.Lock("a/x"); !errors.Is(err, ErrLocked) {
		t.Fatalf("second a/x lock err = %v", err)
	}
	if err := s.Reset("b/x"); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Load("a/x"); err != nil || len(got) != 1 {
		t.Fatalf("a/x history after b/x reset = %v, %v", got, err)
	}
}

func TestStore_RejectsTraversalInPath(t *testing.T) {
	root := t.TempDir()
	s := Store{Dir: filepath.Join(root, "sessions")}
	bad := []string{"", "../x", "a/../x", "a/../../x", "/x", "a//x", "a/", "a\\x", "a\x00x",
		"a/b/c/d/e/f", ".", "a/.", "A/x"}
	for _, p := range bad {
		if err := s.Append(p, sample()[0]); err == nil {
			t.Errorf("Append(%q) accepted", p)
		}
		if _, err := s.Load(p); err == nil {
			t.Errorf("Load(%q) accepted", p)
		}
		if err := s.Reset(p); err == nil {
			t.Errorf("Reset(%q) accepted", p)
		}
		if _, err := s.Lock(p); err == nil {
			t.Errorf("Lock(%q) accepted", p)
		}
		if _, err := s.LoadMarker(p); err == nil {
			t.Errorf("LoadMarker(%q) accepted", p)
		}
		if err := s.SaveMarker(p, Marker{Backend: "api"}); err == nil {
			t.Errorf("SaveMarker(%q) accepted", p)
		}
		if err := s.Move(p, "ok"); err == nil {
			t.Errorf("Move(%q, ok) accepted", p)
		}
		if err := s.Move("ok", p); err == nil {
			t.Errorf("Move(ok, %q) accepted", p)
		}
		if err := s.MoveTree(p, "ok"); err == nil {
			t.Errorf("MoveTree(%q, ok) accepted", p)
		}
		if err := s.MoveTree("ok", p); err == nil {
			t.Errorf("MoveTree(ok, %q) accepted", p)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "x.jsonl")); err == nil {
		t.Fatal("file escaped Dir")
	}
	// a symlinked space directory under Dir is refused
	outside := filepath.Join(root, "outside")
	if err := os.MkdirAll(outside, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(s.Dir, "evil")); err != nil {
		t.Fatal(err)
	}
	if err := s.Append("evil/x", sample()[0]); err == nil {
		t.Error("Append through symlinked space accepted")
	}
	if _, err := s.Lock("evil/x"); err == nil {
		t.Error("Lock through symlinked space accepted")
	}
	if err := s.SaveMarker("evil/x", Marker{Backend: "api"}); err == nil {
		t.Error("SaveMarker through symlinked space accepted")
	}
	if _, err := s.Load("evil/x"); err == nil {
		t.Error("Load through symlinked space accepted")
	}
	if ents, _ := os.ReadDir(outside); len(ents) != 0 {
		t.Fatalf("files written outside Dir: %v", ents)
	}
}

func TestSession_LoadsOldHistoryAndNewHistoryMixed(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	lines := strings.Join([]string{
		`{"Role":"user","Blocks":[{"Text":"old"}]}`,
		`{"Role":"assistant","Blocks":[{"Text":"old reply"}],"stop_reason":"end_turn"}`,
		`{"Role":"user","Blocks":[{"Text":"new"}],"at":"2026-11-29T10:00:00Z"}`,
		`{"Role":"assistant","Blocks":[{"Text":"new reply"}],"at":"2026-11-29T10:00:01Z","usage":{"input_tokens":12,"output_tokens":3,"cost_usd":0.01}}`,
		`{"Role":"user","Blocks":[{"Text":"extra"}],"future_field":{"a":1}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(s.Dir, "bot.jsonl"), []byte(lines), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := s.Load("bot")
	if err != nil || len(got) != 5 {
		t.Fatalf("got %d, %v", len(got), err)
	}
	if !got[0].At.IsZero() || got[0].Usage != nil || got[1].StopReason != "end_turn" {
		t.Fatalf("old lines changed: %+v %+v", got[0], got[1])
	}
	if got[2].At.IsZero() || got[2].Usage != nil {
		t.Fatalf("new user line: %+v", got[2])
	}
	if got[3].Usage == nil || got[3].Usage.InputTokens != 12 || got[3].Usage.CostUSD != 0.01 || got[3].At.IsZero() {
		t.Fatalf("new assistant line: %+v", got[3])
	}
	if got[4].Blocks[0].Text != "extra" {
		t.Fatalf("unknown field line: %+v", got[4])
	}
	// Appending a new-style message keeps the file loadable and drops a zero At.
	if err := s.Append("bot", llm.Message{Role: "user", Blocks: []llm.Block{{Text: "z"}}}); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(s.Dir, "bot.jsonl"))
	last := raw[strings.LastIndex(strings.TrimSpace(string(raw)), "\n")+1:]
	if strings.Contains(string(last), `"at"`) {
		t.Fatalf("zero At serialized: %s", last)
	}
}
