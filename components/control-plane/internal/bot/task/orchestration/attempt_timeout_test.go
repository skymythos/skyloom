package remotetask

import (
	"testing"
	"time"
)

func TestFrozenManifestAttemptTimeoutDefaultsToUnlimited(t *testing.T) {
	for _, tc := range []struct {
		name, explicit, want string
		legacy               time.Duration
	}{{name: "omitted"}, {name: "explicit", explicit: "PT2H", want: "PT2H"}, {name: "legacy", legacy: 45 * time.Minute, want: "PT45M"}, {name: "explicit wins", legacy: 45 * time.Minute, explicit: "PT2H", want: "PT2H"}} {
		t.Run(tc.name, func(t *testing.T) {
			record := validV1PersistedRecord()
			for i := range record.Request.ExecutableFlow.WorkNodes {
				node := &record.Request.ExecutableFlow.WorkNodes[i]
				node.Timeout = tc.legacy
				node.AttemptBudget.Timeout = tc.explicit
			}
			spec, err := frozenRunnerV1Spec(record, "https://knowledge.example")
			if err != nil {
				t.Fatal(err)
			}
			for _, node := range mustExecutionManifest(t, spec).Spec.Flow.WorkNodes {
				if node.AttemptBudget.Timeout != tc.want {
					t.Fatalf("node %s timeout = %q, want %q", node.ID, node.AttemptBudget.Timeout, tc.want)
				}
			}
		})
	}
}
