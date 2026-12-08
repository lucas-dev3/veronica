package providers

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/ui"
)

// knownModels are offered for every claude-code and api account, before the
// models discovered from the provider and the account's own Models.
var knownModels = []string{"claude-fable-5-2", "claude-opus-5-5", "claude-sonnet-5-5", "claude-haiku-5-5"}

// claudeAliases are the model aliases the claude program accepts; offered
// only for claude-code accounts.
var claudeAliases = []string{"opus", "sonnet", "haiku"}

// DefaultModelID is the model-list id of the claude-code option "the
// program's own default model" (an empty model in ModelChoice). It is not a
// valid model id, so it can never clash with one.
const DefaultModelID = "(padrão)"

// Sources of a ModelEntry.
const (
	SourceDefault  = "padrão"
	SourceKnown    = "conhecido"
	SourceProvider = "provedor"
	SourceExtra    = "extra"
)

// CatalogModel is one model discovered from the account's provider. The
// texts come from outside: SetCatalog sanitizes them and Open refuses
// unsafe ones.
type CatalogModel struct {
	ID          string `yaml:"id"`
	Name        string `yaml:"name,omitempty"`
	Description string `yaml:"description,omitempty"`
}

// ModelEntry is one model of an account's merged list. Source is
// SourceDefault, SourceKnown, SourceProvider or SourceExtra; Enabled is false
// when the id is in the account's Disabled list.
type ModelEntry struct {
	ID          string
	Name        string
	Description string
	Enabled     bool
	Source      string
}

// ModelChoice is one selectable (account, model) pair. Provider is the
// account id and Kind its kind (spelled like the agent backend it maps to);
// an empty Model means the program's own default model.
type ModelChoice struct {
	Provider string
	Kind     Kind
	Model    string
	Label    string
}

// modelIDOK reports whether id is a valid model id for an account of kind
// k: the rule of agentdef.CheckModel for the backend the kind maps to, plus
// non-empty, at most maxModelRunes runes and nothing ui.SafeText would change.
func modelIDOK(k Kind, id string) bool {
	return id != "" && id != DefaultModelID && !hasControl(id) &&
		utf8.RuneCountInString(id) <= maxModelRunes &&
		agentdef.CheckModel(string(k), id) == nil
}

func modelTextOK(s string) bool {
	return !hasControl(s) && utf8.RuneCountInString(s) <= maxModelTextRunes
}

// validateModelLists checks an account's catalog and disabled list. A
// disabled id may also be DefaultModelID or one of the account's extras (so
// any listed model can be switched off). Messages name the field, never a
// value.
func validateModelLists(k Kind, extras []string, catalog []CatalogModel, disabled []string) error {
	if len(catalog) > maxListModels {
		return FieldErr{"models", fmt.Sprintf("catalog: mais de %d modelos", maxListModels)}
	}
	seen := map[string]bool{}
	for _, c := range catalog {
		if !modelIDOK(k, c.ID) {
			return FieldErr{"models", "catalog: id de modelo inválido"}
		}
		if seen[c.ID] {
			return FieldErr{"models", "catalog: id repetido"}
		}
		seen[c.ID] = true
		if !modelTextOK(c.Name) || !modelTextOK(c.Description) {
			return FieldErr{"models", fmt.Sprintf("catalog: nome ou descrição inválidos (máximo %d caracteres, sem caracteres de controle)", maxModelTextRunes)}
		}
	}
	if len(disabled) > maxDisabled {
		return FieldErr{"models", fmt.Sprintf("disabled: mais de %d modelos", maxDisabled)}
	}
	extra := map[string]bool{}
	for _, m := range extras {
		extra[m] = true
	}
	seen = map[string]bool{}
	for _, d := range disabled {
		if d != DefaultModelID && !extra[d] && !modelIDOK(k, d) {
			return FieldErr{"models", "disabled: id de modelo inválido"}
		}
		if seen[d] {
			return FieldErr{"models", "disabled: id repetido"}
		}
		seen[d] = true
	}
	return nil
}

// pruneDisabled is the load-time repair of a disabled list: it drops ids
// that break the model rule of kind k and are not one of the account's extras
// (left behind by a hand edit, e.g. an extra removed from models), and folds
// repeated ids, keeping the first. Ids valid by the rule stay even when no
// longer listed: a model that vanishes and comes back stays disabled. An
// empty result is nil, so the field stays absent from the file.
func pruneDisabled(k Kind, extras, disabled []string) []string {
	extra := map[string]bool{}
	for _, m := range extras {
		extra[m] = true
	}
	var out []string
	seen := map[string]bool{}
	for _, d := range disabled {
		if seen[d] || (d != DefaultModelID && !extra[d] && !modelIDOK(k, d)) {
			continue
		}
		seen[d] = true
		out = append(out, d)
	}
	return out
}

