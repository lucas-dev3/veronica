package mcpclient

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lucas-dev3/veronica/internal/tools"
)

var _ Caller = (*mcp.ClientSession)(nil)

type fakeCaller struct {
	res    *mcp.CallToolResult
	err    error
	params *mcp.CallToolParams
}

func (f *fakeCaller) CallTool(ctx context.Context, p *mcp.CallToolParams) (*mcp.CallToolResult, error) {
	f.params = p
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return f.res, f.err
}

func mcpTool(name string, readOnly bool) *mcp.Tool {
	return &mcp.Tool{
		Name:        name,
		Description: "desc " + name,
		InputSchema: map[string]any{"type": "object"},
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: readOnly},
	}
}

func one(t *testing.T, c Caller) tools.Tool {
	t.Helper()
	out, skipped := Adapt("atlassian", []*mcp.Tool{mcpTool("getJiraIssue", true)}, c)
	if len(out) != 1 || len(skipped) != 0 {
		t.Fatalf("Adapt: %v %v", out, skipped)
	}
	return out[0]
}

func text(s ...string) *mcp.CallToolResult {
	r := &mcp.CallToolResult{}
	for _, v := range s {
		r.Content = append(r.Content, &mcp.TextContent{Text: v})
	}
	return r
}

func TestAtlassianReadTools_Exact(t *testing.T) {
	want := []string{"getAccessibleAtlassianResources", "atlassianUserInfo", "getConfluenceContent",
		"searchConfluence", "getJiraIssue", "listJiraIssueComments", "searchJiraIssuesUsingJql"}
	if !slices.Equal(AtlassianReadTools, want) {
		t.Fatalf("lista: %v", AtlassianReadTools)
	}
}

func TestAdapt_OnlyAllowedReadTools(t *testing.T) {
	noAnnotations := mcpTool("searchConfluence", true)
	noAnnotations.Annotations = nil
	out, skipped := Adapt("atlassian", []*mcp.Tool{
		mcpTool("getJiraIssue", true),
		mcpTool("executeWrite", false),
		mcpTool("executeRead", true),        // fora da lista
		mcpTool("discover", true),           // fora da lista
		mcpTool("atlassianUserInfo", false), // na lista, sem a dica
		noAnnotations,                       // na lista, sem anotações
		mcpTool("getConfluenceContent", true),
		nil,
	}, &fakeCaller{})
	var names []string
	for _, tl := range out {
		names = append(names, tl.Name())
	}
	want := []string{"atlassian__getJiraIssue", "atlassian__getConfluenceContent"}
	if !reflect.DeepEqual(names, want) || len(skipped) != 0 {
		t.Fatalf("nomes %v, skipped %v", names, skipped)
	}
	if out[0].Description() != "desc getJiraIssue" || string(out[0].Schema()) != `{"type":"object"}` {
		t.Fatalf("descrição/schema: %q %s", out[0].Description(), out[0].Schema())
	}
}

func TestAdapt_LongNameSkipped(t *testing.T) {
	// len("mcp__veronica__"+server+"__getJiraIssue") == 29 + len(server)
	remote := []*mcp.Tool{mcpTool("getJiraIssue", true)}
	if out, skipped := Adapt(strings.Repeat("a", 35), remote, nil); len(out) != 1 || len(skipped) != 0 {
		t.Fatalf("64 caracteres: %v %v", out, skipped)
	}
	long := strings.Repeat("a", 36)
	out, skipped := Adapt(long, remote, nil)
	if len(out) != 0 || !reflect.DeepEqual(skipped, []string{long + "__getJiraIssue"}) {
		t.Fatalf("65 caracteres: %v %v", out, skipped)
	}
}

func TestAdapt_DuplicateAndBadSchemaSkipped(t *testing.T) {
	bad := mcpTool("searchConfluence", true)
	bad.InputSchema = func() {}
	out, skipped := Adapt("atlassian", []*mcp.Tool{
		mcpTool("getJiraIssue", true), mcpTool("getJiraIssue", true), bad,
	}, nil)
	want := []string{"atlassian__getJiraIssue", "atlassian__searchConfluence"}
	if len(out) != 1 || !reflect.DeepEqual(skipped, want) {
		t.Fatalf("%v %v", out, skipped)
	}
}

func TestTool_RunCallsRemote(t *testing.T) {
	c := &fakeCaller{res: text("um", "dois")}
	got, err := one(t, c).Run(context.Background(), json.RawMessage(`{"issueIdOrKey":"AB-1"}`))
	if err != nil || got != "um\ndois" {
		t.Fatalf("%q %v", got, err)
	}
	args, _ := json.Marshal(c.params.Arguments)
	if c.params.Name != "getJiraIssue" || string(args) != `{"issueIdOrKey":"AB-1"}` {
		t.Fatalf("params: %s %s", c.params.Name, args)
	}
	if _, err := one(t, c).Run(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if args, _ := json.Marshal(c.params.Arguments); string(args) != `{}` {
		t.Fatalf("sem entrada: %s", args)
	}
}

func TestTool_RunInvalidInput(t *testing.T) {
	for _, in := range []string{`[1]`, `"x"`, `{`} {
		c := &fakeCaller{res: text("ok")}
		if _, err := one(t, c).Run(context.Background(), json.RawMessage(in)); err == nil || c.params != nil {
			t.Errorf("%s: err %v, chamou %v", in, err, c.params != nil)
		}
	}
}

func TestTool_RunTruncates(t *testing.T) {
	const warn = "\n[warning: content truncated at 100 KB]"
	run := func(r *mcp.CallToolResult) (string, error) {
		return one(t, &fakeCaller{res: r}).Run(context.Background(), nil)
	}
	got, err := run(text("a" + strings.Repeat("é", 100*1024))) // ~200 KB
	if err != nil || !strings.HasSuffix(got, warn) || len(got) > 100*1024+len(warn) || !utf8.ValidString(got) {
		t.Fatalf("corte: len %d err %v", len(got), err)
	}
	exact := strings.Repeat("x", 100*1024)
	if got, err := run(text(exact)); err != nil || got != exact {
		t.Fatalf("no limite: len %d err %v", len(got), err)
	}

	got, err = run(&mcp.CallToolResult{Content: []mcp.Content{
		&mcp.TextContent{Text: "a"},
		&mcp.ImageContent{Data: []byte("x"), MIMEType: "image/png"},
		&mcp.EmbeddedResource{Resource: &mcp.ResourceContents{URI: "u", Text: "recurso"}},
		&mcp.EmbeddedResource{Resource: &mcp.ResourceContents{URI: "u", Blob: []byte("x")}},
	}})
	const omitted = "[conteúdo não textual omitido]"
	if want := "a\n" + omitted + "\nrecurso\n" + omitted; err != nil || got != want {
		t.Fatalf("não textual: %q %v", got, err)
	}

	r := text("campo obrigatório " + strings.Repeat("x", 200*1024))
	r.IsError = true
	got, err = run(r)
	if err == nil || got != "" || !strings.Contains(err.Error(), "campo obrigatório") ||
		!strings.Contains(err.Error(), "atlassian__getJiraIssue") || len(err.Error()) > 101*1024 {
		t.Fatalf("IsError: %q %.80v", got, err)
	}
}

func TestTool_RunCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	// the transport may not wrap the context error
	for _, c := range []*fakeCaller{{res: text("x")}, {err: errors.New("conexão fechada")}} {
		if _, err := one(t, c).Run(ctx, nil); !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v", err)
		}
	}
	boom := errors.New("boom")
	if _, err := one(t, &fakeCaller{err: boom}).Run(context.Background(), nil); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
}
