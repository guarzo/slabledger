package mocks

import "context"

// PSAHarvestTriggerMock is the handler-facing Fly trigger fake.
type PSAHarvestTriggerMock struct {
	TriggerFn func(context.Context) error
}

func (m *PSAHarvestTriggerMock) Trigger(ctx context.Context) error {
	if m.TriggerFn != nil {
		return m.TriggerFn(ctx)
	}
	return nil
}