// cleanModelText makes provider text safe to store and show: one line,
// escaped by ui.SafeText, trimmed and cut to maxModelTextRunes runes.
func cleanModelText(s string) string {
	s = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' || r == '\r' {
			return ' '
		}
		return r
	}, s)
	s = strings.TrimSpace(ui.SafeText(s))
	if utf8.RuneCountInString(s) > maxModelTextRunes {
		s = strings.TrimSpace(string([]rune(s)[:maxModelTextRunes]))
	}
	return s
}

// modelsOf merges the model list of account a: for claude-code the default
// option, then the known models and aliases; for api the known models (only
// those in its catalog when it has one); then
// the discovered catalog, then the extras. Ids are never repeated: a
// discovered model takes over a known one's name and source in place.
func modelsOf(a Account) []ModelEntry {
	var out []ModelEntry
	idx := map[string]int{}
	add := func(e ModelEntry) {
		if _, ok := idx[e.ID]; ok {
			return
		}
		idx[e.ID] = len(out)
		out = append(out, e)
	}
	if a.Kind == KindClaudeCode {
		add(ModelEntry{ID: DefaultModelID, Name: "padrão do Claude Code", Source: SourceDefault})
	}
	// An api account whose list came from the API lists only the known
	// models the API serves; without one, veronica's known list stands in.
	served := map[string]bool{}
	for _, c := range a.Catalog {
		served[c.ID] = true
	}
	if a.Kind == KindClaudeCode || a.Kind == KindAPI {
		for _, m := range knownModels {
			if a.Kind == KindAPI && len(a.Catalog) > 0 && !served[m] {
				continue
			}
			add(ModelEntry{ID: m, Source: SourceKnown})
		}
	}
	if a.Kind == KindClaudeCode {
		for _, m := range claudeAliases {
			add(ModelEntry{ID: m, Name: "alias: " + m, Source: SourceKnown})
		}
	}
	for _, c := range a.Catalog {
		if i, ok := idx[c.ID]; ok {
			if out[i].Source == SourceKnown {
				if c.Name != "" {
					out[i].Name = c.Name
				}
				out[i].Description = c.Description
				out[i].Source = SourceProvider
			}
			continue
		}
		add(ModelEntry{ID: c.ID, Name: c.Name, Description: c.Description, Source: SourceProvider})
	}
	for _, m := range a.Models {
		add(ModelEntry{ID: m, Source: SourceExtra})
	}
	off := map[string]bool{}
	for _, d := range a.Disabled {
		off[d] = true
	}
	for i := range out {
		out[i].Enabled = !off[out[i].ID]
	}
	return out
}

// Models returns the merged model list of the account id (see ModelEntry);
// ok is false for an unknown account.
func (r *Registry) Models(id string) ([]ModelEntry, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, a := range r.all() {
		if a.ID == id {
			return modelsOf(a), true
		}
	}
	return nil, false
}

// Catalog lists the enabled choices of every usable account (claude-code and
// api; codex stays out until it is supported). In a claude-code account the
// default option, when enabled, comes first: the empty model, labeled
// "<account> · padrão do Claude Code". An account with every model disabled
// contributes nothing.
func (r *Registry) Catalog() []ModelChoice {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []ModelChoice
	for _, a := range r.all() {
		if a.Kind != KindClaudeCode && a.Kind != KindAPI {
			continue
		}
		for _, e := range modelsOf(a) {
			switch {
			case !e.Enabled:
			case e.ID == DefaultModelID:
				out = append(out, ModelChoice{Provider: a.ID, Kind: a.Kind, Label: a.Label + " · padrão do Claude Code"})
			default:
				out = append(out, ModelChoice{Provider: a.ID, Kind: a.Kind, Model: e.ID, Label: a.Label + " · " + e.ID})
			}
		}
	}
	return out
}

// updateModels replaces, in a copy of st, the model state of the account id
// through change, which gets the account (with its current model state) and
// returns its new Catalog, CatalogAt and Disabled.
func updateModels(st state, id string, change func(a Account) (Account, error)) (state, error) {
	for i, u := range st.user {
		if u.ID != id {
			continue
		}
		a, err := change(u)
		if err != nil {
			return state{}, err
		}
		user := append([]Account(nil), st.user...)
		user[i].Catalog, user[i].CatalogAt, user[i].Disabled = a.Catalog, a.CatalogAt, a.Disabled
		return state{user: user}, nil
	}
	return state{}, fmt.Errorf("conta %q não encontrada", id)
}

