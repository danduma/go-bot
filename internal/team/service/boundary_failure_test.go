package service

import (
	"context"
	"testing"

	"go-bot/enginebridge"
	"go-bot/internal/team/domain"
	"go-bot/internal/team/store/files"
)

type rejectingGateway struct{ *fakeGateway }

type rejectingSession struct{ *fakeSession }

func (g rejectingGateway) Create(ctx context.Context, engine string, options enginebridge.SessionOptions) (enginebridge.Session, error) {
	s, err := g.fakeGateway.Create(ctx, engine, options)
	if err != nil {
		return nil, err
	}
	return rejectingSession{s.(*fakeSession)}, nil
}

func (g rejectingGateway) Resume(ctx context.Context, ref enginebridge.SessionRef) (enginebridge.Session, error) {
	s, err := g.fakeGateway.Resume(ctx, ref)
	if err != nil {
		return nil, err
	}
	return rejectingSession{s.(*fakeSession)}, nil
}

func (rejectingSession) Deliver(context.Context, enginebridge.Input) (enginebridge.DeliveryRef, error) {
	return enginebridge.DeliveryRef{}, &enginebridge.Error{Code: "input_too_large", Message: "Too large.", Rejected: true}
}

func (rejectingSession) InspectDelivery(context.Context, enginebridge.DeliveryRef) (enginebridge.DeliveryState, error) {
	return enginebridge.DeliveryState{}, nil
}

func (rejectingSession) CancelDelivery(context.Context, enginebridge.DeliveryRef) error { return nil }

func TestRejectedBoundaryDeliveryNotifiesItsSender(t *testing.T) {
	store, err := files.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	g := &fakeGateway{sessions: map[string]*fakeSession{}, gate: make(chan struct{})}
	s, err := New(context.Background(), store, rejectingGateway{g})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close(); store.Close() })
	st, a, b, cid, _ := twoBots(t, s, "")
	_, running := postScenario(t, s, st.Team.ID, cid, "hold", a)
	awaitRun(t, s, st.Team.ID, running[0], "running")
	caller := Caller{TeamID: st.Team.ID, ConversationID: cid, ActorID: b, BindingID: "sender", Epoch: 1}
	if err := s.update(st.Team.ID, func(st *domain.State) error {
		st.Bindings[caller.BindingID] = domain.Binding{ID: caller.BindingID, BotID: b, ConversationID: cid, Epoch: 1}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	mail, err := s.Send(caller, "bot:"+a, "Please check this")
	if err != nil {
		t.Fatal(err)
	}
	failed := awaitRun(t, s, st.Team.ID, mail.RunID, "failed")
	if failed.Runs[running[0]].Status != "running" {
		t.Fatal("the rejected input was not delivered at a boundary")
	}
	awaitState(t, s, st.Team.ID, "sender was not told that its message failed", func(st domain.State) bool {
		for _, notice := range st.Mail {
			if notice.Kind == "system" && notice.To == b && notice.ReplyTo == mail.ID {
				return true
			}
		}
		return false
	})
}
