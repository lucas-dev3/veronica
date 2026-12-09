package mcpclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lucas-dev3/veronica/internal/tools"
)

// AtlassianReadTools are the only remote tools ever exposed (spike of
// 2026-12-03). The generic discover and executeRead stay out: the server was
// not shown to refuse a write through them.
var AtlassianReadTools = []string{
	"getAccessibleAtlassianResources",
	"atlassianUserInfo",
	"getConfluenceContent",
	"searchConfluence",
	"getJiraIssue",
	"listJiraIssueComments",
	"searchJiraIssuesUsingJql",
}

const (
	// toolPrefix is what the claude-code mode puts before a tool name; the
	// whole must fit maxNameLen.
	toolPrefix = "mcp__veronica__"
	maxNameLen = 64

	maxResultBytes = 100 * 1024
	truncatedNote  = "\n[warning: content truncated at 100 KB]"
	nonTextNote    = "[conteúdo não textual omitido]"
)

// MaxServerName is the longest server name whose every read tool still
// fits the tool name limit (<server>__<tool> after toolPrefix); a longer
// name would leave tools out.
func MaxServerName() int {
	longest := 0
	for _, t := range AtlassianReadTools {
		longest = max(longest, len(t))
	}
	return maxNameLen - len(toolPrefix) - len("__") - longest
}

// Caller runs a remote tool; *mcp.ClientSession implements it.
type Caller interface {
	CallTool(context.Context, *mcp.CallToolParams) (*mcp.CallToolResult, error)
}

// Adapt turns the allowed read-only tools of server into tools named
// <server>__<tool>. A tool is exposed only if it carries readOnlyHint and is
// in AtlassianReadTools; the others are dropped silently. skipped names the
// allowed tools left out for a name that is too long or repeated, or for an
// unusable schema.
func Adapt(server string, remote []*mcp.Tool, c Caller) (out []tools.Tool, skipped []string) {
	return adapt(server, AtlassianReadTools, remote, c)
}

// adapt is Adapt for the allowed list of any service.
func adapt(server string, allowed []string, remote []*mcp.Tool, c Caller) (out []tools.Tool, skipped []string) {
	seen := map[string]bool{}
	for _, t := range remote {
		if t == nil || t.Annotations == nil || !t.Annotations.ReadOnlyHint || !slices.Contains(allowed, t.Name) {
			continue
		}
		name := server + "__" + t.Name
		schema, ok := schemaOf(t.InputSchema)
		if !ok || seen[name] || len(toolPrefix+name) > maxNameLen {
			skipped = append(skipped, name)
			continue
		}
		seen[name] = true
		out = append(out, remoteTool{name: name, remote: t.Name, desc: t.Description, schema: schema, caller: c})
	}
	return out, skipped
}

// missing names the tools of AtlassianReadTools that remote does not offer
// with readOnlyHint, in the list's order. It never adds a name to the list.
func missing(allowed []string, remote []*mcp.Tool) []string {
	offered := map[string]bool{}
	for _, t := range remote {
		if t != nil && t.Annotations != nil && t.Annotations.ReadOnlyHint {
			offered[t.Name] = true
		}
	}
	var out []string
	for _, n := range allowed {
		if !offered[n] {
			out = append(out, n)
		}
	}
	return out
}

// schemaOf encodes a remote input schema, which must be a JSON object.
func schemaOf(v any) (json.RawMessage, bool) {
	if v == nil {
		return json.RawMessage(`{"type":"object"}`), true
	}
	data, err := json.Marshal(v)
	if err != nil || !isObject(data) {
		return nil, false
	}
	return data, true
}

func isObject(data []byte) bool {
	return json.Valid(data) && bytes.HasPrefix(bytes.TrimSpace(data), []byte("{"))
}

type remoteTool struct {
	name, remote, desc string
	schema             json.RawMessage
	caller             Caller
}

func (t remoteTool) Name() string            { return t.name }
func (t remoteTool) Description() string     { return t.desc }
func (t remoteTool) Schema() json.RawMessage { return t.schema }

func (t remoteTool) Run(ctx context.Context, input json.RawMessage) (string, error) {
	args := input
	if len(bytes.TrimSpace(args)) == 0 {
		args = json.RawMessage(`{}`)
	}
	if !isObject(args) {
		return "", fmt.Errorf("%s: a entrada precisa ser um objeto JSON", t.name)
	}
	res, err := t.caller.CallTool(ctx, &mcp.CallToolParams{Name: t.remote, Arguments: args})
	if cerr := ctx.Err(); cerr != nil {
		return "", fmt.Errorf("%s: %w", t.name, cerr)
	}
	if err != nil {
		return "", fmt.Errorf("%s: %w", t.name, err)
	}
	if res == nil {
		return "", errors.New(t.name + ": resposta vazia")
	}
	text := resultText(res.Content)
	if res.IsError {
		return "", fmt.Errorf("%s: %s", t.name, text)
	}
	return text, nil
}

// resultText joins the text of the content blocks, one note in place of each
// non-textual one, cut at maxResultBytes on a rune boundary.
func resultText(content []mcp.Content) string {
	var sb strings.Builder
	for i, c := range content {
		if i > 0 {
			sb.WriteByte('\n')
		}
		part := nonTextNote
		switch v := c.(type) {
		case *mcp.TextContent:
			part = v.Text
		case *mcp.EmbeddedResource:
			if v.Resource != nil && v.Resource.Text != "" {
				part = v.Resource.Text
			}
		}
		sb.WriteString(part)
		if sb.Len() > maxResultBytes {
			break
		}
	}
	s := sb.String()
	if len(s) <= maxResultBytes {
		return s
	}
	n := maxResultBytes
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + truncatedNote
}
