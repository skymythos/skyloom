package sandboxcatalog_test

import (
	"errors"
	"reflect"
	"slices"
	"testing"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	sandboxcatalog "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/catalog"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/sandboxcatalogtest"
)

func TestConfiguredRuntimeDoesNotAuthorizeExplicitCatalogTemplateSelection(t *testing.T) {
	repository := sandboxcatalogtest.NewMemoryRepository()
	service, err := sandboxcatalog.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	definition, instance, oldTemplate := fixtureDefinition(), fixtureInstance("instance-a"), fixtureTemplate()
	if err = service.Bootstrap(t.Context(), definition, instance, oldTemplate, []string{"workspace-a"}); err != nil {
		t.Fatal(err)
	}
	policy, err := repository.GetPolicy(t.Context(), "workspace-a")
	if err != nil {
		t.Fatal(err)
	}
	admin := identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}}
	policy, err = service.SavePolicy(t.Context(), admin, sandboxcatalog.SavePolicyRequest{Policy: policy, ExpectedRevision: policy.Revision})
	if err != nil {
		t.Fatal(err)
	}
	current := oldTemplate
	current.Version = "1.0.0-bbbbbbbbbbbb"
	current.Artifact.Digest = "sha256:" + repeat("b", 64)
	if err = service.Bootstrap(t.Context(), definition, instance, current, nil); err != nil {
		t.Fatal(err)
	}
	ref := sandboxcatalog.TemplateRef{ID: current.ID, Version: current.Version}
	request := sandboxcatalog.MatchRequest{WorkspaceID: policy.WorkspaceID, Platform: "linux/arm64", Template: ref}
	for _, phase := range []string{"before-runtime-match", "after-runtime-match"} {
		if _, err = service.Resolve(t.Context(), request); !errors.Is(err, sandboxcatalog.ErrNoMatch) {
			t.Fatalf("%s: explicit unapproved template error = %v", phase, err)
		}
		selection, resolveErr := service.ResolveConfiguredRuntime(t.Context(), request, ref)
		if resolveErr != nil || selection.Template != ref || selection.Artifact != current.Artifact || selection.PolicyRevision != policy.Revision {
			t.Fatalf("configured runtime selection = %+v, %v", selection, resolveErr)
		}
		if !slices.Contains(selection.Reasons, "configured-runtime-template") {
			t.Fatalf("configuration authority missing from selection: %v", selection.Reasons)
		}
	}
	stored, err := repository.GetPolicy(t.Context(), policy.WorkspaceID)
	if err != nil || !reflect.DeepEqual(stored, policy) {
		t.Fatalf("runtime matching changed administrator policy: %+v, %v", stored, err)
	}
	request.Template = sandboxcatalog.TemplateRef{}
	selection, err := service.Resolve(t.Context(), request)
	if err != nil || selection.Template != policy.DefaultTemplate || slices.Contains(selection.Reasons, "configured-runtime-template") {
		t.Fatalf("explicit catalog default changed: %+v, %v", selection, err)
	}
	for _, test := range []struct {
		name string
		ref  sandboxcatalog.TemplateRef
		want error
	}{
		{"missing-reference", sandboxcatalog.TemplateRef{}, sandboxcatalog.ErrInvalid},
		{"invalid-version", sandboxcatalog.TemplateRef{ID: current.ID, Version: "latest"}, sandboxcatalog.ErrInvalid},
		{"unpublished-release", sandboxcatalog.TemplateRef{ID: current.ID, Version: "9.9.9"}, sandboxcatalog.ErrNoMatch},
	} {
		t.Run(test.name, func(t *testing.T) {
			if _, err := service.ResolveConfiguredRuntime(t.Context(), request, test.ref); !errors.Is(err, test.want) {
				t.Fatalf("error = %v, want %v", err, test.want)
			}
		})
	}
}
