package schedule

import (
	"context"
	"time"
)

const (
	ClaimLease = 90 * time.Second
	CheckLease = 30 * time.Second
)

type DispatchState uint8

const (
	DispatchUnstarted DispatchState = iota
	DispatchUncertain
)

func DispatchAfterClaim(hasSnapshot bool, startedAt *time.Time) DispatchState {
	if hasSnapshot && startedAt == nil {
		return DispatchUnstarted
	}
	return DispatchUncertain
}

type CancelReason string

const (
	CancelByUser      CancelReason = "schedule.canceled"
	CancelForDuration CancelReason = "schedule.max_duration_exceeded"
)

type Turn struct {
	Revision uint64
	Active   bool
	Canceled bool
}

func (t Turn) canCancel() bool {
	return t.Active && t.Revision > 0
}

func ConfirmCancellation(
	ctx context.Context,
	current Turn,
	read func(context.Context) (Turn, error),
	cancel func(context.Context, uint64) (Turn, error),
) (bool, error) {
	if !current.canCancel() {
		return current.Canceled, nil
	}
	var lastErr error
	for range 2 {
		confirmed, err := cancel(ctx, current.Revision)
		if err == nil && confirmed.Canceled {
			return true, nil
		}
		lastErr = err
		observed, readErr := read(ctx)
		if readErr != nil {
			return false, readErr
		}
		if !observed.canCancel() {
			return observed.Canceled, nil
		}
		if observed.Revision <= current.Revision {
			break
		}
		current = observed
	}
	return false, lastErr
}
