package session

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/lucas-dev3/veronica/internal/ask"
)

func pending() ask.Pending {
	return ask.Pending{Questions: []ask.Question{{Question: "Onde?", Options: []ask.Option{{Label: "a"}, {Label: "b"}}}},
		Waiting: []string{"x/y"}, At: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}
}

func qStore(t *testing.T) Store { return Store{Dir: filepath.Join(t.TempDir(), "sessions")} }

func TestQuestionRoundTrip(t *testing.T) {
	s := qStore(t)
	if _, ok, err := s.LoadQuestion("esp/bot"); ok || err != nil {
		t.Fatalf("vazio: %v %v", ok, err)
	}
	if err := s.SaveQuestion("esp/bot", pending()); err != nil {
		t.Fatal(err)
	}
	got, ok, err := s.LoadQuestion("esp/bot")
	if !ok || err != nil || !reflect.DeepEqual(got, pending()) {
		t.Fatalf("%+v %v %v", got, ok, err)
	}
	fi, err := os.Stat(filepath.Join(s.Dir, "esp", "bot.pergunta.json"))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("arquivo: %v %v", fi, err)
	}
	for range 2 {
		if err := s.RemoveQuestion("esp/bot"); err != nil {
			t.Fatal(err)
		}
	}
	if _, ok, _ := s.LoadQuestion("esp/bot"); ok {
		t.Fatal("não removeu")
	}
}

func TestQuestionCorrupt(t *testing.T) {
	s := qStore(t)
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, data := range []string{"lixo", `{"questions":[{"question":"q","options":[]}]}`, `{}`} {
		if err := os.WriteFile(filepath.Join(s.Dir, "bot.pergunta.json"), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, ok, err := s.LoadQuestion("bot"); ok || err == nil {
			t.Errorf("%q: ok=%v err=%v", data, ok, err)
		}
	}
}

func TestMoveCarriesQuestion(t *testing.T) {
	s := qStore(t)
	if err := s.SaveQuestion("bot", pending()); err != nil {
		t.Fatal(err)
	}
	if err := s.Move("bot", "esp/bot"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.LoadQuestion("esp/bot"); !ok {
		t.Fatal("não moveu")
	}
	if _, ok, _ := s.LoadQuestion("bot"); ok {
		t.Fatal("ficou no caminho antigo")
	}
}

func TestResetRemovesQuestion(t *testing.T) {
	s := qStore(t)
	if err := s.SaveQuestion("bot", pending()); err != nil {
		t.Fatal(err)
	}
	if err := s.Reset("bot"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.LoadQuestion("bot"); ok {
		t.Fatal("não removeu")
	}
}
