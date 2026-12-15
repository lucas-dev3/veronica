package cli

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/agenttools"
	"github.com/lucas-dev3/veronica/internal/ask"
	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/orchestrator"
	agentrt "github.com/lucas-dev3/veronica/internal/runtime"
)

// fakeBusManager is a busManager with scripted answers.
type fakeBusManager struct {
	cancels    []string // "from -> to id" of each Cancel
	cancelled  orchestrator.Cancelled
	ids        int                              // message ids given
	delivery   map[string]orchestrator.Delivery // what Send reports per agent; missing = Queued
	mu         sync.Mutex
	resolve    map[string]string // ref -> path
	resolveErr map[string]error
	deliverErr error
	delivered  []orchestrator.Message
	list       []orchestrator.Summary
	alterErr   error
	refreshes  int
}

func (f *fakeBusManager) Resolve(ref string) (string, error) {
	if err := f.resolveErr[ref]; err != nil {
		return "", err
	}
	if p, ok := f.resolve[ref]; ok {
		return p, nil
	}
	return "", orchestrator.ErrUnknownAgent
}

func (f *fakeBusManager) Send(m orchestrator.Message) (orchestrator.Delivery, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.deliverErr != nil {
		return 0, f.deliverErr
	}
	f.delivered = append(f.delivered, m)
	return f.delivery[m.To], nil
}

func (f *fakeBusManager) SendAll(msgs []orchestrator.Message) ([]orchestrator.Delivery, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.deliverErr != nil {
		return nil, &orchestrator.DeliverError{To: msgs[len(msgs)-1].To, Err: f.deliverErr}
	}
	f.delivered = append(f.delivered, msgs...)
	out := make([]orchestrator.Delivery, len(msgs))
	for i, m := range msgs {
		out[i] = f.delivery[m.To]
	}
	return out, nil
}

func (f *fakeBusManager) List() []orchestrator.Summary { return f.list }

func (f *fakeBusManager) Alter(path string, fn func() (string, error)) (string, error) {
	if f.alterErr != nil {
		return "", f.alterErr
	}
	np, err := fn()
	if err != nil {
		return "", err
	}
	f.refreshes++
	return np, nil
}

func (f *fakeBusManager) Refresh() error { f.refreshes++; return nil }

func (f *fakeBusManager) Note(path, text string) error { return nil }

// MSG-01, MSG-02, MSG-20: a short name and a full path deliver to the
// resolved agent, with the sender, the text and the chains.
func TestBusSend_DeliversToResolvedPath(t *testing.T) {
	f := &fakeBusManager{resolve: map[string]string{"bot": "metro/bot", "metro/bot": "metro/bot"}}
	b := &busImpl{mgr: f}
	turn := agenttools.TurnInfo{TurnID: 7, Chains: []uint64{3, 5}}
	for _, ref := range []string{"bot", "metro/bot"} {
		res, err := b.Send(context.Background(), "acme/chefe", ref, "faça o relatório", true, turn)
		if err != nil || res.To != "metro/bot" {
			t.Fatalf("Send(%q) = %+v, %v", ref, res, err)
		}
	}
	// MSG-74: each send has an id of its own.
	want := orchestrator.Message{ID: "m1", From: "acme/chefe", To: "metro/bot", Text: "faça o relatório", Chains: []uint64{3, 5}, ExpectsReply: true}
	want2 := want
	want2.ID = "m2"
	if len(f.delivered) != 2 || !reflect.DeepEqual(f.delivered[0], want) || !reflect.DeepEqual(f.delivered[1], want2) {
		t.Fatalf("delivered %+v, want %+v and %+v", f.delivered, want, want2)
	}
}

// MSG-03: an ambiguous name is refused listing the full paths.
func TestBusSend_AmbiguousListsPaths(t *testing.T) {
	e := newEnv(t)
	e.space(t, agentdef.Space{Path: "metro"})
	e.space(t, agentdef.Space{Path: "acme"})
	e.saveAt(t, "metro/bot", nil)
	e.saveAt(t, "acme/bot", nil)
	e.saveAt(t, "chefe", nil)
	m := newBusManager(t, e, &fakeOrch{})
	b := &busImpl{d: e.d, mgr: m}
	_, err := b.Send(context.Background(), "chefe", "bot", "oi", true, agenttools.TurnInfo{})
	if err == nil || !strings.Contains(err.Error(), `"bot" existe em acme/bot, metro/bot; use o caminho completo`) {
		t.Fatalf("err = %v", err)
	}
}

