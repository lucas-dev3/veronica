package cli

import (
	"strings"

	"github.com/lucas-dev3/veronica/internal/providers"
	"github.com/lucas-dev3/veronica/internal/tui"
	usagelog "github.com/lucas-dev3/veronica/internal/usage"
)

// screenUsage is the screen's Options.Usage: the accounts (the saved ones in
// their order, a codex one only with history, then the ids only the history
// knows, as removed), the usage files and the account to open on: the one of
// agent, else the default claude-code account, else the first. A file that
// cannot be read becomes Problem; the other is still returned.
func screenUsage(d Deps) func(agent string) tui.UsageData {
	return func(agent string) tui.UsageData {
		store := d.usageStore()
		var problems []string
		recs, err := store.Load()
		if err != nil {
			problems = append(problems, "histórico de uso: "+oneLine(err.Error()))
			recs = []usagelog.Record{}
		}
		limits, err := store.Limits()
		if err != nil {
			problems = append(problems, "limites: "+oneLine(err.Error()))
			limits = map[string]usagelog.Limits{}
		}

		used := map[string]bool{}
		for _, r := range recs {
			used[r.Account] = true
		}
		reg := d.registry()
		var saved []providers.Account
		if reg != nil {
			saved = reg.List()
		}
		out := tui.UsageData{Records: recs, Limits: limits, Problem: strings.Join(problems, " · ")}
		known := map[string]bool{}
		for _, a := range saved {
			known[a.ID] = true
			if a.Kind == providers.KindCodex && !used[a.ID] {
				continue
			}
			out.Accounts = append(out.Accounts, tui.UsageAccount{ID: a.ID, Label: a.Label, Kind: string(a.Kind)})
		}
		for _, r := range recs {
			if r.Account == "" || known[r.Account] {
				continue
			}
			known[r.Account] = true
			out.Accounts = append(out.Accounts, tui.UsageAccount{ID: r.Account, Label: r.Account, Kind: r.Kind, Removed: true})
		}

		var candidates []string
		if agent != "" {
			if def, err := d.Agents.Load(agent); err == nil {
				if a, err := ResolveAccount(reg, def); err == nil {
					candidates = append(candidates, a.ID)
				}
			}
		}
		if reg != nil {
			candidates = append(candidates, reg.Default(providers.KindClaudeCode).ID)
		}
		for _, id := range candidates {
			for _, a := range out.Accounts {
				if id != "" && a.ID == id {
					out.Current = id
					return out
				}
			}
		}
		if len(out.Accounts) > 0 {
			out.Current = out.Accounts[0].ID
		}
		return out
	}
}
