package voice

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var body = strings.Repeat("modelo", 50_000)

func sum(s string) string {
	h := sha1.Sum([]byte(s))
	return hex.EncodeToString(h[:])
}

// served is a Service whose only model "m" is served by handler.
func served(t *testing.T, hash string, handler http.HandlerFunc) (*Service, Config) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	_, c := env(t, nil, nil)
	c.BaseURL, c.Client = srv.URL, srv.Client()
	c.Models = []Model{{ID: "m", File: "ggml-m.bin", SHA1: hash, Size: int64(len(body))}}
	s := NewService(c)
	t.Cleanup(s.Close)
	return s, c
}

func whole(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/ggml-m.bin" {
		http.NotFound(w, r)
		return
	}
	fmt.Fprint(w, body)
}

func files(t *testing.T, dir string) (names []string) {
	t.Helper()
	list, _ := os.ReadDir(dir)
	for _, e := range list {
		names = append(names, e.Name())
	}
	return names
}

func TestDownloadOK(t *testing.T) {
	s, c := served(t, sum(body), whole)
	var done, total int64
	if err := s.Download(context.Background(), "m", func(d, n int64) { done, total = d, n }); err != nil {
		t.Fatal(err)
	}
	if done != int64(len(body)) || total != done {
		t.Fatalf("progresso %d/%d", done, total)
	}
	if got := files(t, c.ModelsDir); len(got) != 1 || s.Status().ModelPath != filepath.Join(c.ModelsDir, "ggml-m.bin") {
		t.Fatalf("%v %+v", got, s.Status())
	}
}

func TestDownloadFailures(t *testing.T) {
	for name, h := range map[string]http.HandlerFunc{
		"hash": func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "outra coisa") },
		"404":  func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) },
		"curto": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Length", "1000000")
			fmt.Fprint(w, "pouco")
		},
	} {
		s, c := served(t, sum(body), h)
		if err := s.Download(context.Background(), "m", nil); err == nil {
			t.Errorf("%s: sem erro", name)
		}
		if got := files(t, c.ModelsDir); len(got) != 0 || s.Status().ModelPath != "" {
			t.Errorf("%s: sobrou %v", name, got)
		}
	}
	s, _ := served(t, sum(body), whole)
	if err := s.Download(context.Background(), "outro", nil); err == nil {
		t.Error("id desconhecido")
	}
}

// hold serves half of the body and then waits for the client to give up.
func hold(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Length", fmt.Sprint(len(body)))
	fmt.Fprint(w, body[:len(body)/2])
	w.(http.Flusher).Flush()
	<-r.Context().Done()
}

func TestDownloadCancelAndSecond(t *testing.T) {
	s, c := served(t, sum(body), hold)
	ctx, cancel := context.WithCancel(context.Background())
	started := make(chan struct{})
	var once bool
	res := make(chan error)
	go func() {
		res <- s.Download(ctx, "m", func(int64, int64) {
			if !once {
				once = true
				close(started)
			}
		})
	}()
	<-started
	if err := s.Download(context.Background(), "m", nil); !errors.Is(err, ErrDownloading) {
		t.Fatalf("segundo download: %v", err)
	}
	cancel()
	if err := <-res; !errors.Is(err, context.Canceled) {
		t.Fatalf("%v", err)
	}
	if got := files(t, c.ModelsDir); len(got) != 0 {
		t.Fatalf("sobrou %v", got)
	}
}

func TestDownloadClose(t *testing.T) {
	s, c := served(t, sum(body), hold)
	started := make(chan struct{}, 1)
	res := make(chan error)
	go func() {
		res <- s.Download(context.Background(), "m", func(int64, int64) {
			select {
			case started <- struct{}{}:
			default:
			}
		})
	}()
	<-started
	s.Close()
	// Close returns with the partial file already gone.
	if got := files(t, c.ModelsDir); len(got) != 0 {
		t.Fatalf("sobrou %v", got)
	}
	if err := <-res; err == nil {
		t.Fatal("sem erro")
	}
}

func TestDownloadKeepsOldOnFailure(t *testing.T) {
	s, c := served(t, sum(body), func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "ruim") })
	old := write(t, filepath.Join(c.ModelsDir, "ggml-m.bin"), "antigo", 0o644)
	if err := s.Download(context.Background(), "m", nil); err == nil {
		t.Fatal("sem erro")
	}
	if got, _ := os.ReadFile(old); string(got) != "antigo" {
		t.Fatalf("%q", got)
	}
}
