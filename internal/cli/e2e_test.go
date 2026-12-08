package cli

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"sync"
	"testing"
)

// fakeAPI is a Messages API stand-in: it records each request body and
// answers with the next canned list of SSE event payloads.
type fakeAPI struct {
	mu      sync.Mutex
	bodies  [][]byte
	replies [][]string
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	i := len(f.bodies)
	f.bodies = append(f.bodies, b)
	f.mu.Unlock()
	if r.URL.Path != "/v1/messages" || i >= len(f.replies) {
		http.Error(w, `{"type":"error","error":{"type":"invalid_request_error","message":"unexpected"}}`, 400)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	for _, data := range f.replies[i] {
		var ev struct{ Type string }
		_ = json.Unmarshal([]byte(data), &ev)
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Type, data)
	}
}

func sseReply(block string, deltas []string, stop string) []string {
	ev := []string{
		`{"type":"message_start","message":{"id":"msg","type":"message","role":"assistant","content":[],"model":"m","stop_reason":null,"usage":{"input_tokens":1,"output_tokens":1}}}`,
		`{"type":"content_block_start","index":0,"content_block":` + block + `}`,
	}
	for _, d := range deltas {
		ev = append(ev, `{"type":"content_block_delta","index":0,"delta":`+d+`}`)
	}
	return append(ev,
		`{"type":"content_block_stop","index":0}`,
		fmt.Sprintf(`{"type":"message_delta","delta":{"stop_reason":%q,"stop_sequence":null},"usage":{"output_tokens":1}}`, stop),
		`{"type":"message_stop"}`)
}

func sseTextReply(s string) []string {
	b, _ := json.Marshal(s)
	return sseReply(`{"type":"text","text":""}`, []string{`{"type":"text_delta","text":` + string(b) + `}`}, "end_turn")
}

func readJSONL(t *testing.T, path string) []map[string]any {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out []map[string]any
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		var m map[string]any
		if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		out = append(out, m)
	}
	return out
}
