package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"strings"
)

const (
	maxFetchBytes = 100 * 1024
	// HTML is stripped to text before the 100 KB cut, so read more raw bytes.
	maxFetchRawHTML = 2 * 1024 * 1024
)

type fetch struct{ client *http.Client }

// NewFetch returns the `fetch_url` tool, which GETs http/https URLs using client.
func NewFetch(client *http.Client) Tool {
	if client == nil {
		client = &http.Client{Timeout: defaultFetchTimeout}
	}
	return fetch{client}
}

func (fetch) Name() string { return "fetch_url" }
func (fetch) Description() string {
	return "Fetch an http or https URL. HTML pages are reduced to their text. Output is truncated at 100 KB."
}
func (fetch) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"url":{"type":"string","description":"http or https URL"}},"required":["url"]}`)
}

func (t fetch) Run(ctx context.Context, input json.RawMessage) (string, error) {
	var in struct {
		URL string `json:"url"`
	}
	if err := decode("fetch_url", input, &in); err != nil {
		return "", err
	}
	if in.URL == "" {
		return "", errors.New("fetch_url: missing required field \"url\"")
	}
	u, err := url.Parse(in.URL)
	if err != nil {
		return "", fmt.Errorf("fetch_url: invalid url: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", fmt.Errorf("fetch_url: unsupported scheme %q; only http and https are allowed", u.Scheme)
	}
	if u.Host == "" {
		return "", errors.New("fetch_url: url has no host")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return "", fmt.Errorf("fetch_url: %w", err)
	}
	req.Header.Set("User-Agent", "github.com/lucas-dev3/veronica/0.1")
	resp, err := t.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("fetch_url: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return "", fmt.Errorf("fetch_url: %s returned HTTP %s", in.URL, resp.Status)
	}

	ct := resp.Header.Get("Content-Type")
	limit := int64(maxFetchBytes)
	isHTML := strings.Contains(strings.ToLower(ct), "html")
	if isHTML {
		limit = maxFetchRawHTML
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return "", fmt.Errorf("fetch_url: reading body: %w", err)
	}
	rawTruncated := int64(len(body)) > limit
	if rawTruncated {
		body = body[:limit]
	}
	text := body
	if isHTML {
		text = []byte(htmlToText(string(body)))
	}
	cut := truncateUTF8(text, maxFetchBytes)
	if rawTruncated {
		cut = trimPartialRune(cut)
	}
	out := string(cut)
	if rawTruncated || len(cut) < len(text) {
		out += "\n[warning: content truncated at 100 KB]"
	}
	return out, nil
}

var blockTags = map[string]bool{
	"p": true, "div": true, "br": true, "li": true, "tr": true, "h1": true, "h2": true,
	"h3": true, "h4": true, "h5": true, "h6": true, "section": true, "article": true,
	"header": true, "footer": true, "ul": true, "ol": true, "table": true, "pre": true,
}

// htmlToText drops tags and the contents of script/style, unescapes entities
// and collapses whitespace. It is a lenient scanner, not a full HTML parser.
func htmlToText(s string) string {
	var sb strings.Builder
	lower := asciiLower(s)
	i := 0
	for i < len(s) {
		lt := strings.IndexByte(s[i:], '<')
		if lt < 0 {
			sb.WriteString(s[i:])
			break
		}
		sb.WriteString(s[i : i+lt])
		i += lt
		if strings.HasPrefix(s[i:], "<!--") {
			end := strings.Index(s[i+4:], "-->")
			if end < 0 {
				break
			}
			i += 4 + end + 3
			continue
		}
		gt := strings.IndexByte(s[i:], '>')
		if gt < 0 {
			break
		}
		tag := lower[i+1 : i+gt]
		i += gt + 1
		name := strings.TrimPrefix(tag, "/")
		if k := strings.IndexAny(name, " \t\r\n/"); k >= 0 {
			name = name[:k]
		}
		if (name == "script" || name == "style") && !strings.HasPrefix(tag, "/") {
			end := strings.Index(lower[i:], "</"+name)
			if end < 0 {
				break
			}
			i += end
			if g := strings.IndexByte(s[i:], '>'); g >= 0 {
				i += g + 1
			} else {
				break
			}
			continue
		}
		if blockTags[name] {
			sb.WriteByte('\n')
		} else {
			sb.WriteByte(' ')
		}
	}
	text := html.UnescapeString(sb.String())
	var lines []string
	for _, ln := range strings.Split(text, "\n") {
		if f := strings.Join(strings.Fields(ln), " "); f != "" {
			lines = append(lines, f)
		}
	}
	return strings.Join(lines, "\n")
}

// asciiLower lowercases ASCII letters only, so the result has the same byte
// length as s and offsets computed on one are valid on the other.
func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}
