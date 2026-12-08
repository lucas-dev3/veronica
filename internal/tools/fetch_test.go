package tools

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode/utf8"
)

func fetchJSON(url string) json.RawMessage {
	b, _ := json.Marshal(map[string]string{"url": url})
	return b
}

func TestFetch_ReturnsTextFromHTML(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write([]byte(`<html><head><style>p{color:red}</style><script>var secret=1;</script></head><body><p>Hello &amp; welcome</p><p>second</p></body></html>`))
	}))
	defer srv.Close()
	out, err := NewFetch(srv.Client()).Run(context.Background(), fetchJSON(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Hello & welcome") || !strings.Contains(out, "second") {
		t.Fatalf("out = %q", out)
	}
	if strings.Contains(out, "secret") || strings.Contains(out, "color:red") || strings.Contains(out, "<p>") {
		t.Fatalf("out = %q", out)
	}
}

func TestFetch_FollowsRedirectAndReturnsPlainText(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/a", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/b", http.StatusFound) })
	mux.HandleFunc("/b", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		w.Write([]byte("<b>raw</b>"))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	out, err := NewFetch(srv.Client()).Run(context.Background(), fetchJSON(srv.URL+"/a"))
	if err != nil || out != "<b>raw</b>" {
		t.Fatalf("out=%q err=%v", out, err)
	}
}

func TestFetch_RejectsNonHTTPScheme(t *testing.T) {
	for _, u := range []string{"file:///etc/passwd", "ftp://x/y", "nonsense", ""} {
		if _, err := NewFetch(http.DefaultClient).Run(context.Background(), fetchJSON(u)); err == nil {
			t.Fatalf("%q: expected error", u)
		}
	}
}

func TestFetch_HTTPErrorStatusIsError(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	if _, err := NewFetch(srv.Client()).Run(context.Background(), fetchJSON(srv.URL)); err == nil || !strings.Contains(err.Error(), "404") {
		t.Fatalf("err = %v", err)
	}
}

func TestFetch_TruncatesOver100KB(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		w.Write([]byte(strings.Repeat("é", 120*1024)))
	}))
	defer srv.Close()
	out, err := NewFetch(srv.Client()).Run(context.Background(), fetchJSON(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "truncated") || len(out) > 100*1024+512 {
		t.Fatalf("len=%d", len(out))
	}
	if strings.ContainsRune(out, '�') {
		t.Fatal("split rune")
	}
}

func TestShellAndFetch_InvalidJSONInputIsError(t *testing.T) {
	for _, tl := range []Tool{NewShell("", 0), NewFetch(http.DefaultClient)} {
		for _, in := range []string{`not json`, `{}`, `{"command":5,"url":5}`} {
			if _, err := tl.Run(context.Background(), json.RawMessage(in)); err == nil {
				t.Fatalf("%s %q: expected error", tl.Name(), in)
			}
		}
	}
}

func TestDefaultRegistry_NamesMatchDefaultNames(t *testing.T) {
	got := NewDefaultRegistry("").Names()
	want := DefaultNames()
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("got %v want %v", got, want)
	}
}

func serve(ct, body string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", ct)
		w.Write([]byte(body))
	}))
}

func TestFetch_TruncationDoesNotSplitMultiByteRune(t *testing.T) {
	srv := serve("text/plain", "aa"+strings.Repeat("€", 40000))
	defer srv.Close()
	out, err := NewFetch(srv.Client()).Run(context.Background(), fetchJSON(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	i := strings.Index(out, "\n[warning")
	if i < 0 || !utf8.ValidString(out[:i]) {
		t.Fatalf("warning idx %d, valid=%v", i, utf8.ValidString(out))
	}
}

func TestFetch_HTMLLowercaseLengthChangeDoesNotPanic(t *testing.T) {
	// Kelvin sign and U+0130 shrink under strings.ToLower.
	srv := serve("text/html", "KKİ<p>hello</p><script>bad()</script><p>world</p>")
	defer srv.Close()
	out, err := NewFetch(srv.Client()).Run(context.Background(), fetchJSON(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "hello") || !strings.Contains(out, "world") || strings.Contains(out, "bad") {
		t.Fatalf("out = %q", out)
	}
}

func TestFetch_HTMLInvalidUTF8BeforeScript(t *testing.T) {
	srv := serve("text/html", "\xff\xff\xff<SCRIPT>bad()</SCRIPT><p>good</p>")
	defer srv.Close()
	out, err := NewFetch(srv.Client()).Run(context.Background(), fetchJSON(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "good") || strings.Contains(out, "bad") {
		t.Fatalf("out = %q", out)
	}
}