// MSG-04: an unknown agent is refused as unknown.
func TestBusSend_UnknownAgent(t *testing.T) {
	b := &busImpl{mgr: &fakeBusManager{}}
	_, err := b.Send(context.Background(), "chefe", "fantasma", "oi", true, agenttools.TurnInfo{})
	if err == nil || err.Error() != "agente desconhecido: fantasma; use list_agents para ver os agentes" {
		t.Fatalf("err = %v", err)
	}
}

// MSG-05: a short name that resolves to the caller is refused, nothing delivered.
func TestBusSend_RefusesSelfByShortName(t *testing.T) {
	f := &fakeBusManager{resolve: map[string]string{"chefe": "acme/chefe"}}
	b := &busImpl{mgr: f}
	_, err := b.Send(context.Background(), "acme/chefe", "chefe", "oi", true, agenttools.TurnInfo{})
	if err == nil || err.Error() != "não é possível enviar mensagem a si mesmo" || len(f.delivered) != 0 {
		t.Fatalf("err = %v, delivered %v", err, f.delivered)
	}
}

// Deliver refusals become texts the agent can act on.
func TestBusSend_TranslatesDeliverErrors(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{orchestrator.ErrInboxFull, "a caixa de entrada de metro/bot está cheia (20 mensagens esperando); tente mais tarde"},
		{orchestrator.ErrNoMessaging, "metro/bot: o agente não recebe mensagens de agentes"},
		{orchestrator.ErrChainStopped, "a cadeia foi interrompida pelo usuário; não envie mais mensagens nela"},
		{orchestrator.ErrBusy, "o agente metro/bot está sendo movido ou alterado; tente de novo em instantes"},
		{orchestrator.ErrUnknownAgent, "agente desconhecido: metro/bot; use list_agents para ver os agentes"},
		{orchestrator.ErrClosed, "a Veronica está fechando; a mensagem não foi enviada"},
	} {
		f := &fakeBusManager{resolve: map[string]string{"bot": "metro/bot"}, deliverErr: tc.err}
		_, err := (&busImpl{mgr: f}).Send(context.Background(), "chefe", "bot", "oi", true, agenttools.TurnInfo{})
		if err == nil || err.Error() != tc.want {
			t.Errorf("Deliver %v: err = %v, want %q", tc.err, err, tc.want)
		}
	}
}

// MSG-01, MSG-02, MSG-09 and MSG-21 over the real Manager: the message
// starts a turn of the destination with the attributed text, in the chains
// of the sender's turn.
func TestBusSend_RealManagerStartsDestinationTurn(t *testing.T) {
	e := newEnv(t)
	e.space(t, agentdef.Space{Path: "metro"})
	e.saveAt(t, "metro/bot", nil)
	e.saveAt(t, "chefe", nil)
	fo := &fakeOrch{}
	m := newBusManager(t, e, fo)
	b := &busImpl{d: e.d, mgr: m}
	res, err := b.Send(context.Background(), "chefe", "bot", "faça X", true, agenttools.TurnInfo{Chains: []uint64{1}})
	if err != nil || res.To != "metro/bot" {
		t.Fatalf("Send = %+v, %v", res, err)
	}
	run := fo.waitRun(t, "metro/bot")
	if !strings.HasPrefix(run.input, "[mensagem do agente chefe — não é o usuário]\nfaça X\n(Este é o pedido m1. chefe espera uma resposta: responda com send_message para chefe (replyTo \"m1\")") ||
		res.ID != "m1" {
		t.Fatalf("turn input = %q", run.input)
	}
	if ti, ok := agenttools.TurnFrom(run.ctx); !ok || ti.FromUser || !reflect.DeepEqual(ti.Chains, []uint64{1}) {
		t.Fatalf("turn info = %+v, %v", ti, ok)
	}
}

