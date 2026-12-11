package cli

import (
	"context"

	"github.com/lucas-dev3/veronica/internal/channel"
	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/orchestrator"
)

// channelRunner runs the members of the channels on the screen's Manager:
// each turn in the member's own conversation for that channel
// (orchestrator.Thread), beside its direct chat.
type channelRunner struct {
	mgr   *orchestrator.Manager
	store channel.Store
}

var _ channel.Runner = channelRunner{}

func (r channelRunner) Agent(path string) (channel.AgentInfo, bool) {
	def, ok := r.mgr.Describe(path)
	if !ok {
		return channel.AgentInfo{}, false
	}
	return channel.AgentInfo{Path: path, Responsabilidade: def.Responsabilidade, Description: def.Description}, true
}

func (r channelRunner) Turn(ctx context.Context, path string, th channel.Thread, input string) (string, error) {
	msgs, err := r.mgr.RunThread(ctx, path, orchestrator.Thread{
		Dir: r.store.SessionsDir(th.Channel), System: th.System, Tools: th.Tools,
	}, input)
	return llm.FinalText(msgs), err
}

func (r channelRunner) Ask(ctx context.Context, path, system, input string) (string, error) {
	msgs, err := r.mgr.RunThread(ctx, path, orchestrator.Thread{System: system, Bare: true}, input)
	return llm.FinalText(msgs), err
}

// screenChannels is the channel service of the screen, or nil when the
// channels folder is not configured.
func screenChannels(d Deps, mgr *orchestrator.Manager) *channel.Service {
	if d.Config.ChannelsDir == "" {
		return nil
	}
	st := channel.Store{Dir: d.Config.ChannelsDir}
	return channel.New(channel.Options{Store: st, Runner: channelRunner{mgr: mgr, store: st}})
}
