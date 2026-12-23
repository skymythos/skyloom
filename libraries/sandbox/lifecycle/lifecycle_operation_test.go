package sandbox

import (
	"context"
	"errors"
	"testing"
)

func TestLifecycleOperationRetainsFenceDuringCompensation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	lost := errors.New("database session terminated")
	checks := 0
	operation := WithLifecycleOperation(ctx, 17, func(context.Context) error { checks++; return lost })
	cancel()
	if err := CheckLifecycleOperation(operation); !errors.Is(err, context.Canceled) || checks != 0 {
		t.Fatalf("canceled operation: checks=%d err=%v", checks, err)
	}
	cleanup := context.WithoutCancel(operation)
	if LifecycleOperationVersion(cleanup) != 17 {
		t.Fatal("cleanup dropped the fencing version")
	}
	if err := CheckLifecycleOperation(cleanup); !errors.Is(err, lost) || !errors.Is(err, ErrLifecycleSuperseded) || checks != 1 {
		t.Fatalf("cleanup accepted a lost session: checks=%d err=%v", checks, err)
	}
}

func TestLifecycleOperationValidation(t *testing.T) {
	if LifecycleOperationVersion(t.Context()) != 0 || CheckLifecycleOperation(t.Context()) != nil {
		t.Fatal("unrelated sandbox operation requires a lifecycle session")
	}
	valid := func(context.Context) error { return nil }
	for _, ctx := range []context.Context{WithLifecycleOperation(t.Context(), 0, valid), WithLifecycleOperation(t.Context(), 1, nil)} {
		if !errors.Is(CheckLifecycleOperation(ctx), ErrLifecycleSuperseded) {
			t.Fatal("invalid lifecycle operation accepted")
		}
	}
	if err := CheckLifecycleOperation(WithLifecycleOperation(t.Context(), 1, valid)); err != nil {
		t.Fatal(err)
	}
}