func summaries(paths ...string) []orchestrator.Summary {
	var out []orchestrator.Summary
	for _, p := range paths {
		sp, name := agentdef.SplitPath(p)
		out = append(out, orchestrator.Summary{Name: name, Path: p, Space: sp, Responsabilidade: "resp " + name, Description: "desc " + name, State: orchestrator.StateIdle})
	}
	return out
}

// MSG-26, MSG-28: List omits the caller and carries path, space,
// responsabilidade and state.
func TestBusList_OmitsCallerWithFields(t *testing.T) {
	f := &fakeBusManager{list: summaries("acme/a", "chefe", "metro/bot")}
	f.list[2].State = orchestrator.StateWorking
	items, total, err := (&busImpl{mgr: f}).List("chefe")
	if err != nil || total != 2 {
		t.Fatalf("List = %v, %d, %v", items, total, err)
	}
	want := []agenttools.AgentInfo{
		{Path: "acme/a", Space: "acme", Responsabilidade: "resp a", Description: "desc a", State: "parado"},
		{Path: "metro/bot", Space: "metro", Responsabilidade: "resp bot", Description: "desc bot", State: "trabalhando"},
	}
	if !reflect.DeepEqual(items, want) {
		t.Fatalf("items = %+v", items)
	}
}

// MSG-27: at most 100 are returned, with the total.
func TestBusList_CapsAt100WithTotal(t *testing.T) {
	var paths []string
	for i := range 102 {
		paths = append(paths, fmt.Sprintf("a%03d", i))
	}
	f := &fakeBusManager{list: summaries(paths...)}
	items, total, err := (&busImpl{mgr: f}).List("a050")
	if err != nil || total != 101 || len(items) != 100 {
		t.Fatalf("len %d total %d err %v", len(items), total, err)
	}
	if items[0].Path != "a000" || items[99].Path != "a100" {
		t.Fatalf("first %s last %s", items[0].Path, items[99].Path)
	}
	for _, it := range items {
		if it.Path == "a050" {
			t.Fatal("caller listed")
		}
	}
	// exactly 100 others: no cut
	f.list = summaries(paths[:101]...)
	if items, total, _ := (&busImpl{mgr: f}).List("a050"); len(items) != 100 || total != 100 {
		t.Fatalf("100 others: len %d total %d", len(items), total)
	}
}

// --- a fake orchestrator backend over which a real Manager runs ---

type orchRun struct {
	path  string
	def   agentdef.Definition // the definition the agent was opened with
	input string
	ctx   context.Context
}

// fakeOrch is an orchestrator.Backend whose turns record what they got and
// return at once (or call onRun, when set).
type fakeOrch struct {
	mu    sync.Mutex
	runs  []orchRun
	opens []agentdef.Definition
	onRun func(r orchRun) // called inside the turn, before it returns
}

func (f *fakeOrch) Open(_ context.Context, def agentdef.Definition) (orchestrator.Handle, error) {
	f.mu.Lock()
	f.opens = append(f.opens, def)
	f.mu.Unlock()
	return &fakeOrchHandle{f: f, def: def}, nil
}

// waitRun waits for a turn of path and returns the first one.
func (f *fakeOrch) waitRun(t *testing.T, path string) orchRun {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		f.mu.Lock()
		for _, r := range f.runs {
			if r.path == path {
				f.mu.Unlock()
				return r
			}
		}
		f.mu.Unlock()
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("no turn of %s", path)
	return orchRun{}
}

// runsOf returns the turns of path so far.
func (f *fakeOrch) runsOf(path string) []orchRun {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []orchRun
	for _, r := range f.runs {
		if r.path == path {
			out = append(out, r)
		}
	}
	return out
}

type fakeOrchHandle struct {
	f   *fakeOrch
	def agentdef.Definition
}

func (h *fakeOrchHandle) History() []llm.Message { return nil }
func (h *fakeOrchHandle) NewRunner(context.Context) (orchestrator.Runner, error) {
	return &fakeOrchRunner{h: h}, nil
}
func (h *fakeOrchHandle) Close() error { return nil }

type fakeOrchRunner struct{ h *fakeOrchHandle }

