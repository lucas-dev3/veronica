package agenttools

import (
	"context"
	"errors"
	"fmt"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/ask"
)

// fakeBus records calls and returns scripted results; no real Manager.
type fakeBus struct {
	jobCalls  []string
	jobRes    JobResult
	jobErr    error
	mems      []MemoryNote
	memErr    error
	hist      []HistoryItem
	newChats  []string
	channels  []ChannelSpec
	cancels   []string // "from -> ref id" of each Cancel call
	cancelRes CancelResult
	cancelErr error
	replies   []string // the replyTo of each Reply call
	sendCalls []sendCall
	sendRes   SendResult
	sendErr   error

	listCalls []string
	listRes   []AgentInfo
	listTotal int
	listErr   error

	sendAllCalls []sendAllCall
	sendAllRes   []SendResult

	createCalls []createCall
	createRes   string
	createErr   error

	updateCalls []updateCall
	updateRes   string
	updateErr   error

	deleteCalls []deleteCall
	deleteRes   string
	deleteErr   error

	modelsRes      []ModelInfo
	modelsErr      error
	spaceListRes   []SpaceInfo
	spaceListTotal int
	spaceCalls     []spaceCall
	spaceRes       string
	spaceErr       error

	quiets   []string
	quietErr error

	taskCalls []taskCall
	taskRes   TaskResult
	taskErr   error

	askCalls []askCall
	askErr   error
}

type sendAllCall struct {
	From         string
	Refs         []string
	Text         string
	Turn         TurnInfo
	ExpectsReply bool
}

func (f *fakeBus) SendAll(_ context.Context, from string, refs []string, text string, expectsReply bool, t TurnInfo) ([]SendResult, error) {
	f.sendAllCalls = append(f.sendAllCalls, sendAllCall{from, refs, text, t, expectsReply})
	if f.sendErr != nil {
		return nil, f.sendErr
	}
	if f.sendAllRes != nil {
		return f.sendAllRes, nil
	}
	return sentTo(refs), nil
}

// sentTo is the result of a SendAll that queued a message for each of refs.
func sentTo(refs []string) []SendResult {
	out := make([]SendResult, len(refs))
	for i, r := range refs {
		out[i] = SendResult{To: r}
	}
	return out
}

type sendCall struct {
	From, Ref, Text string
	Turn            TurnInfo
	ExpectsReply    bool
}

type createCall struct {
	Def  agentdef.Definition
	Turn TurnInfo
}

type updateCall struct {
	Caller, Ref string
	Patch       Patch
	Turn        TurnInfo
}

func (f *fakeBus) Send(_ context.Context, from, ref, text string, expectsReply bool, t TurnInfo) (SendResult, error) {
	f.sendCalls = append(f.sendCalls, sendCall{from, ref, text, t, expectsReply})
	if f.sendErr != nil {
		return SendResult{}, f.sendErr
	}
	res := f.sendRes
	if res.To == "" {
		res.To = ref
	}
	return res, nil
}

func (f *fakeBus) List(from string) ([]AgentInfo, int, error) {
	f.listCalls = append(f.listCalls, from)
	return f.listRes, f.listTotal, f.listErr
}

func (f *fakeBus) Create(_ context.Context, _ string, in agentdef.Definition, t TurnInfo) (string, error) {
	f.createCalls = append(f.createCalls, createCall{in, t})
	if f.createErr != nil {
		return "", f.createErr
	}
	if f.createRes != "" {
		return f.createRes, nil
	}
	return in.Key(), nil
}

func (f *fakeBus) Update(_ context.Context, caller, ref string, p Patch, t TurnInfo) (string, error) {
	f.updateCalls = append(f.updateCalls, updateCall{caller, ref, p, t})
	if f.updateErr != nil {
		return "", f.updateErr
	}
	if f.updateRes != "" {
		return f.updateRes, nil
	}
	return ref, nil
}

type askCall struct {
	From      string
	Questions []ask.Question
	Turn      TurnInfo
}

func (f *fakeBus) Ask(_ context.Context, from string, qs []ask.Question, t TurnInfo) error {
	f.askCalls = append(f.askCalls, askCall{from, qs, t})
	return f.askErr
}

type deleteCall struct {
	Caller, Ref string
	History     bool
	Turn        TurnInfo
}

func (f *fakeBus) Delete(_ context.Context, caller, ref string, history bool, t TurnInfo) (string, error) {
	f.deleteCalls = append(f.deleteCalls, deleteCall{caller, ref, history, t})
	if f.deleteErr != nil {
		return "", f.deleteErr
	}
	if f.deleteRes != "" {
		return f.deleteRes, nil
	}
	return ref, nil
}

type spaceCall struct {
	Op, Caller, Ref, To string
	Space               agentdef.Space
	Patch               SpacePatch
	Turn                TurnInfo
}

func (f *fakeBus) spaceOp(c spaceCall, def string) (string, error) {
	f.spaceCalls = append(f.spaceCalls, c)
	if f.spaceErr != nil {
		return "", f.spaceErr
	}
	if f.spaceRes != "" {
		return f.spaceRes, nil
	}
	return def, nil
}

