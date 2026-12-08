package agentdef

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func boolPtr(b bool) *bool { return &b }

// MSG-30: an agent without the fields talks, and does not manage.
func TestMessagingFields_AbsentDefaults(t *testing.T) {
	dir := t.TempDir()
	yml := "name: velho\ndescription: d\ninstructions: x\nmodel: m\ntools: []\nworkdir: \"\"\n"
	if err := os.WriteFile(filepath.Join(dir, "velho.yaml"), []byte(yml), 0o644); err != nil {
		t.Fatal(err)
	}
	d, err := Store{Dir: dir}.Load("velho")
	if err != nil {
		t.Fatal(err)
	}
	if d.FalaComAgentes != nil {
		t.Errorf("FalaComAgentes = %v, want nil", *d.FalaComAgentes)
	}
	if !d.EffectiveFala() {
		t.Error("EffectiveFala() = false, want true for an absent field")
	}
	if d.GerenciaAgentes {
		t.Error("GerenciaAgentes = true, want false for an absent field")
	}
}

func TestEffectiveFala(t *testing.T) {
	tests := []struct {
		name string
		in   *bool
		want bool
	}{
		{"nil is on", nil, true},
		{"true", boolPtr(true), true},
		{"false", boolPtr(false), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := Definition{FalaComAgentes: tt.in}
			if got := d.EffectiveFala(); got != tt.want {
				t.Errorf("EffectiveFala() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestMessagingFields_SaveLoadRoundTrip(t *testing.T) {
	tests := []struct {
		name       string
		fala       *bool
		gerencia   bool
		wantFala   bool
		wantInYAML []string
		notInYAML  []string
	}{
		{"fala false and gerencia true", boolPtr(false), true, false,
			[]string{"fala_com_agentes: false", "gerencia_agentes: true"}, nil},
		{"fala true explicit", boolPtr(true), false, true,
			[]string{"fala_com_agentes: true"}, []string{"gerencia_agentes"}},
		{"defaults write nothing", nil, false, true,
			nil, []string{"fala_com_agentes", "gerencia_agentes"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			s := Store{Dir: dir}
			in := Definition{Name: "dev", Instructions: "x", FalaComAgentes: tt.fala, GerenciaAgentes: tt.gerencia}
			if err := in.Validate(nil); err != nil {
				t.Fatalf("Validate: %v", err)
			}
			if err := s.Save(in); err != nil {
				t.Fatal(err)
			}
			raw, err := os.ReadFile(filepath.Join(dir, "dev.yaml"))
			if err != nil {
				t.Fatal(err)
			}
			for _, w := range tt.wantInYAML {
				if !strings.Contains(string(raw), w) {
					t.Errorf("yaml missing %q:\n%s", w, raw)
				}
			}
			for _, n := range tt.notInYAML {
				if strings.Contains(string(raw), n) {
					t.Errorf("yaml must not contain %q:\n%s", n, raw)
				}
			}
			got, err := s.Load("dev")
			if err != nil {
				t.Fatal(err)
			}
			if got.EffectiveFala() != tt.wantFala {
				t.Errorf("EffectiveFala() = %v, want %v", got.EffectiveFala(), tt.wantFala)
			}
			if (got.FalaComAgentes == nil) != (tt.fala == nil) {
				t.Errorf("FalaComAgentes nil-ness changed: got %v want %v", got.FalaComAgentes, tt.fala)
			}
			if got.GerenciaAgentes != tt.gerencia {
				t.Errorf("GerenciaAgentes = %v, want %v", got.GerenciaAgentes, tt.gerencia)
			}
		})
	}
}

// MSG-34: loading an old file never rewrites it.
func TestMessagingFields_OldFileUntouchedByLoadAndList(t *testing.T) {
	dir := t.TempDir()
	yml := []byte("name: velho\ndescription: d\ninstructions: |\n  x\n  y\nmodel: m\ntools: [shell]\nworkdir: \"\"\n")
	f := filepath.Join(dir, "velho.yaml")
	if err := os.WriteFile(f, yml, 0o644); err != nil {
		t.Fatal(err)
	}
	s := Store{Dir: dir}
	if _, err := s.Load("velho"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.List(); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(f)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, yml) {
		t.Errorf("file changed:\n got %q\nwant %q", got, yml)
	}
}
