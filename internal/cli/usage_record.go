package cli

import (
	"fmt"
	"sync"
	"time"

	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/providers"
	agentrt "github.com/lucas-dev3/veronica/internal/runtime"
	"github.com/lucas-dev3/veronica/internal/ui"
	usagelog "github.com/lucas-dev3/veronica/internal/usage"
)

// usageStore is the usage history and limits files of the configuration; an
// empty path records nothing.
func (d Deps) usageStore() usagelog.Store {
	return usagelog.Store{Path: d.Config.UsagePath, LimitsPath: d.Config.LimitsPath}
}

// recordUsage appends one line with u, spent by agent on acct with model,
// timed now.
// It is called from claude's OnUsage, inside a turn: it never fails the turn
// (a failure is a warning on d.Err) and never panics.
func recordUsage(d Deps, acct providers.Account, agent, model string, u llm.Usage) {
	defer recoverUsage(d)
	r := usagelog.Record{At: time.Now(), Account: acct.ID, Agent: agent, Kind: string(acct.Kind), Model: model,
		Input: u.InputTokens, Output: u.OutputTokens, CacheRead: u.CacheReadTokens, CacheWrite: u.CacheWriteTokens,
		CostUSD: u.CostUSD}
	if err := d.usageStore().Append(r); err != nil {
		usageWarn(d, err)
	}
}

// recordTotals records the sum of the usage msgs carry (the flow
// generator's single reply; agent turns and steps use turnUsage). Nothing is
// recorded when no message reports tokens or cost (a Usage may hold only a
// duration).
func recordTotals(d Deps, acct providers.Account, model string, msgs []llm.Message) {
	t := llm.SumUsage(msgs)
	u := llm.Usage{InputTokens: t.Input, OutputTokens: t.Output, CacheReadTokens: t.CacheRead,
		CacheWriteTokens: t.CacheWrite, CostUSD: t.CostUSD}
	if t.Turns == 0 || u == (llm.Usage{}) {
		return
	}
	recordUsage(d, acct, "", model, u)
}

// turnUsage sums the usage of an api turn's model calls as the runtime
// reports them (Hooks.OnUsage): that includes the calls whose reply is not
// returned (an empty final reply, one the Sink refused). The runtime calls
// OnUsage from Run's goroutine, so no lock is needed.
type turnUsage struct{ u llm.Usage }

// hooks returns hk with an OnUsage that adds to s, then calls hk's own.
func (s *turnUsage) hooks(hk agentrt.Hooks) agentrt.Hooks {
	next := hk.OnUsage
	hk.OnUsage = func(u llm.Usage) {
		s.u.InputTokens += u.InputTokens
		s.u.OutputTokens += u.OutputTokens
		s.u.CacheReadTokens += u.CacheReadTokens
		s.u.CacheWriteTokens += u.CacheWriteTokens
		s.u.CostUSD += u.CostUSD
		if next != nil {
			next(u)
		}
	}
	return hk
}

// record writes one line with the sum, unless nothing was spent.
func (s *turnUsage) record(d Deps, acct providers.Account, agent, model string) {
	if s.u != (llm.Usage{}) {
		recordUsage(d, acct, agent, model, s.u)
	}
}

// recordLimits saves the rate-limit windows seen for acct, like recordUsage
// a warning on failure.
func recordLimits(d Deps, acct providers.Account, l usagelog.Limits) {
	defer recoverUsage(d)
	if err := d.usageStore().SaveLimits(acct.ID, l); err != nil {
		usageWarn(d, err)
	}
}

// usageOpts returns claude's OnUsage and OnLimits recording on acct; in
// claude-code mode these are the only source (the messages' Usage would
// count the turn twice).
func usageOpts(d Deps, acct providers.Account, agent, model string) (func(llm.Usage), func(usagelog.Limits)) {
	return func(u llm.Usage) { recordUsage(d, acct, agent, model, u) },
		func(l usagelog.Limits) { recordLimits(d, acct, l) }
}

// usageWarnMu serializes the warnings: runners of several agents may record
// at the same time, and d.Err need not be safe for concurrent writes.
var usageWarnMu sync.Mutex

func usageWarn(d Deps, err error) {
	if d.Err == nil {
		return
	}
	usageWarnMu.Lock()
	defer usageWarnMu.Unlock()
	fmt.Fprintf(d.Err, "aviso: não foi possível gravar o uso: %s\n", stepLine.Replace(ui.SafeText(err.Error())))
}

func recoverUsage(d Deps) {
	if p := recover(); p != nil {
		usageWarn(d, fmt.Errorf("%v", p))
	}
}
