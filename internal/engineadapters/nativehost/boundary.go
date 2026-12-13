package nativehost

import (
	"context"

	"go-bot/enginebridge"
)

var _ enginebridge.BoundarySession = (*session)(nil)

func (s *session) Deliver(ctx context.Context, input enginebridge.Input) (enginebridge.DeliveryRef, error) {
	message, err := s.encodeInput(ctx, input)
	if err != nil {
		return enginebridge.DeliveryRef{}, err
	}
	accepted, err := s.runtime.DeliverMessage(ctx, message)
	if err != nil {
		return enginebridge.DeliveryRef{}, nativeError(err, "engine_unavailable")
	}
	return enginebridge.DeliveryRef{Session: s.ref, Handle: accepted}, nil
}

func (s *session) InspectDelivery(ctx context.Context, ref enginebridge.DeliveryRef) (enginebridge.DeliveryState, error) {
	run := enginebridge.RunRef{Session: ref.Session, Handle: ref.Handle}
	state, err := s.Inspect(ctx, run)
	if err != nil {
		return enginebridge.DeliveryState{}, err
	}
	delivery := enginebridge.DeliveryState{Admission: state.Admission, Context: state.Context, Execution: state.Execution}
	if state.Context == "applied" {
		delivery.Run = &run
	}
	return delivery, nil
}

func (s *session) CancelDelivery(ctx context.Context, ref enginebridge.DeliveryRef) error {
	return s.Cancel(ctx, enginebridge.RunRef{Session: ref.Session, Handle: ref.Handle})
}
