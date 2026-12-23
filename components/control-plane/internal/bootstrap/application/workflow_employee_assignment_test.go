package application

import (
	"errors"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
)

func TestWorkflowEmployeeAssignmentReusesCurrentOwnerAndReadinessAdmission(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"ready", "foreign owner", "retired", "missing configuration", "not ready"} {
		t.Run(scenario, func(t *testing.T) {
			fixture := newWorkNodeResolverFixture()
			switch scenario {
			case "foreign owner":
				fixture.principal.SubjectID = "another"
			case "retired":
				fixture.directory.view.Lifecycle = employee.Retired
			case "missing configuration":
				fixture.directory.view.Configuration = nil
			case "not ready":
				fixture.directory.view.Readiness.State = employee.Blocked
			}
			err := fixture.resolver.validateAssignment(t.Context(), fixture.principal, "ws", "employee")
			if scenario == "ready" && err != nil || scenario != "ready" && !errors.Is(err, authz.ErrForbidden) {
				t.Fatal(err)
			}
		})
	}
}