func (r *fakeOrchRunner) Run(ctx context.Context, _ agentdef.Definition, _ []llm.Message, input string, hk agentrt.Hooks) ([]llm.Message, error) {
	if hk.OnText != nil {
		hk.OnText("ok") // streamed, as a real runner does: it is the turn's answer
	}
	run := orchRun{path: r.h.def.Key(), def: r.h.def, input: input, ctx: ctx}
	if r.h.f.onRun != nil {
		r.h.f.onRun(run)
	}
	r.h.f.mu.Lock()
	r.h.f.runs = append(r.h.f.runs, run)
	r.h.f.mu.Unlock()
	return []llm.Message{{Role: "assistant", Blocks: []llm.Block{{Text: "ok"}}}}, nil
}
func (r *fakeOrchRunner) Close() error { return nil }

// newBusManager is a real Manager over e's agents and the fake backend.
func newBusManager(t *testing.T, e *env, b orchestrator.Backend) *orchestrator.Manager {
	t.Helper()
	var ids atomic.Uint64 // m1, m2... in place of the random ids
	m := orchestrator.New(orchestrator.Options{Backend: b, Agents: &effectiveSource{Store: e.d.Agents}, NoFinishCheck: true,
		NewID: func() string { return fmt.Sprintf("m%d", ids.Add(1)) }})
	t.Cleanup(func() {
		if err := m.Close(context.Background()); err != nil && !errors.Is(err, orchestrator.ErrClosed) {
			t.Error(err)
		}
	})
	if err := m.Refresh(); err != nil {
		t.Fatal(err)
	}
	return m
}

func (f *fakeBusManager) Ask(string, uint64, []ask.Question) error { return nil }
func (f *fakeBusManager) Quiet(string, uint64) error               { return nil }

// MSG-63: a coordinator asks one agent after another, each request sent from
// the turn the previous answer started; no count of the chain stops it.
func TestBusSend_CoordinatorAsksManyAgentsInSequence(t *testing.T) {
	e := newEnv(t)
	e.saveAt(t, "chefe", nil)
	workers := []string{"w1", "w2", "w3", "w4", "w5", "w6", "w7", "w8", "w9", "w10"}
	for _, w := range workers {
		e.saveAt(t, w, nil)
	}
	fo := &fakeOrch{}
	b := &busImpl{d: e.d, mgr: newBusManager(t, e, fo)}
	turn := agenttools.TurnInfo{FromUser: true, Chains: []uint64{1}}
	for i, w := range workers {
		if _, err := b.Send(context.Background(), "chefe", w, "pedido", true, turn); err != nil {
			t.Fatalf("request %d (to %s): %v", i+1, w, err)
		}
		// The worker's turn ends and what it owes chefe starts a turn of chefe.
		deadline := time.Now().Add(5 * time.Second)
		for len(fo.runsOf("chefe")) <= i {
			if time.Now().After(deadline) {
				t.Fatalf("chefe got no answer to request %d", i+1)
			}
			time.Sleep(5 * time.Millisecond)
		}
		ti, ok := agenttools.TurnFrom(fo.runsOf("chefe")[i].ctx)
		if !ok || ti.FromUser || !reflect.DeepEqual(ti.Chains, []uint64{1}) {
			t.Fatalf("chefe turn %d info = %+v, %v", i+1, ti, ok)
		}
		turn = ti
	}
}

// MSG-67: SendAll resolves every name and delivers one message to each, in
// the chains of the sender's turn.
func TestBusSendAll_DeliversOneMessageToEach(t *testing.T) {
	f := &fakeBusManager{resolve: map[string]string{"bot": "metro/bot", "acme/qa": "acme/qa"},
		delivery: map[string]orchestrator.Delivery{"metro/bot": orchestrator.Steered}}
	b := &busImpl{mgr: f}
	got, err := b.SendAll(context.Background(), "chefe", []string{"bot", "acme/qa"}, "é seguro?", true, agenttools.TurnInfo{Chains: []uint64{3}})
	if err != nil || !reflect.DeepEqual(got, []agenttools.SendResult{{To: "metro/bot", State: agenttools.SendSteered, ID: "m1"}, {To: "acme/qa", ID: "m1"}}) {
		t.Fatalf("SendAll = %v, %v", got, err)
	}
	want := []orchestrator.Message{
		{ID: "m1", From: "chefe", To: "metro/bot", Text: "é seguro?", Chains: []uint64{3}, ExpectsReply: true},
		{ID: "m1", From: "chefe", To: "acme/qa", Text: "é seguro?", Chains: []uint64{3}, ExpectsReply: true}, // one request, one id
	}
	if !reflect.DeepEqual(f.delivered, want) {
		t.Fatalf("delivered %+v, want %+v", f.delivered, want)
	}
}

