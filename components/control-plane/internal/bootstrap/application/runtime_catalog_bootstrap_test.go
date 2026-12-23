package application

import (
	"errors"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	sandboxsettings "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/settings"
)

func TestBootstrapKeepsConsoleAvailableWhenWorkflowImageIsUnavailable(t *testing.T) {
	t.Parallel()
	for _, change := range []string{"disable", "delete"} {
		t.Run(change, func(t *testing.T) {
			in := newExecutionTestInputs(t, executionTestRunnerImage)
			catalog, err := in.sandboxRuntimeService.ResolveCatalog(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			for i := range catalog.Images {
				catalog.Images[i].Enabled = false
			}
			if change == "delete" {
				catalog.Images = []sandboxsettings.RuntimeImage{}
			}
			admin := identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}}
			if _, err = in.sandboxRuntimeService.Save(t.Context(), admin, sandboxsettings.SaveRequest{Catalog: catalog, ExpectedRevision: catalog.Revision}); err != nil {
				t.Fatal(err)
			}
			if _, err = in.sandboxRuntimeService.ResolveWorkflow(t.Context(), ""); !errors.Is(err, sandboxsettings.ErrInvalid) {
				t.Fatalf("new allocation accepted unavailable image: %v", err)
			}
			var sandboxes executionSandboxes
			if err = bootstrapBuiltinSandboxCatalog(in, &sandboxes); err != nil {
				t.Fatalf("catalog startup blocked repair: %v", err)
			}
			if err = bootstrapTaskToolchain(in.sandboxRuntimeService, in.toolchainService); err != nil {
				t.Fatalf("toolchain startup blocked repair: %v", err)
			}
		})
	}
}
