// Package anthropic implements llm.Provider on top of the official Anthropic
// Go SDK. It is the only package allowed to import that SDK.
package anthropic

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	sdk "github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"

	"github.com/lucas-dev3/veronica/internal/llm"
)

// maxTokens is required by the Messages API.
const maxTokens = 8192

// defaultMaxRetries keeps the SDK's transient-error retries small.
const defaultMaxRetries = 2

// ErrStreamTruncated is returned when the stream ends without message_stop.
var ErrStreamTruncated = errors.New("anthropic: stream ended before message_stop")

type config struct {
	baseURL    string
	maxRetries int
	noEnv      bool
}

// Option customizes the provider.
type Option func(*config)

// WithBaseURL points the SDK client at another server (used by tests).
func WithBaseURL(u string) Option { return func(c *config) { c.baseURL = u } }

// WithMaxRetries overrides the SDK retry count (tests use 0).
func WithMaxRetries(n int) Option { return func(c *config) { c.maxRetries = n } }

// WithoutEnv keeps the SDK from applying its environment defaults
// (ANTHROPIC_BASE_URL, ANTHROPIC_AUTH_TOKEN, ANTHROPIC_CUSTOM_HEADERS and
// its profile files): the key goes only to the real API, or to a base URL
// given explicitly, with no other credential or header next to it.
func WithoutEnv() Option { return func(c *config) { c.noEnv = true } }

type provider struct {
	client sdk.Client
	apiKey string
}

// New returns an Anthropic-backed llm.Provider.
func New(apiKey string, opts ...Option) llm.Provider {
	cfg := config{maxRetries: defaultMaxRetries}
	for _, o := range opts {
		o(&cfg)
	}
	var ro []option.RequestOption
	if cfg.noEnv {
		ro = append(ro, option.WithoutEnvironmentDefaults())
	}
	ro = append(ro, option.WithAPIKey(apiKey), option.WithMaxRetries(cfg.maxRetries))
	if cfg.baseURL != "" {
		ro = append(ro, option.WithBaseURL(cfg.baseURL))
	}
	return &provider{client: sdk.NewClient(ro...), apiKey: apiKey}
}

func toParams(req llm.Request) sdk.MessageNewParams {
	p := sdk.MessageNewParams{
		Model:     sdk.Model(req.Model),
		MaxTokens: maxTokens,
		// Each call of a turn resends the conversation: this lets the API
		// read the part it has already seen from its cache.
		CacheControl: sdk.NewCacheControlEphemeralParam(),
	}
	if req.System != "" {
		// A second mark over tools and instructions, which stay the same
		// after the conversation is cleared.
		p.System = []sdk.TextBlockParam{{Text: req.System, CacheControl: sdk.NewCacheControlEphemeralParam()}}
	}
	// Normalize guarantees what the API requires and the SDK does not check:
	// object tool inputs, non-empty texts, results and messages, and a result
	// for every tool use. Callers normalize too; this is the last line.
	for _, m := range llm.Normalize(req.Messages) {
		var blocks []sdk.ContentBlockParamUnion
		for _, b := range m.Blocks {
			switch {
			case b.ToolUse != nil:
				blocks = append(blocks, sdk.NewToolUseBlock(b.ToolUse.ID, b.ToolUse.Input, b.ToolUse.Name))
			case b.ToolResult != nil:
				blocks = append(blocks, sdk.NewToolResultBlock(b.ToolResult.ToolUseID, b.ToolResult.Content, b.ToolResult.IsError))
			default:
				blocks = append(blocks, sdk.NewTextBlock(b.Text))
			}
		}
		if m.Role == "assistant" {
			p.Messages = append(p.Messages, sdk.NewAssistantMessage(blocks...))
		} else {
			p.Messages = append(p.Messages, sdk.NewUserMessage(blocks...))
		}
	}
	for _, t := range req.Tools {
		tp := sdk.ToolParam{Name: t.Name, InputSchema: toSchema(t.Schema)}
		if t.Description != "" {
			tp.Description = sdk.String(t.Description)
		}
		p.Tools = append(p.Tools, sdk.ToolUnionParam{OfTool: &tp})
	}
	if req.NoToolUse && len(p.Tools) > 0 {
		none := sdk.NewToolChoiceNoneParam()
		p.ToolChoice = sdk.ToolChoiceUnionParam{OfNone: &none}
	}
	return p
}