func (f *fakeBus) ListSpaces(from string) ([]SpaceInfo, int, error) {
	f.listCalls = append(f.listCalls, "spaces:"+from)
	return f.spaceListRes, f.spaceListTotal, f.spaceErr
}

func (f *fakeBus) CreateSpace(_ context.Context, caller string, in agentdef.Space, t TurnInfo) (string, error) {
	return f.spaceOp(spaceCall{Op: "create", Caller: caller, Space: in, Turn: t}, in.Path)
}

func (f *fakeBus) UpdateSpace(_ context.Context, caller, ref string, p SpacePatch, t TurnInfo) (string, error) {
	return f.spaceOp(spaceCall{Op: "update", Caller: caller, Ref: ref, Patch: p, Turn: t}, ref)
}

func (f *fakeBus) MoveSpace(_ context.Context, caller, ref, to string, t TurnInfo) (string, error) {
	return f.spaceOp(spaceCall{Op: "move", Caller: caller, Ref: ref, To: to, Turn: t}, to+"/"+ref)
}

func (f *fakeBus) DeleteSpace(_ context.Context, caller, ref string, t TurnInfo) (string, error) {
	return f.spaceOp(spaceCall{Op: "delete", Caller: caller, Ref: ref, Turn: t}, ref)
}

func (f *fakeBus) ListModels() ([]ModelInfo, error) { return f.modelsRes, f.modelsErr }

// Reply records the call as a send that expects no reply, with its replyTo.
func (f *fakeBus) Reply(ctx context.Context, from, ref, text, replyTo string, t TurnInfo) (SendResult, error) {
	f.replies = append(f.replies, replyTo)
	return f.Send(ctx, from, ref, text, false, t)
}

// Cancel records the call and returns cancelRes.
func (f *fakeBus) Cancel(_ context.Context, from, ref, id string, _ TurnInfo) (CancelResult, error) {
	f.cancels = append(f.cancels, from+" -> "+ref+" "+id)
	return f.cancelRes, f.cancelErr
}

type taskCall struct{ Op, From, ID, Title, Text string }

func (f *fakeBus) StartTask(_ context.Context, from, title, brief string, _ TurnInfo) (TaskResult, error) {
	f.taskCalls = append(f.taskCalls, taskCall{Op: "start", From: from, Title: title, Text: brief})
	return f.taskRes, f.taskErr
}

func (f *fakeBus) MessageTask(_ context.Context, from, id, text string, _ TurnInfo) (TaskResult, error) {
	f.taskCalls = append(f.taskCalls, taskCall{Op: "message", From: from, ID: id, Text: text})
	return f.taskRes, f.taskErr
}

func (f *fakeBus) CloseTask(_ context.Context, from, id string, _ TurnInfo) (TaskResult, error) {
	f.taskCalls = append(f.taskCalls, taskCall{Op: "close", From: from, ID: id})
	return f.taskRes, f.taskErr
}

func (f *fakeBus) Quiet(_ context.Context, from string, _ TurnInfo) error {
	f.quiets = append(f.quiets, from)
	return f.quietErr
}

func (f *fakeBus) StartJob(_ context.Context, from, workdir, command string, minutes int, _ TurnInfo) (JobResult, error) {
	f.jobCalls = append(f.jobCalls, fmt.Sprintf("%s|%s|%s|%d", from, workdir, command, minutes))
	return f.jobRes, f.jobErr
}

func (f *fakeBus) Remember(_ context.Context, from, text string, essential bool) (MemoryNote, error) {
	if f.memErr != nil {
		return MemoryNote{}, f.memErr
	}
	m := MemoryNote{ID: fmt.Sprintf("m%d", len(f.mems)+1), Text: text, Essential: essential}
	f.mems = append(f.mems, m)
	return m, nil
}

func (f *fakeBus) Forget(_ context.Context, from, id string) (MemoryNote, error) {
	for i, m := range f.mems {
		if m.ID == id {
			f.mems = append(f.mems[:i], f.mems[i+1:]...)
			return m, nil
		}
	}
	return MemoryNote{}, errors.New("não há nota com esse memoryId")
}

func (f *fakeBus) Memories(context.Context, string) ([]MemoryNote, error) { return f.mems, f.memErr }

func (f *fakeBus) History(context.Context, string) ([]HistoryItem, error) { return f.hist, nil }

func (f *fakeBus) NewChat(_ context.Context, from, summary string, _ TurnInfo) error {
	f.newChats = append(f.newChats, from+"|"+summary)
	return f.memErr
}

func (f *fakeBus) CreateChannel(_ context.Context, caller string, in ChannelSpec, _ TurnInfo) (string, error) {
	f.channels = append(f.channels, in)
	return in.Name, f.memErr
}

func (f *fakeBus) StopJob(_ context.Context, from, id string, _ TurnInfo) (JobResult, error) {
	f.jobCalls = append(f.jobCalls, "stop "+from+" "+id)
	return f.jobRes, f.jobErr
}
