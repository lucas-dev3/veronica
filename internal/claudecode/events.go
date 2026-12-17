package claudecode

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/llm"
)

const toolPrefix = "mcp__veronica__"

// subAgent reports whether the event is traffic of a sub-agent of claude,
// not of the conversation itself.
func (ev event) subAgent() bool {
	return len(ev.ParentToolUseID) > 0 && string(ev.ParentToolUseID) != "null"
}

// event is one stream-json line. Only the common fields are decoded up front;
// type-specific parts stay raw and are decoded by the accessors, so a field
// with an unexpected shape only matters when its event type is used.
// Raw parts may hold secrets (control responses carry the MCP token and
// account data): they are never printed, logged or put in errors.
type event struct {
	Type      string `json:"type"`
	Subtype   string `json:"subtype"`
	SessionID string `json:"session_id"`
	// UUID and IsReplay mark a user message claude wrote back when it read
	// it (--replay-user-messages).
	UUID     string `json:"uuid"`
	IsReplay bool   `json:"isReplay"`

	ParentToolUseID json.RawMessage `json:"parent_tool_use_id"`
	Tools           json.RawMessage `json:"tools"`
	MCPServers      json.RawMessage `json:"mcp_servers"`
	Event           json.RawMessage `json:"event"`
	Message         json.RawMessage `json:"message"`
	Response        json.RawMessage `json:"response"`

	IsError        bool            `json:"is_error"`
	NumTurns       int             `json:"num_turns"`
	TerminalReason string          `json:"terminal_reason"`
	Errors         json.RawMessage `json:"errors"`
	Result         json.RawMessage `json:"result"`
	Usage          json.RawMessage `json:"usage"`

	TotalCostUSD    json.RawMessage `json:"total_cost_usd"`
	ModelUsage      json.RawMessage `json:"modelUsage"`
	ModelUsageSince json.RawMessage `json:"model_usage_since_last_result"`

	RateLimitInfo   json.RawMessage `json:"rate_limit_info"`
	Status          json.RawMessage `json:"status"`
	EstimatedTokens json.RawMessage `json:"estimated_tokens"`
}

var errNotJSON = errors.New("claudecode: claude wrote a line that is not a JSON event")

// parseEvent decodes one line; unknown fields are ignored. The error never
// contains the line.
func parseEvent(line []byte) (event, error) {
	var ev event
	t := bytes.TrimSpace(line)
	if len(t) == 0 || t[0] != '{' || json.Unmarshal(t, &ev) != nil {
		return event{}, errNotJSON
	}
	return ev, nil
}

type initInfo struct {
	Tools      []string
	MCPServers []struct {
		Name   string `json:"name"`
		Status string `json:"status"`
	}
}

func (ev event) init() (initInfo, error) {
	var in initInfo
	if json.Unmarshal(ev.Tools, &in.Tools) != nil || json.Unmarshal(ev.MCPServers, &in.MCPServers) != nil {
		return in, errors.New("unreadable tool or MCP server list")
	}
	return in, nil
}

type resultInfo struct {
	IsError        bool
	NumTurns       int
	TerminalReason string
	Errors         []string
	WebRequests    int // server-side web search and fetch requests
}

func (ev event) result() (resultInfo, error) {
	r := resultInfo{IsError: ev.IsError, NumTurns: ev.NumTurns, TerminalReason: ev.TerminalReason}
	if len(ev.Errors) > 0 && string(ev.Errors) != "null" {
		if err := json.Unmarshal(ev.Errors, &r.Errors); err != nil {
			return r, err
		}
	}
	if len(ev.Usage) > 0 && string(ev.Usage) != "null" {
		var u struct {
			ServerToolUse struct {
				WebSearch int `json:"web_search_requests"`
				WebFetch  int `json:"web_fetch_requests"`
			} `json:"server_tool_use"`
		}
		if err := json.Unmarshal(ev.Usage, &u); err != nil {
			return r, err
		}
		r.WebRequests = u.ServerToolUse.WebSearch + u.ServerToolUse.WebFetch
	}
	return r, nil
}

// fields decodes a JSON object; anything else gives nil.
func fields(raw json.RawMessage) map[string]json.RawMessage {
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil {
		return nil
	}
	return m
}