// toSchema converts a raw JSON schema; empty or unusable input becomes the
// minimal {"type":"object"}.
func toSchema(raw json.RawMessage) sdk.ToolInputSchemaParam {
	// A non-nil ExtraFields keeps the otherwise-zero struct from being
	// dropped by omitzero, so the minimal {"type":"object"} is always sent.
	s := sdk.ToolInputSchemaParam{ExtraFields: map[string]any{}}
	if len(raw) == 0 {
		return s
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return s
	}
	if props, ok := m["properties"]; ok {
		s.Properties = props
	}
	if req, ok := m["required"].([]any); ok {
		for _, r := range req {
			if str, ok := r.(string); ok {
				s.Required = append(s.Required, str)
			}
		}
	}
	delete(m, "properties")
	delete(m, "required")
	delete(m, "type")
	for k, v := range m {
		s.ExtraFields[k] = v
	}
	return s
}

type blockAcc struct {
	isTool bool
	text   strings.Builder
	id     string
	name   string
	json   strings.Builder
}

// activity translates one stream event into a progress signal; any other
// event is a sign of life.
func activity(event, block, tool string) llm.Activity {
	var a llm.Activity
	switch {
	case event == "message_start":
		a.Stage = llm.StageWaiting
	case event != "content_block_start":
	case block == "thinking" || block == "redacted_thinking":
		a.Stage = llm.StageThinking
	case block == "text":
		a.Stage = llm.StageWriting
	case block == "tool_use":
		a.Stage, a.Tool = llm.StagePreparingTool, tool
	}
	return a
}