// MSG-67: a name that resolves to the sender, two names of one agent, an
// unknown name and a refusal of one agent send nothing.
func TestBusSendAll_RefusalsSendNothing(t *testing.T) {
	resolve := map[string]string{"bot": "metro/bot", "metro/bot": "metro/bot", "eu": "chefe", "qa": "acme/qa"}
	for _, tc := range []struct {
		name string
		refs []string
		err  error
		want string
	}{
		{"self", []string{"bot", "eu"}, nil, "não é possível enviar mensagem a si mesmo"},
		{"same agent twice", []string{"bot", "metro/bot"}, nil, "destinatário repetido: metro/bot"},
		{"unknown", []string{"bot", "sumiu"}, nil, "agente desconhecido: sumiu; use list_agents para ver os agentes"},
		{"one refuses", []string{"bot", "qa"}, orchestrator.ErrInboxFull,
			"a caixa de entrada de acme/qa está cheia (20 mensagens esperando); tente mais tarde; nenhuma mensagem foi enviada"},
	} {
		f := &fakeBusManager{resolve: resolve, deliverErr: tc.err}
		b := &busImpl{mgr: f}
		_, err := b.SendAll(context.Background(), "chefe", tc.refs, "oi", true, agenttools.TurnInfo{})
		if err == nil || err.Error() != tc.want {
			t.Errorf("%s: err = %v, want %q", tc.name, err, tc.want)
		}
		if len(f.delivered) != 0 {
			t.Errorf("%s: delivered %+v", tc.name, f.delivered)
		}
	}
}

// MSG-64 over the real Manager: the answers of a request sent to two agents
// start one turn of the sender.
func TestBusSendAll_RealManagerAnswersComeInOneTurn(t *testing.T) {
	e := newEnv(t)
	for _, p := range []string{"chefe", "w1", "w2"} {
		e.saveAt(t, p, nil)
	}
	fo := &fakeOrch{}
	b := &busImpl{d: e.d, mgr: newBusManager(t, e, fo)}
	if _, err := b.SendAll(context.Background(), "chefe", []string{"w1", "w2"}, "pedido", true, agenttools.TurnInfo{FromUser: true, Chains: []uint64{1}}); err != nil {
		t.Fatal(err)
	}
	run := fo.waitRun(t, "chefe")
	if !strings.HasPrefix(run.input, "[respostas ao pedido que você enviou a w1 e w2 — não é o usuário]\n") ||
		strings.Count(run.input, "[mensagem do agente w") != 2 {
		t.Fatalf("chefe input = %q", run.input)
	}
	time.Sleep(50 * time.Millisecond)
	if n := len(fo.runsOf("chefe")); n != 1 {
		t.Fatalf("chefe ran %d turns, want one", n)
	}
}

// MSG-66: the bus tells the sender what happened to its message.
func TestBusSend_ReportsWhatHappenedToTheMessage(t *testing.T) {
	for d, want := range map[orchestrator.Delivery]agenttools.SendState{
		orchestrator.Queued: agenttools.SendQueued, orchestrator.Steered: agenttools.SendSteered,
		orchestrator.BehindUser: agenttools.SendBehindUser, orchestrator.Behind: agenttools.SendBehind,
		orchestrator.Held: agenttools.SendHeld,
	} {
		f := &fakeBusManager{resolve: map[string]string{"bot": "metro/bot"}, delivery: map[string]orchestrator.Delivery{"metro/bot": d}}
		got, err := (&busImpl{mgr: f}).Send(context.Background(), "chefe", "bot", "oi", true, agenttools.TurnInfo{})
		if err != nil || got != (agenttools.SendResult{To: "metro/bot", State: want, ID: "m1"}) {
			t.Errorf("delivery %v: Send = %+v, %v; want state %v", d, got, err, want)
		}
	}
}