// SetDisabled replaces the ids switched off for the account id (duplicates
// are dropped; at most maxDisabled). Prefer SetEnabled for a page that shows
// only the current models: replacing would lose the stale ids. Ids follow the model rule of the
// account's kind; DefaultModelID and the account's extras are also accepted,
// and an id no longer listed is harmless. Refusals are FieldErr "models".
func (r *Registry) SetDisabled(id string, disabled []string) error {
	var d []string
	seen := map[string]bool{}
	for _, m := range disabled {
		if !seen[m] {
			seen[m] = true
			d = append(d, m)
		}
	}
	return r.mutateState(func(st state) (state, error) {
		return updateModels(st, id, func(a Account) (Account, error) {
			if err := validateModelLists(a.Kind, a.Models, nil, d); err != nil {
				return Account{}, err
			}
			a.Disabled = d
			return a, nil
		})
	})
}

// MsgUnknownModel is SetEnabled's refusal of an id that is not in Models.
const MsgUnknownModel = "modelo desconhecido nesta conta"

// SetEnabled switches the given models of the account id on (true) or off
// (false), starting from the account's current disabled list inside the
// writer lock: ids not in enabled keep their state, stale disabled ids (no
// longer listed) are preserved, newly disabled ids are appended in the order
// of Models and the list keeps its order otherwise. Every key must be an id
// of Models(id); an unknown one refuses the whole change (FieldErr
// "models"), as does going over maxDisabled.
func (r *Registry) SetEnabled(id string, enabled map[string]bool) error {
	return r.mutateState(func(st state) (state, error) {
		return updateModels(st, id, func(a Account) (Account, error) {
			listed := modelsOf(a)
			known := map[string]bool{}
			for _, e := range listed {
				known[e.ID] = true
			}
			for m := range enabled {
				if !known[m] {
					return Account{}, FieldErr{"models", MsgUnknownModel}
				}
			}
			var next []string
			off := map[string]bool{}
			for _, d := range a.Disabled {
				if on, ok := enabled[d]; ok && on {
					continue
				}
				off[d] = true
				next = append(next, d)
			}
			for _, e := range listed {
				if on, ok := enabled[e.ID]; ok && !on && !off[e.ID] {
					off[e.ID] = true
					next = append(next, e.ID)
				}
			}
			if err := validateModelLists(a.Kind, a.Models, nil, next); err != nil {
				return Account{}, err
			}
			a.Disabled = next
			return a, nil
		})
	})
}

// SetCatalog replaces the models discovered for the account id, taken at
// time at (stored in UTC), and returns how many ids entered and left the catalog. Entries
// with an invalid id, repeated ids and DefaultModelID are dropped; names and
// descriptions are sanitized and cut; at most maxListModels are kept. The
// disabled list is not touched: a model that leaves and comes back keeps its
// switch, and a new model enters enabled.
func (r *Registry) SetCatalog(id string, models []CatalogModel, at time.Time) (added, removed int, err error) {
	err = r.mutateState(func(st state) (state, error) {
		return updateModels(st, id, func(a Account) (Account, error) {
			var next []CatalogModel
			seen := map[string]bool{}
			for _, m := range models {
				if len(next) == maxListModels {
					break
				}
				if seen[m.ID] || !modelIDOK(a.Kind, m.ID) {
					continue
				}
				seen[m.ID] = true
				next = append(next, CatalogModel{ID: m.ID, Name: cleanModelText(m.Name), Description: cleanModelText(m.Description)})
			}
			old := map[string]bool{}
			for _, c := range a.Catalog {
				old[c.ID] = true
			}
			added, removed = 0, 0
			for _, c := range next {
				if !old[c.ID] {
					added++
				}
			}
			for o := range old {
				if !seen[o] {
					removed++
				}
			}
			a.Catalog, a.CatalogAt = next, at.UTC()
			return a, nil
		})
	})
	if err != nil {
		return 0, 0, err
	}
	return added, removed, nil
}

// ValidModelID reports whether id may be stored as a model id of an account
// of kind k (the same rule Open and SetCatalog apply).
func ValidModelID(k Kind, id string) bool { return modelIDOK(k, id) }

// CleanModelText makes provider text (a model name or description) safe to
// store and show, the way SetCatalog does.
func CleanModelText(s string) string { return cleanModelText(s) }