func (p *provider) Stream(ctx context.Context, req llm.Request, onText func(string)) (llm.Message, error) {
	stream := p.client.Messages.NewStreaming(ctx, toParams(req))
	defer stream.Close()

	var order []int64
	acc := map[int64]*blockAcc{}
	get := func(i int64) *blockAcc {
		a, ok := acc[i]
		if !ok {
			a = &blockAcc{}
			acc[i] = a
			order = append(order, i)
		}
		return a
	}

	var stopped bool
	var stopReason string
	var usage *llm.Usage
	for stream.Next() {
		ev := stream.Current()
		if req.OnActivity != nil {
			req.OnActivity(activity(ev.Type, ev.ContentBlock.Type, ev.ContentBlock.Name))
		}
		switch ev.Type {
		case "message_start":
			usage = startUsage(ev.Message.Usage)
		case "message_delta":
			if r := string(ev.Delta.StopReason); r != "" {
				stopReason = r
			}
			usage = deltaUsage(usage, ev.Usage)
		case "message_stop":
			stopped = true
		case "content_block_start":
			a := get(ev.Index)
			if ev.ContentBlock.Type == "tool_use" {
				a.isTool = true
				a.id = ev.ContentBlock.ID
				a.name = ev.ContentBlock.Name
			} else if t := ev.ContentBlock.Text; t != "" {
				a.text.WriteString(t)
				if onText != nil {
					onText(t)
				}
			}
		case "content_block_delta":
			a := get(ev.Index)
			switch ev.Delta.Type {
			case "text_delta":
				if ev.Delta.Text != "" {
					a.text.WriteString(ev.Delta.Text)
					if onText != nil {
						onText(ev.Delta.Text)
					}
				}
			case "input_json_delta":
				a.json.WriteString(ev.Delta.PartialJSON)
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return llm.Message{}, fmt.Errorf("anthropic: stream interrupted: %w", err)
	}
	if err := stream.Err(); err != nil {
		return llm.Message{}, p.wrapErr(ctx, err)
	}
	if !stopped {
		if stopReason != "" {
			return llm.Message{}, fmt.Errorf("%w (stop_reason seen: %s)", ErrStreamTruncated, stopReason)
		}
		return llm.Message{}, ErrStreamTruncated
	}

	msg := llm.Message{Role: "assistant", StopReason: stopReason, Usage: usage}
	for _, i := range order {
		a := acc[i]
		if a.isTool {
			in := a.json.String()
			if strings.TrimSpace(in) == "" {
				in = "{}"
			}
			msg.Blocks = append(msg.Blocks, llm.Block{ToolUse: &llm.ToolUse{ID: a.id, Name: a.name, Input: json.RawMessage(in)}})
		} else if a.text.Len() > 0 {
			msg.Blocks = append(msg.Blocks, llm.Block{Text: a.text.String()})
		}
	}
	return msg, nil
}

// startUsage maps the usage of message_start; nil when the event has none.
func startUsage(u sdk.Usage) *llm.Usage {
	j := u.JSON
	if !j.InputTokens.Valid() && !j.OutputTokens.Valid() && !j.CacheReadInputTokens.Valid() && !j.CacheCreationInputTokens.Valid() {
		return nil
	}
	return &llm.Usage{
		InputTokens:      int(u.InputTokens),
		OutputTokens:     int(u.OutputTokens),
		CacheReadTokens:  int(u.CacheReadInputTokens),
		CacheWriteTokens: int(u.CacheCreationInputTokens),
	}
}

// deltaUsage folds the usage of message_delta into cur, the way the SDK's
// Message.Accumulate does: every count is a cumulative whole-message total,
// so present fields overwrite and absent ones keep message_start's value.
func deltaUsage(cur *llm.Usage, d sdk.MessageDeltaUsage) *llm.Usage {
	j := d.JSON
	if !j.InputTokens.Valid() && !j.OutputTokens.Valid() && !j.CacheReadInputTokens.Valid() && !j.CacheCreationInputTokens.Valid() {
		return cur
	}
	u := llm.Usage{}
	if cur != nil {
		u = *cur
	}
	if j.OutputTokens.Valid() {
		u.OutputTokens = int(d.OutputTokens)
	}
	if j.InputTokens.Valid() {
		u.InputTokens = int(d.InputTokens)
	}
	if j.CacheReadInputTokens.Valid() {
		u.CacheReadTokens = int(d.CacheReadInputTokens)
	}
	if j.CacheCreationInputTokens.Valid() {
		u.CacheWriteTokens = int(d.CacheCreationInputTokens)
	}
	return &u
}

// wrapErr produces a readable error and makes sure the API key never leaks.
func (p *provider) wrapErr(ctx context.Context, err error) error {
	if ce := ctx.Err(); ce != nil && (errors.Is(err, ce) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)) {
		return fmt.Errorf("anthropic: request interrupted: %w", ce)
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("anthropic: request interrupted: %w", err)
	}
	var ae *sdk.Error
	if errors.As(err, &ae) {
		out := errors.New(p.scrub(describeAPIError(ae)))
		// Too many requests, or overloaded: the same call works later.
		if ae.StatusCode == http.StatusTooManyRequests || ae.StatusCode == 529 {
			return &llm.LimitError{Err: out, ResetsAt: retryAfter(ae.Response, time.Now())}
		}
		// The conversation does not fit the model's window.
		if low := strings.ToLower(ae.RawJSON()); ae.StatusCode == http.StatusRequestEntityTooLarge ||
			(ae.StatusCode == http.StatusBadRequest && (strings.Contains(low, "prompt is too long") || strings.Contains(low, "context window") || strings.Contains(low, "context length"))) {
			return &llm.TooLongError{Err: out}
		}
		return out
	}
	return errors.New(p.scrub("anthropic: " + err.Error()))
}

// retryAfter reads when the API said to call again (the retry-after
// header, in seconds); zero when it did not say or said more than a day.
func retryAfter(res *http.Response, now time.Time) time.Time {
	if res == nil {
		return time.Time{}
	}
	secs, err := strconv.Atoi(strings.TrimSpace(res.Header.Get("retry-after")))
	if err != nil || secs <= 0 || secs > 86400 {
		return time.Time{}
	}
	return now.Add(time.Duration(secs) * time.Second)
}

func describeAPIError(ae *sdk.Error) string {
	var body struct {
		Error struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.Unmarshal([]byte(ae.RawJSON()), &body)
	typ := body.Error.Type
	if typ == "" {
		typ = string(ae.Type())
	}
	msg := body.Error.Message
	var sb strings.Builder
	sb.WriteString("anthropic: API error")
	if ae.StatusCode != 0 {
		fmt.Fprintf(&sb, " (HTTP %d)", ae.StatusCode)
	}
	if typ != "" {
		fmt.Fprintf(&sb, " %s", typ)
	}
	if msg != "" {
		fmt.Fprintf(&sb, ": %s", msg)
	}
	return sb.String()
}

func (p *provider) scrub(s string) string {
	if p.apiKey == "" {
		return s
	}
	return strings.ReplaceAll(s, p.apiKey, "[redacted]")
}

// MaxListModels caps how many models ListModels returns.
const MaxListModels = 200

// listPageSize is the page size asked of GET /v1/models.
const listPageSize = 100

// Errors of ListModels. They are fixed values: they never carry the key,
// the server's reply or the URL.
var (
	ErrKeyRejected = errors.New("anthropic: the API key was rejected")
	ErrUnreachable = errors.New("anthropic: the API could not be reached")
	ErrAPIFailed   = errors.New("anthropic: the API replied with an error")
)

// ListModels pages through GET /v1/models and returns at most MaxListModels
// models. The key is only sent in the request header to the API. Errors are
// ErrKeyRejected (HTTP 401/403), ErrUnreachable (network), ErrAPIFailed
// (anything else) or wrap ctx.Err() when the context ended.
func ListModels(ctx context.Context, apiKey string, opts ...Option) ([]llm.ModelInfo, error) {
	cfg := config{maxRetries: defaultMaxRetries}
	for _, o := range opts {
		o(&cfg)
	}
	// WithoutEnvironmentDefaults keeps the SDK from applying
	// ANTHROPIC_BASE_URL, ANTHROPIC_AUTH_TOKEN, ANTHROPIC_CUSTOM_HEADERS and
	// its profile files: the key goes only to the real API (or to the base
	// URL given explicitly), with no other credential next to it.
	ro := []option.RequestOption{
		option.WithoutEnvironmentDefaults(),
		option.WithAPIKey(apiKey),
		option.WithMaxRetries(cfg.maxRetries),
	}
	if cfg.baseURL != "" {
		ro = append(ro, option.WithBaseURL(cfg.baseURL))
	}
	client := sdk.NewClient(ro...)
	pager := client.Models.ListAutoPaging(ctx, sdk.ModelListParams{Limit: sdk.Int(listPageSize)})
	var out []llm.ModelInfo
	for len(out) < MaxListModels && pager.Next() {
		m := pager.Current()
		out = append(out, llm.ModelInfo{ID: m.ID, DisplayName: m.DisplayName})
	}
	if err := pager.Err(); err != nil && len(out) < MaxListModels {
		return nil, listErr(ctx, err)
	}
	return out, nil
}

// listErr maps a listing failure to one of the fixed errors.
func listErr(ctx context.Context, err error) error {
	if ce := ctx.Err(); ce != nil {
		return fmt.Errorf("anthropic: list models: %w", ce)
	}
	var ae *sdk.Error
	if errors.As(err, &ae) {
		if ae.StatusCode == http.StatusUnauthorized || ae.StatusCode == http.StatusForbidden {
			return ErrKeyRejected
		}
		return ErrAPIFailed
	}
	var ue *url.Error
	var ne net.Error
	if errors.As(err, &ue) || errors.As(err, &ne) {
		return ErrUnreachable
	}
	return ErrAPIFailed
}
