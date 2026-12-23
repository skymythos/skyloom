package remotetask

import (
	"errors"
	"testing"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	executioncore "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution"
)

func TestApplicationRejectsLocalMachineBeforePersistence(t *testing.T) {
	manager := &Manager{}
	id, err := manager.Create(t.Context(), taskcontract.CreateRequest{ExecutionTarget: taskcontract.ExecutionTarget{Kind: taskcontract.ExecutionLocalMachine, MachineID: "old-machine"}})
	if id != "" || !errors.Is(err, executioncore.ErrTargetUnavailable) {
		t.Fatalf("id=%s err=%v", id, err)
	}
}
