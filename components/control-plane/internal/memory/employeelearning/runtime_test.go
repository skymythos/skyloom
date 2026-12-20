package employeelearning

import (
	"errors"
	"reflect"
	"testing"

	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
)

func TestRuntimeDisabledPreservesFormationBeforeClaimAndBlocksDirectDistill(t *testing.T) {
	fixture, publisher, experience := confirmationFixture(t)
	queued, err := fixture.s.Form(t.Context(), fixture.p, "runtime-disabled", confirmationRequest(experience))
	if err != nil {
		t.Fatal(err)
	}
	fixture.s.cfg.RuntimeDisabled = true
	if values, pendingErr := fixture.s.Pending(t.Context(), fixture.p, "root"); pendingErr != nil || len(values) != 0 {
		t.Fatalf("disabled pending: %+v %v", values, pendingErr)
	}
	if _, err = fixture.s.Process(t.Context(), fixture.p, "root", queued.ID); !errors.Is(err, personalmemory.ErrMemoryDisabled) {
		t.Fatal(err)
	}
	if err = fixture.s.Distill(t.Context(), fixture.p, "root", Evidence{}); !errors.Is(err, personalmemory.ErrMemoryDisabled) {
		t.Fatal(err)
	}
	after, err := fixture.s.Formation(t.Context(), fixture.p, "root", queued.ID)
	if err != nil || !reflect.DeepEqual(queued, after) || publisher.skills+publisher.roles+publisher.hires != 0 {
		t.Fatalf("disabled formation changed: before=%+v after=%+v err=%v", queued, after, err)
	}
	fixture.s.cfg.RuntimeDisabled = false
	result, err := fixture.s.Process(t.Context(), fixture.p, "root", queued.ID)
	if err != nil || result.State != "awaiting_confirmation" {
		t.Fatalf("resume failed: %+v %v", result, err)
	}
}