// num decodes a JSON number; anything else gives 0.
func num(raw json.RawMessage) float64 {
	var f float64
	if json.Unmarshal(raw, &f) != nil {
		return 0
	}
	return f
}

// tokenCounts are the token fields of a usage object (a message's or a
// result's).
type tokenCounts struct {
	Input, Output, CacheRead, CacheWrite int
}

func parseTokens(raw json.RawMessage) tokenCounts {
	u := fields(raw)
	return tokenCounts{
		Input:      int(num(u["input_tokens"])),
		Output:     int(num(u["output_tokens"])),
		CacheRead:  int(num(u["cache_read_input_tokens"])),
		CacheWrite: int(num(u["cache_creation_input_tokens"])),
	}
}

// callContext is the input size of the model call an assistant event belongs
// to (input + cache read + cache creation tokens of message.usage); ok is
// false when the event has no usage object.
func (ev event) callContext() (n int, ok bool) {
	raw, ok := fields(ev.Message)["usage"]
	if !ok || fields(raw) == nil {
		return 0, false
	}
	t := parseTokens(raw)
	return t.Input + t.CacheRead + t.CacheWrite, true
}

// turnUsage is the accounting a result event carries. Every part is
// optional: a missing or malformed field reads as zero.
type turnUsage struct {
	Tokens    tokenCounts
	TotalCost float64 // total_cost_usd: what the process spent so far
	TurnCost  float64 // sum of model_usage_since_last_result costs
	HasTurn   bool    // model_usage_since_last_result is an object
	Windows   map[string]int
}

func (ev event) usage() turnUsage {
	u := turnUsage{Tokens: parseTokens(ev.Usage), TotalCost: num(ev.TotalCostUSD), Windows: map[string]int{}}
	if since := fields(ev.ModelUsageSince); since != nil {
		u.HasTurn = true
		for _, m := range since {
			u.TurnCost += num(fields(m)["costUSD"])
		}
	}
	for k, m := range fields(ev.ModelUsage) {
		u.Windows[k] = int(num(fields(m)["contextWindow"]))
	}
	return u
}

// contextWindow picks the model's entry: the exact key, else a key that has
// the model as prefix or suffix, else the first key in sorted order; 0 when
// there is none. Among several candidates the smallest key wins.
func contextWindow(windows map[string]int, model string) int {
	keys := make([]string, 0, len(windows))
	for k := range windows {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	if model != "" {
		if w, ok := windows[model]; ok {
			return w
		}
		for _, k := range keys {
			if strings.HasPrefix(k, model) || strings.HasSuffix(k, model) {
				return windows[k]
			}
		}
	}
	if len(keys) == 0 {
		return 0
	}
	return windows[keys[0]]
}

// isResumeFailure recognizes the result claude prints when --resume cannot
// load the session (missing id, or not a valid id); it comes before any turn.
func isResumeFailure(r resultInfo) bool {
	if !r.IsError || r.NumTurns != 0 || len(r.Errors) == 0 {
		return false
	}
	e := r.Errors[0]
	return strings.HasPrefix(e, "No conversation found") || strings.Contains(e, "--resume requires a valid session")
}

type controlInfo struct {
	Subtype   string          `json:"subtype"`
	RequestID string          `json:"request_id"`
	Response  json.RawMessage `json:"response"`
}

func (ev event) control() (controlInfo, error) {
	var c controlInfo
	err := json.Unmarshal(ev.Response, &c)
	return c, err
}

type streamInfo struct {
	Type    string `json:"type"`
	Message struct {
		ID string `json:"id"`
	} `json:"message"`
	Delta struct {
		Type       string `json:"type"`
		Text       string `json:"text"`
		StopReason string `json:"stop_reason"`
	} `json:"delta"`
	ContentBlock struct {
		Type string `json:"type"`
		Name string `json:"name"`
	} `json:"content_block"`
}

type wireBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	Content   json.RawMessage `json:"content"`
	IsError   bool            `json:"is_error"`
}

type wireMessage struct {
	ID      string
	Blocks  []wireBlock
	Content string // when content is a plain string
}

