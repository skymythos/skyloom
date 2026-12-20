package remotetask

import (
	"errors"
	"testing"

	flowplanner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning"
	capabilityprovisioner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning/capabilityprovisioner"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
)

func TestCreationFailureCodePreservesPlanningAndCapabilitySemantics(t *testing.T) {
	for _, test := range []struct {
		err  error
		want string
	}{
		{errors.Join(errors.New("wrapped"), flowplanner.ErrPlanningFailed), "planning_failed"},
		{errors.Join(flowplanner.ErrPlanningFailed, llmgateway.ErrSecretUnavailable), "personal_credential_required"},
		{errors.Join(errors.New("wrapped"), capabilityprovisioner.ErrCapabilityGap), "capability_gap"},
		{errors.Join(errors.New("wrapped"), capabilityprovisioner.ErrCapabilityDigest), "capability_gap"},
		{errors.New("other"), "creation_step_failed"},
	} {
		if got := creationFailureCode(test.err); got != test.want {
			t.Fatalf("creationFailureCode(%v) = %q, want %q", test.err, got, test.want)
		}
	}
	if !creationPolicyRejected(errors.Join(flowplanner.ErrPlanningFailed, llmgateway.ErrSecretUnavailable)) {
		t.Fatal("missing personal planning Key was automatically retried")
	}
}
