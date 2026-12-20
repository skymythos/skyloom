package credentialdelivery

import (
	"context"
	"errors"
	"testing"
)

func TestRunRecordsEachOutcome(t *testing.T) {
	cause := errors.New("cause")
	recordErr := errors.New("record")
	for _, tc := range []struct {
		name                   string
		ready                  bool
		acquireErr, deliverErr error
		stage                  Stage
		receipt                bool
	}{
		{"pending", false, nil, nil, 0, false},
		{"acquire failure", false, cause, nil, StageAcquire, false},
		{"deliver failure", true, nil, cause, StageDeliver, false},
		{"success", true, nil, nil, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			workCtx, cancel := context.WithCancel(context.Background())
			cancel()
			receiptCtx := context.Background()
			calls, deliveries := 0, 0
			err := Run(workCtx, receiptCtx, Workflow{
				Acquire: func(ctx context.Context) (Grant, bool, error) {
					if ctx != workCtx {
						t.Fatal("wrong work context")
					}
					return Grant{KeyID: "id", Secret: "secret", Generation: 3}, tc.ready, tc.acquireErr
				},
				Deliver: func(ctx context.Context, grant Grant) (uint64, error) {
					deliveries++
					if ctx != workCtx || grant.Secret != "secret" {
						t.Fatal("wrong delivery")
					}
					return 7, tc.deliverErr
				},
				Record: func(ctx context.Context, result Result) error {
					calls++
					if ctx != receiptCtx || ctx.Err() != nil || result.Stage != tc.stage || (tc.acquireErr != nil && !errors.Is(result.Err, tc.acquireErr)) || (tc.deliverErr != nil && !errors.Is(result.Err, tc.deliverErr)) || (tc.acquireErr == nil && tc.deliverErr == nil && result.Err != nil) || (result.Receipt != nil) != tc.receipt {
						t.Fatalf("unexpected result: %+v", result)
					}
					if tc.receipt && *result.Receipt != (Receipt{KeyID: "id", Generation: 3, CredentialRevision: 7}) {
						t.Fatalf("unexpected receipt: %+v", result.Receipt)
					}
					return recordErr
				},
			})
			if !errors.Is(err, recordErr) || calls != 1 || (deliveries == 1) != (tc.ready && tc.acquireErr == nil) {
				t.Fatalf("err=%v calls=%d deliveries=%d", err, calls, deliveries)
			}
		})
	}
}