func (ev event) message() (wireMessage, error) {
	var m struct {
		ID      string          `json:"id"`
		Content json.RawMessage `json:"content"`
	}
	if err := json.Unmarshal(ev.Message, &m); err != nil {
		return wireMessage{}, err
	}
	out := wireMessage{ID: m.ID}
	if json.Unmarshal(m.Content, &out.Content) == nil {
		return out, nil
	}
	return out, json.Unmarshal(m.Content, &out.Blocks)
}

// resultText flattens a tool_result content (a string or text blocks).
func resultText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var blocks []wireBlock
	json.Unmarshal(raw, &blocks)
	var parts []string
	for _, b := range blocks {
		if b.Type == "text" {
			parts = append(parts, b.Text)
		}
	}
	return strings.Join(parts, "\n")
}

// activity translates one event of a turn into a progress signal. Any event
// of the conversation is at least a sign of life; ok is false for sub-agent
// traffic.
func (ev event) activity() (a llm.Activity, ok bool) {
	if len(ev.ParentToolUseID) > 0 && string(ev.ParentToolUseID) != "null" {
		return a, false
	}
	switch ev.Type {
	case "system":
		var status string
		_ = json.Unmarshal(ev.Status, &status)
		switch {
		case ev.Subtype == "status" && status == "requesting":
			a.Stage = llm.StageWaiting
		case ev.Subtype == "thinking_tokens":
			a.Stage, a.Tokens = llm.StageThinking, int(num(ev.EstimatedTokens))
		}
	case "stream_event":
		var se streamInfo
		if json.Unmarshal(ev.Event, &se) != nil {
			break
		}
		switch se.Type {
		case "message_start":
			a.Stage = llm.StageWaiting
		case "content_block_start":
			switch se.ContentBlock.Type {
			case "thinking":
				a.Stage = llm.StageThinking
			case "text":
				a.Stage = llm.StageWriting
			case "tool_use":
				a.Stage, a.Tool = llm.StagePreparingTool, strings.TrimPrefix(se.ContentBlock.Name, toolPrefix)
			}
		}
	}
	return a, true
}

// assembler turns the events of one turn into llm.Messages, emitted as soon
// as each is complete. Events are not ordered reliably (see the spike
// findings): an assistant message ends at its message_stop or when another
// message starts; tool results are paired with tool uses by id and emitted,
// in tool-use order, once all of them arrived (or at finish, the missing ones
// as cancelled). Text deltas go to onText; the full assistant events are what
// is persisted.
type assembler struct {
	emit   func(llm.Message) error
	onText func(string)

	cur     *llm.Message
	curID   string
	pending []string // tool-use ids of the last emitted assistant message
	results map[string]llm.ToolResult
	after   []string // user texts read while results are missing; emitted after them
}

func newAssembler(emit func(llm.Message) error, onText func(string)) *assembler {
	return &assembler{emit: emit, onText: onText, results: map[string]llm.ToolResult{}}
}

// feed takes one event; the error comes from emit only. Events of unknown
// type or shape are ignored.
func (a *assembler) feed(ev event) error {
	if len(ev.ParentToolUseID) > 0 && string(ev.ParentToolUseID) != "null" {
		return nil // sub-agent traffic: not part of this conversation
	}
	switch ev.Type {
	case "stream_event":
		var se streamInfo
		if json.Unmarshal(ev.Event, &se) != nil {
			return nil
		}
		switch se.Type {
		case "content_block_delta":
			if se.Delta.Type == "text_delta" && se.Delta.Text != "" && a.onText != nil {
				a.onText(se.Delta.Text)
			}
		case "message_start":
			if a.cur != nil && se.Message.ID != a.curID {
				return a.flushAssistant()
			}
		case "message_delta":
			if a.cur != nil && se.Delta.StopReason != "" {
				a.cur.StopReason = se.Delta.StopReason
			}
		case "message_stop":
			return a.flushAssistant()
		}
	case "assistant":
		m, err := ev.message()
		if err != nil {
			return nil
		}
		if a.cur != nil && m.ID != a.curID {
			if err := a.flushAssistant(); err != nil {
				return err
			}
		}
		if a.cur == nil {
			a.cur, a.curID = &llm.Message{Role: "assistant"}, m.ID
		}
		for _, b := range m.Blocks {
			switch b.Type {
			case "text":
				if strings.TrimSpace(b.Text) != "" {
					a.cur.Blocks = append(a.cur.Blocks, llm.Block{Text: b.Text})
				}
			case "tool_use":
				a.cur.Blocks = append(a.cur.Blocks, llm.Block{ToolUse: &llm.ToolUse{
					ID: b.ID, Name: strings.TrimPrefix(b.Name, toolPrefix), Input: compactInput(b.Input)}})
			}
		}
	case "user":
		m, err := ev.message()
		if err != nil {
			return nil
		}
		for _, b := range m.Blocks {
			if b.Type == "tool_result" && b.ToolUseID != "" {
				c := resultText(b.Content)
				if strings.TrimSpace(c) == "" {
					c = llm.EmptyResultMarker
				}
				a.results[b.ToolUseID] = llm.ToolResult{ToolUseID: b.ToolUseID, Content: c, IsError: b.IsError}
			}
		}
		return a.flushResults(false)
	}
	return nil
}

