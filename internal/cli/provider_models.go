package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"time"

	"github.com/lucas-dev3/veronica/internal/claudecode"
	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/llm/anthropic"
	"github.com/lucas-dev3/veronica/internal/providers"
)

// ErrNoProviderList is returned for claude-code accounts: the claude program
// has no command that lists models, so their list is veronica's own.
var ErrNoProviderList = errors.New("o claude não lista modelos; a lista vem da Veronica")

// providerModelsTimeout bounds one listing (and kills the child); a
// variable so tests can shorten it.
var providerModelsTimeout = 15 * time.Second

// listModelsOptions are extra options of the Anthropic listing; tests point
// it at a local server. Nil means the SDK's real endpoint.
var listModelsOptions []anthropic.Option

// maxCodexModelsOutput caps what is read of `codex debug models`. The real
// list carries long instructions per model (about 70 KB each in codex-cli
// 0.167), so the cap leaves room for many more models; output that reaches
// it is an error, never parsed cut. The buffer lives only for the listing.
const maxCodexModelsOutput = 16 << 20

// maxProviderModels caps how many models one listing returns.
const maxProviderModels = 200

// Fixed messages of ProviderModels. They never carry program output,
// server replies or the key.
var (
	errModelsTimeout   = errors.New("tempo esgotado")
	errModelsCancelled = errors.New("atualização cancelada")
	errCodexNotFound   = errors.New("o codex não foi encontrado no PATH")
	errCodexBadPath    = errors.New("VERONICA_CODEX_PATH não aponta para um executável")
	errCodexInvalid    = errors.New("o codex devolveu uma lista inválida")
	errCodexTooBig     = errors.New("lista grande demais")
	errCodexFailed     = errors.New("o codex não conseguiu listar os modelos")
	errAPINoKey        = errors.New("chave da API não configurada")
	errAPIKeyRejected  = errors.New("a chave da API foi recusada")
	errAPIUnreachable  = errors.New("sem conexão com a API")
	errAPIFailed       = errors.New("a API respondeu erro")
)

// ProviderModels asks the account's provider which models it serves: codex
// through `codex debug models` (with the account's CODEX_HOME), api through
// the Anthropic models API (the key only goes to that API). Ids that are not
// valid model ids are dropped, names and descriptions are sanitized and at
// most 200 models are returned. It never touches the registry; errors are
// short fixed Portuguese texts. claude-code accounts get ErrNoProviderList.
func ProviderModels(ctx context.Context, d Deps, a providers.Account) ([]providers.CatalogModel, error) {
	if a.Kind == providers.KindClaudeCode {
		return nil, ErrNoProviderList
	}
	ctx, cancel := context.WithTimeout(ctx, providerModelsTimeout)
	defer cancel()
	switch a.Kind {
	case providers.KindCodex:
		return codexModels(ctx, d, a)
	case providers.KindAPI:
		return apiModels(ctx, d, a)
	}
	return nil, errors.New("tipo de conta desconhecido")
}

// modelsInterrupted maps a listing cut short by the timeout or the caller.
func modelsInterrupted(ctx context.Context) error {
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return errModelsTimeout
	case ctx.Err() != nil:
		return errModelsCancelled
	}
	return nil
}

func codexModels(ctx context.Context, d Deps, a providers.Account) ([]providers.CatalogModel, error) {
	bin, _, ok := findCodex(d)
	if !ok {
		if d.getenv()(codexPathEnvVar) != "" {
			return nil, errCodexBadPath
		}
		return nil, errCodexNotFound
	}
	stdout := claudecode.CappedBuffer{Max: maxCodexModelsOutput}
	err := runCodex(ctx, bin, codexEnv(d, a), &stdout, "debug", "models")
	if ierr := modelsInterrupted(ctx); ierr != nil {
		return nil, ierr
	}
	var exitErr *exec.ExitError
	switch {
	case errors.As(err, &exitErr):
		return nil, errCodexFailed
	case errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist):
		return nil, errCodexNotFound
	case err != nil:
		return nil, errCodexFailed
	}
	if stdout.Truncated() {
		return nil, errCodexTooBig
	}
	models := parseCodexModels(stdout.Bytes())
	if len(models) == 0 {
		return nil, errCodexInvalid
	}
	return models, nil
}

// parseCodexModels reads {"models":[{"slug","display_name","description",...}]}.
// Entries that are not objects or lack a valid slug are skipped; every
// valid slug is kept, whatever other fields (visibility, ...) say. Only the
// first JSON value is read, so text printed after it (warnings) is ignored;
// a reply that does not start with the object gives nil.
func parseCodexModels(out []byte) []providers.CatalogModel {
	var top struct {
		Models []json.RawMessage `json:"models"`
	}
	if json.NewDecoder(bytes.NewReader(out)).Decode(&top) != nil || top.Models == nil {
		return nil
	}
	var b catalogBuilder
	for _, raw := range top.Models {
		var e map[string]json.RawMessage
		if json.Unmarshal(raw, &e) != nil {
			continue
		}
		b.add(providers.KindCodex, jsonString(e["slug"]), jsonString(e["display_name"]), jsonString(e["description"]))
	}
	return b.models
}

// jsonString is raw's value when it is a JSON string, else "".
func jsonString(raw json.RawMessage) string {
	var s string
	if raw == nil || json.Unmarshal(raw, &s) != nil {
		return ""
	}
	return s
}

// catalogBuilder collects valid, distinct models with clean texts, up to
// maxProviderModels.
type catalogBuilder struct {
	models []providers.CatalogModel
	seen   map[string]bool
}

func (b *catalogBuilder) add(k providers.Kind, id, name, desc string) {
	if len(b.models) >= maxProviderModels || !providers.ValidModelID(k, id) || b.seen[id] {
		return
	}
	if b.seen == nil {
		b.seen = map[string]bool{}
	}
	b.seen[id] = true
	b.models = append(b.models, providers.CatalogModel{
		ID:          id,
		Name:        providers.CleanModelText(name),
		Description: providers.CleanModelText(desc),
	})
}

// apiModels lists with the account's own key (accountKey): the built-in
// account's missing config key keeps its short text, a user account
// without key gets accountKey's error. No request is made without a key.
func apiModels(ctx context.Context, d Deps, a providers.Account) ([]providers.CatalogModel, error) {
	key, err := accountKey(d, a)
	if err != nil {
		return nil, err
	}
	infos, err := anthropic.ListModels(ctx, key, listModelsOptions...)
	if ierr := modelsInterrupted(ctx); ierr != nil {
		return nil, ierr
	}
	switch {
	case errors.Is(err, anthropic.ErrKeyRejected):
		return nil, errAPIKeyRejected
	case errors.Is(err, anthropic.ErrUnreachable):
		return nil, errAPIUnreachable
	case err != nil:
		return nil, errAPIFailed
	}
	models := apiCatalog(infos)
	if len(models) == 0 {
		return nil, errAPIFailed
	}
	return models, nil
}

func apiCatalog(infos []llm.ModelInfo) []providers.CatalogModel {
	var b catalogBuilder
	for _, m := range infos {
		b.add(providers.KindAPI, m.ID, m.DisplayName, "")
	}
	return b.models
}