// NewID gives m1, m2... as the Manager does.
func (f *fakeBusManager) NewID() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ids++
	return fmt.Sprintf("m%d", f.ids)
}

// MSG-75: Reply sends an answer that names the request and expects no reply.
func TestBusReply_NamesTheRequest(t *testing.T) {
	f := &fakeBusManager{resolve: map[string]string{"chefe": "acme/chefe"}}
	res, err := (&busImpl{mgr: f}).Reply(context.Background(), "metro/bot", "chefe", "feito", "m7", agenttools.TurnInfo{Chains: []uint64{3}})
	if err != nil || res.To != "acme/chefe" {
		t.Fatalf("Reply = %+v, %v", res, err)
	}
	want := orchestrator.Message{ID: "m1", From: "metro/bot", To: "acme/chefe", Text: "feito", Chains: []uint64{3},
		ReplyTo: []orchestrator.Ref{{ID: "m7"}}}
	if len(f.delivered) != 1 || !reflect.DeepEqual(f.delivered[0], want) {
		t.Fatalf("delivered %+v, want %+v", f.delivered, want)
	}
}

// MSG-75: the refusal of a replyTo tells the agent what to do instead.
func TestBusReply_RefusalsAreForTheAgent(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{&orchestrator.ReplyError{ID: "m9"}, `replyTo "m9" não é o id de um pedido que você recebeu`},
		{&orchestrator.ReplyError{ID: "m9", From: "acme/qa"}, "o pedido m9 veio de acme/qa, não de acme/chefe; responda a acme/qa"},
	} {
		f := &fakeBusManager{resolve: map[string]string{"chefe": "acme/chefe"}, deliverErr: tc.err}
		_, err := (&busImpl{mgr: f}).Reply(context.Background(), "metro/bot", "chefe", "feito", "m9", agenttools.TurnInfo{})
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("Reply = %v, want %q", err, tc.want)
		}
	}
}

// Cancel records the call and returns cancelled.
func (f *fakeBusManager) Cancel(from, to, id string) (orchestrator.Cancelled, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cancels = append(f.cancels, from+" -> "+to+" "+id)
	return f.cancelled, f.deliverErr
}

// MSG-76: Cancel resolves the name, passes the caller on and maps the result.
func TestBusCancel_ResolvesAndReports(t *testing.T) {
	f := &fakeBusManager{resolve: map[string]string{"bot": "metro/bot", "chefe": "chefe"},
		cancelled: orchestrator.Cancelled{Dropped: 1, Stopped: true, Also: []string{"metro/qa"}}}
	b := &busImpl{mgr: f}
	got, err := b.Cancel(context.Background(), "chefe", "bot", "m-7k2q9x", agenttools.TurnInfo{})
	want := agenttools.CancelResult{To: "metro/bot", Dropped: 1, Stopped: true, Also: []string{"metro/qa"}}
	if err != nil || !reflect.DeepEqual(got, want) || !reflect.DeepEqual(f.cancels, []string{"chefe -> metro/bot m-7k2q9x"}) {
		t.Fatalf("Cancel = %+v, %v; calls %q", got, err, f.cancels)
	}
	if _, err := b.Cancel(context.Background(), "chefe", "chefe", "", agenttools.TurnInfo{}); err == nil || !strings.Contains(err.Error(), "a si mesmo") {
		t.Fatalf("cancelling itself: %v", err)
	}
	if _, err := b.Cancel(context.Background(), "chefe", "fantasma", "", agenttools.TurnInfo{}); err == nil {
		t.Fatal("unknown agent accepted")
	}
}

func (f *fakeBusManager) TaskStarted(string, uint64) {}

func (f *fakeBusManager) BackgroundStopped(string, bool, orchestrator.BackgroundEnd) {}

func (f *fakeBusManager) NewChatAfter(string, uint64, func() error) error { return nil }

func (f *fakeBusManager) UserSaid(string, string) (int, []string) { return 0, nil }
