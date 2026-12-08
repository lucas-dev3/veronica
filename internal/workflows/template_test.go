package workflows

import (
	"reflect"
	"testing"
)

func TestRefs(t *testing.T) {
	got := Refs("a {{x}} b {{y}} {{x}}")
	if want := []string{"x", "y"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
}

func TestRenderSinglePass(t *testing.T) {
	vars := map[string]string{"a": "{{b}}", "b": "X"}
	if got := Render("{{a}}", vars); got != "{{b}}" {
		t.Fatalf("got %q", got)
	}
}

func TestRenderUnknownKept(t *testing.T) {
	if got := Render("{{a}} {{zz}}", map[string]string{"a": "1"}); got != "1 {{zz}}" {
		t.Fatalf("got %q", got)
	}
}
