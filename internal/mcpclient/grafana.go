package mcpclient

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"
	"unicode"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// KindGrafana is the "tipo" of a Grafana entry of mcp.yaml. An entry without
// one is Atlassian.
const KindGrafana = "grafana"

// GrafanaReadTools is what a Grafana account exposes, when the program
// offers it as read-only. The generic grafana_api_request stays out.
var GrafanaReadTools = []string{
	"search_dashboards",
	"get_dashboard_summary",
	"get_dashboard_panel_queries",
	"get_dashboard_property",
	"list_datasources",
	"get_datasource",
	"query_prometheus",
	"list_prometheus_metric_names",
	"list_prometheus_label_names",
	"list_prometheus_label_values",
	"query_loki_logs",
	"query_loki_stats",
	"list_loki_label_names",
	"list_loki_label_values",
	"alerting_rules_read",
	"alerting_silences_read",
	"get_annotations",
	"generate_deeplink",
}

const (
	// grafanaMCPVersion is the release uvx runs, the one tested here.
	grafanaMCPVersion = "2.2.0"
	// grafanaFetchTimeout is the handshake budget when uvx may still have
	// to download the program.
	grafanaFetchTimeout = 5 * time.Minute
	maxTokenLen         = 4096
)

// grafanaEnv are the only variables of Veronica's environment the program
// gets, besides the address and the token.
var grafanaEnv = []string{
	"PATH", "HOME", "TMPDIR", "XDG_CACHE_HOME", "XDG_DATA_HOME", "UV_CACHE_DIR",
	"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "no_proxy",
	"SSL_CERT_FILE", "SSL_CERT_DIR",
}

// GrafanaURL checks and normalizes the address of a Grafana: http or https,
// with a host and maybe a path, nothing else.
func GrafanaURL(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Host == "" ||
		u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.ContainsFunc(s, unicode.IsSpace) {
		return "", errors.New("endereço inválido: use por exemplo https://empresa.grafana.net")
	}
	return strings.TrimRight(s, "/"), nil
}

// SetToken stores the service account token of the Grafana account name,
// bound to its current address.
func (c *Client) SetToken(name, token string) error {
	srv, _, err := c.lookup(name)
	if err != nil {
		return err
	}
	if srv.Kind != KindGrafana {
		return fmt.Errorf("mcp: %s não usa token; faça o login", name)
	}
	token = strings.TrimSpace(token)
	if token == "" || len(token) > maxTokenLen || strings.ContainsFunc(token, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return errors.New("mcp: token inválido")
	}
	return c.store().put(name, tokenRecord{URL: srv.URL, AccessToken: token})
}

// findGrafanaMCP is the installed mcp-grafana, or uvx running the tested
// release.
func findGrafanaMCP(look func(string) (string, error)) (string, []string, error) {
	if p, err := look("mcp-grafana"); err == nil {
		return p, nil, nil
	}
	if p, err := look("uvx"); err == nil {
		return p, []string{"mcp-grafana@" + grafanaMCPVersion}, nil
	}
	return "", nil, errors.New("mcp: instale o mcp-grafana ou o uv (uvx)")
}

// connectGrafana checks the token against Grafana itself (the program starts
// and lists its tools with any token) and starts mcp-grafana read-only over
// stdio. Address and token go in the environment, never in the arguments.
func (c *Client) connectGrafana(ctx context.Context, srv Server) (*Session, error) {
	rec, ok, err := c.store().get(srv.Name)
	if err != nil {
		return nil, err
	}
	if !ok || rec.AccessToken == "" || rec.URL != srv.URL {
		return nil, fmt.Errorf("%w: %s não tem token", ErrNoLogin, srv.Name)
	}
	if err := c.checkGrafanaToken(ctx, srv, rec.AccessToken); err != nil {
		return nil, err
	}
	find := c.grafanaCommand
	if find == nil {
		find = func() (string, []string, error) { return findGrafanaMCP(exec.LookPath) }
	}
	prog, args, err := find()
	if err != nil {
		return nil, err
	}
	budget := connectTimeout
	if len(args) > 0 {
		budget = grafanaFetchTimeout
	}
	// Not CommandContext: the process lives as long as the session, and
	// closing the session ends it.
	cmd := exec.Command(prog, append(args, "-t", "stdio", "--disable-write")...)
	for _, k := range grafanaEnv {
		if v, ok := os.LookupEnv(k); ok {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
	}
	cmd.Env = append(cmd.Env, "GRAFANA_URL="+srv.URL, "GRAFANA_SERVICE_ACCOUNT_TOKEN="+rec.AccessToken)
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	client := mcp.NewClient(&mcp.Implementation{Name: "veronica", Version: "1"}, nil)
	cs, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		return nil, fmt.Errorf("mcp: iniciando o mcp-grafana de %s: %s", srv.Name, safeError(err))
	}
	var list []*mcp.Tool
	for t, err := range cs.Tools(ctx, nil) {
		if err != nil {
			cs.Close()
			return nil, fmt.Errorf("mcp: listando as ferramentas de %s: %s", srv.Name, safeError(err))
		}
		list = append(list, t)
	}
	return &Session{name: srv.Name, cs: cs, tools: list, allowed: GrafanaReadTools}, nil
}

// checkGrafanaToken asks Grafana for one dashboard. Its errors hold neither
// the token nor the response.
func (c *Client) checkGrafanaToken(ctx context.Context, srv Server, token string) error {
	ctx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/search?limit=1", nil)
	if err != nil {
		return fmt.Errorf("mcp: endereço de %s inválido", srv.Name)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := c.httpClient().Do(req)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return fmt.Errorf("mcp: conectando a %s: %w", srv.Name, err)
		}
		return fmt.Errorf("mcp: o Grafana de %s não respondeu", srv.Name)
	}
	resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return fmt.Errorf("%w: o Grafana de %s recusou o token", ErrNoLogin, srv.Name)
	case resp.StatusCode != http.StatusOK:
		return fmt.Errorf("mcp: o Grafana de %s respondeu %d; confira o endereço e o papel do token", srv.Name, resp.StatusCode)
	}
	return nil
}
