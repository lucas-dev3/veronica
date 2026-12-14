package agenttools

import (
	"context"
	"reflect"
	"testing"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/ask"
)

func TestTurnContext_RoundTrip(t *testing.T) {
	tests := []struct {
		name string
		in   TurnInfo
	}{
		{"user turn", TurnInfo{TurnID: 1, FromUser: true, Chains: []uint64{7}}},
		{"delivery turn with several chains", TurnInfo{TurnID: 2, FromUser: false, Chains: []uint64{1, 2}}},
		{"zero value is still present", TurnInfo{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := WithTurn(context.Background(), tt.in)
			got, ok := TurnFrom(ctx)
			if !ok {
				t.Fatal("TurnFrom ok = false, want true")
			}
			if !reflect.DeepEqual(got, tt.in) {
				t.Errorf("TurnFrom = %+v, want %+v", got, tt.in)
			}
		})
	}
}

func TestTurnFrom_AbsentIsNotOK(t *testing.T) {
	got, ok := TurnFrom(context.Background())
	if ok {
		t.Error("ok = true on a context without TurnInfo")
	}
	if !reflect.DeepEqual(got, TurnInfo{}) {
		t.Errorf("got %+v, want zero TurnInfo", got)
	}
}

func TestWithTurn_InnerOverridesOuter(t *testing.T) {
	outer := WithTurn(context.Background(), TurnInfo{TurnID: 1, FromUser: true})
	inner := WithTurn(outer, TurnInfo{TurnID: 2, FromUser: false})
	if got, _ := TurnFrom(inner); got.TurnID != 2 || got.FromUser {
		t.Errorf("inner = %+v", got)
	}
	if got, _ := TurnFrom(outer); got.TurnID != 1 || !got.FromUser {
		t.Errorf("outer changed: %+v", got)
	}
}

// busStub pins the Bus method set and signatures the design declares.
type busStub struct{}

func (busStub) Send(ctx context.Context, from, ref, text string, expectsReply bool, t TurnInfo) (SendResult, error) {
	return SendResult{To: ref}, nil
}
func (busStub) SendAll(ctx context.Context, from string, refs []string, text string, expectsReply bool, t TurnInfo) ([]SendResult, error) {
	return sentTo(refs), nil
}
func (busStub) List(from string) ([]AgentInfo, int, error) { return nil, 0, nil }
func (busStub) Create(ctx context.Context, caller string, in agentdef.Definition, t TurnInfo) (string, error) {
	return in.Key(), nil
}
func (busStub) Update(ctx context.Context, caller, ref string, patch Patch, t TurnInfo) (string, error) {
	return ref, nil
}

func (busStub) Delete(ctx context.Context, caller, ref string, history bool, t TurnInfo) (string, error) {
	return ref, nil
}

func (busStub) ListSpaces(from string) ([]SpaceInfo, int, error) { return nil, 0, nil }
func (busStub) CreateSpace(ctx context.Context, caller string, in agentdef.Space, t TurnInfo) (string, error) {
	return in.Path, nil
}
func (busStub) UpdateSpace(ctx context.Context, caller, ref string, p SpacePatch, t TurnInfo) (string, error) {
	return ref, nil
}
func (busStub) MoveSpace(ctx context.Context, caller, ref, to string, t TurnInfo) (string, error) {
	return ref, nil
}
func (busStub) DeleteSpace(ctx context.Context, caller, ref string, t TurnInfo) (string, error) {
	return ref, nil
}

func (busStub) StartTask(ctx context.Context, from, title, brief string, t TurnInfo) (TaskResult, error) {
	return TaskResult{Title: title}, nil
}
func (busStub) MessageTask(ctx context.Context, from, id, text string, t TurnInfo) (TaskResult, error) {
	return TaskResult{ID: id}, nil
}
func (busStub) CloseTask(ctx context.Context, from, id string, t TurnInfo) (TaskResult, error) {
	return TaskResult{ID: id}, nil
}

var _ Bus = busStub{}

func TestBus_StubUsable(t *testing.T) {
	var b Bus = busStub{}
	r, err := b.Send(context.Background(), "a", "b", "oi", true, TurnInfo{})
	if err != nil || r.To != "b" {
		t.Fatalf("Send = %+v, %v", r, err)
	}
}

func (busStub) Ask(context.Context, string, []ask.Question, TurnInfo) error { return nil }

func (busStub) ListModels() ([]ModelInfo, error) { return nil, nil }

func (busStub) Reply(ctx context.Context, from, ref, text, replyTo string, t TurnInfo) (SendResult, error) {
	return SendResult{}, nil
}

func (busStub) Cancel(ctx context.Context, from, ref, id string, t TurnInfo) (CancelResult, error) {
	return CancelResult{}, nil
}

func (busStub) Quiet(_ context.Context, from string, _ TurnInfo) error {
	return nil
}

func (busStub) StartJob(context.Context, string, string, string, int, TurnInfo) (JobResult, error) {
	return JobResult{}, nil
}

func (busStub) StopJob(context.Context, string, string, TurnInfo) (JobResult, error) {
	return JobResult{}, nil
}

func (busStub) Remember(context.Context, string, string, bool) (MemoryNote, error) {
	return MemoryNote{}, nil
}

func (busStub) Forget(context.Context, string, string) (MemoryNote, error) {
	return MemoryNote{}, nil
}

func (busStub) Memories(context.Context, string) ([]MemoryNote, error) { return nil, nil }

func (busStub) History(context.Context, string) ([]HistoryItem, error) { return nil, nil }

func (busStub) NewChat(context.Context, string, string, TurnInfo) error { return nil }

func (busStub) CreateChannel(context.Context, string, ChannelSpec, TurnInfo) (string, error) {
	return "", nil
}
