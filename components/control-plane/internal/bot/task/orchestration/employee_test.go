package remotetask

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"

	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
	flowplanner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning"
)

func TestManifestModelSelectionRejectsOtherProfilesAndAcceptsTaskAlias(t *testing.T) {
	for _, model := range []string{"", "task-default", "coding", "another-profile"} {
		t.Run(model, func(t *testing.T) {
			record := validV1PersistedRecord()
			record.Request.ExecutableFlow.WorkNodes[0].Model = model
			manifest, err := buildExecutionManifest(record)
			if model == "another-profile" {
				if err == nil || !strings.Contains(err.Error(), "per-node gateways are not supported") {
					t.Fatalf("different model silently replaced: %v", err)
				}
				return
			}
			if err != nil || manifest.Spec.Flow.WorkNodes[0].Agent.Model.Profile != "coding" {
				t.Fatalf("Task model alias %q = %#v, %v", model, manifest.Spec.Flow.WorkNodes, err)
			}
		})
	}
}

func TestFrozenFlowRejectsUnresolvedEmployeeEvenWithValidDigest(t *testing.T) {
	snapshot := flowplanner.Snapshot{SchemaVersion: flowplanner.SchemaVersion, ID: "generated:task-employee:r1", TaskID: "task-employee", Revision: 1, WorkNodes: []flowspec.WorkNode{{ID: "review", Title: "Review", Kind: flowspec.WorkNodeGenerated, Employee: &flowspec.EmployeeReference{ID: "employee"}, Outputs: []string{"report"}}}}
	encoded, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(encoded)
	snapshot.SHA256 = hex.EncodeToString(digest[:])
	if err := flowplanner.VerifySnapshotDigest(snapshot); err != nil {
		t.Fatal(err)
	}
	if _, err := frozenExecutableFlow(CreateRequest{FrozenFlow: &snapshot}); err == nil || !strings.Contains(err.Error(), "employee WorkNode must be resolved") {
		t.Fatalf("unresolved employee accepted: %v", err)
	}
}
