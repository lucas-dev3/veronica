package tools

import (
	"reflect"
	"testing"
)

func TestRegistry_GetNamesSpecs(t *testing.T) {
	r := NewDefaultRegistry(t.TempDir())
	if _, ok := r.Get("read_file"); !ok {
		t.Fatal("read_file not registered")
	}
	if _, ok := r.Get("nope"); ok {
		t.Fatal("unexpected tool")
	}
	want := []string{"edit_file", "fetch_url", "read_file", "shell", "write_file"}
	if got := r.Names(); !reflect.DeepEqual(got, want) {
		t.Fatalf("Names = %v, want %v", got, want)
	}
	specs, err := r.Specs([]string{"read_file", "edit_file"})
	if err != nil || len(specs) != 2 || specs[0].Name != "read_file" || len(specs[0].Schema) == 0 {
		t.Fatalf("Specs = %+v, %v", specs, err)
	}
	if _, err := r.Specs([]string{"read_file", "bogus"}); err == nil {
		t.Fatal("expected error for unknown tool")
	}
}
