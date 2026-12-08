package claudecode

import (
	"reflect"
	"testing"
)

func TestSanitizedEnv_RemovesCredentialAndRoutingVars(t *testing.T) {
	in := []string{
		"ANTHROPIC_API_KEY=sk", "ANTHROPIC_BASE_URL=http://x", "ANTHROPIC_FOO=1",
		"CLAUDE_CODE_OAUTH_TOKEN=tok", "CLAUDE_CODE_USE_BEDROCK=1", "CLAUDE_CODE_USE_VERTEX=1",
		"PATH=/bin",
	}
	got := SanitizedEnv(in)
	if want := []string{"PATH=/bin"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestSanitizedEnv_RemovesParentSessionVars(t *testing.T) {
	in := []string{
		"CLAUDECODE=1", "CLAUDE_PID=42", "CLAUDE_EFFORT=high",
		"CLAUDE_CODE_MESSAGING_TOKEN=m", "CLAUDE_CODE_SESSION_ID=s", "CLAUDE_CODE_ENTRYPOINT=cli",
		"CLAUDE_CONFIG_DIR=/cfg", "CLAUDE_CONFIG_DIR2=/cfg2", "MY_CLAUDE_CODE_X=1",
	}
	got := SanitizedEnv(in)
	want := []string{"CLAUDE_CONFIG_DIR=/cfg", "CLAUDE_CONFIG_DIR2=/cfg2", "MY_CLAUDE_CODE_X=1"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestSanitizedEnv_KeepsEverythingElse(t *testing.T) {
	in := []string{"PATH=/bin:/usr/bin", "HOME=/home/u", "CLAUDE_CONFIG_DIR=/cfg", "TERM=xterm", "EMPTY=", "EQ=a=b=c"}
	got := SanitizedEnv(in)
	if !reflect.DeepEqual(got, in) {
		t.Fatalf("got %v, want %v", got, in)
	}
}

func TestSanitizedEnv_DoesNotMutateInput(t *testing.T) {
	in := []string{"ANTHROPIC_API_KEY=sk", "PATH=/bin", "CLAUDECODE=1", "HOME=/h"}
	orig := append([]string(nil), in...)
	_ = SanitizedEnv(in)
	if !reflect.DeepEqual(in, orig) {
		t.Fatalf("input mutated: %v", in)
	}
}