// note records a user text claude read in the middle of the turn (a message
// that joined it). It goes after the results of the tool calls in flight,
// so every tool use keeps its results right after it.
func (a *assembler) note(text string) error {
	if err := a.flushAssistant(); err != nil {
		return err
	}
	if len(a.pending) > 0 {
		a.after = append(a.after, text)
		return nil
	}
	return a.emit(llm.Message{Role: "user", Blocks: []llm.Block{{Text: text}}})
}

// finish emits whatever is left: the open assistant message and the results,
// the missing ones as cancelled.
func (a *assembler) finish() error {
	if err := a.flushAssistant(); err != nil {
		return err
	}
	err := a.flushResults(true)
	a.results = map[string]llm.ToolResult{}
	return err
}

func (a *assembler) flushAssistant() error {
	if a.cur == nil {
		return nil
	}
	m := *a.cur
	a.cur, a.curID = nil, ""
	if len(m.Blocks) == 0 {
		return nil
	}
	if err := a.flushResults(true); err != nil {
		return err
	}
	if err := a.emit(m); err != nil {
		return err
	}
	for _, u := range m.ToolUses() {
		a.pending = append(a.pending, u.ID)
	}
	return a.flushResults(false)
}

func (a *assembler) flushResults(force bool) error {
	if len(a.pending) == 0 {
		return nil
	}
	if !force {
		for _, id := range a.pending {
			if _, ok := a.results[id]; !ok {
				return nil
			}
		}
	}
	blocks := make([]llm.Block, 0, len(a.pending))
	for _, id := range a.pending {
		r, ok := a.results[id]
		if !ok {
			r = llm.ToolResult{ToolUseID: id, Content: llm.CancelledResult, IsError: true}
		}
		delete(a.results, id)
		blocks = append(blocks, llm.Block{ToolResult: &r})
	}
	a.pending = nil
	if err := a.emit(llm.Message{Role: "user", Blocks: blocks}); err != nil {
		return err
	}
	after := a.after
	a.after = nil
	for _, text := range after {
		if err := a.emit(llm.Message{Role: "user", Blocks: []llm.Block{{Text: text}}}); err != nil {
			return err
		}
	}
	return nil
}

func compactInput(raw json.RawMessage) json.RawMessage {
	var b bytes.Buffer
	if len(raw) == 0 || json.Compact(&b, raw) != nil {
		return json.RawMessage(`{}`)
	}
	return json.RawMessage(b.Bytes())
}

// checkInit fails closed unless init lists only the agent's veronica tools
// and exactly the veronica MCP server, connected.
func checkInit(ev event, def agentdef.Definition) error {
	in, err := ev.init()
	if err != nil {
		return fmt.Errorf("%w: init: %v", ErrUnexpectedTools, err)
	}
	for _, t := range in.Tools {
		if !isAgentTool(t, def) {
			return fmt.Errorf("%w: init lists %q", ErrUnexpectedTools, t)
		}
	}
	if len(in.MCPServers) != 1 || in.MCPServers[0].Name != "veronica" || in.MCPServers[0].Status != "connected" {
		return fmt.Errorf("%w: init: the veronica MCP server is not the only one connected", ErrUnexpectedTools)
	}
	return nil
}

// isAgentTool: name is a veronica MCP tool that the agent may use.
func isAgentTool(name string, def agentdef.Definition) bool {
	bare, ok := strings.CutPrefix(name, toolPrefix)
	return ok && slices.Contains(def.Tools, bare)
}
