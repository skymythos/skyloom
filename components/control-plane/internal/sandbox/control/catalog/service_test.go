package sandboxcatalog_test

import (
	"errors"
	"testing"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	sandboxcatalog "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/catalog"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/sandboxcatalogtest"
)

func TestServicePublishesCatalogAndDeterministicallyMatches(t *testing.T) {
	repository := sandboxcatalogtest.NewMemoryRepository()
	service, err := sandboxcatalog.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	admin := identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}}
	definition := fixtureDefinition()
	if _, err = service.SaveDefinition(t.Context(), admin, sandboxcatalog.SaveDefinitionRequest{Definition: definition}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"instance-b", "instance-a"} {
		instance := fixtureInstance(id)
		if id == "instance-b" {
			instance.Capacity = sandboxcatalog.CapacityConstrained
		}
		if _, err = service.SaveInstance(t.Context(), admin, sandboxcatalog.SaveInstanceRequest{Instance: instance}); err != nil {
			t.Fatal(err)
		}
	}
	template, err := service.PublishTemplate(t.Context(), admin, sandboxcatalog.PublishTemplateRequest{Template: fixtureTemplate()})
	if err != nil {
		t.Fatal(err)
	}
	workspaceAdmin := identity.Principal{SubjectID: "workspace-admin", Roles: []identity.Role{identity.RoleWorkspaceAdmin}, WorkspaceIDs: []string{"workspace-a"}}
	policy := sandboxcatalog.WorkspacePolicy{WorkspaceID: "workspace-a", AllowedInstances: []string{"instance-b", "instance-a"}, AllowedTemplates: []sandboxcatalog.TemplateRef{{ID: template.ID, Version: template.Version}}, DefaultInstanceID: "instance-b", DefaultTemplate: sandboxcatalog.TemplateRef{ID: template.ID, Version: template.Version}, RequiredFeatures: []sandboxcatalog.Feature{{Name: "network-policy", Version: 1}}}
	if _, err = service.SavePolicy(t.Context(), workspaceAdmin, sandboxcatalog.SavePolicyRequest{Policy: policy}); err != nil {
		t.Fatal(err)
	}
	selection, err := service.Resolve(t.Context(), sandboxcatalog.MatchRequest{WorkspaceID: "workspace-a", Platform: "linux/arm64", RequiredFeatures: []sandboxcatalog.Feature{{Name: "secret-lease", Version: 1}}})
	if err != nil {
		t.Fatal(err)
	}
	if selection.InstanceID != "instance-b" || selection.ProtocolVersion != sandboxcatalog.ProtocolVersion || selection.RunnerAccessMode != sandboxcatalog.RunnerAccessRelay {
		t.Fatalf("selection = %#v", selection)
	}
	explicit, err := service.Resolve(t.Context(), sandboxcatalog.MatchRequest{WorkspaceID: "workspace-a", InstanceID: "instance-a", Platform: "linux/arm64"})
	if err != nil || explicit.InstanceID != "instance-a" {
		t.Fatalf("explicit = %#v, %v", explicit, err)
	}
}

func TestMatcherFailsClosedForPolicyFeaturePlatformAndCapacity(t *testing.T) {
	repository := sandboxcatalogtest.NewMemoryRepository()
	service, _ := sandboxcatalog.New(repository)
	admin := identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}}
	_, _ = service.SaveDefinition(t.Context(), admin, sandboxcatalog.SaveDefinitionRequest{Definition: fixtureDefinition()})
	instance := fixtureInstance("instance-a")
	instance.Capacity = sandboxcatalog.CapacityExhausted
	_, _ = service.SaveInstance(t.Context(), admin, sandboxcatalog.SaveInstanceRequest{Instance: instance})
	template, _ := service.PublishTemplate(t.Context(), admin, sandboxcatalog.PublishTemplateRequest{Template: fixtureTemplate()})
	policy := sandboxcatalog.WorkspacePolicy{WorkspaceID: "workspace-a", AllowedInstances: []string{instance.ID}, AllowedTemplates: []sandboxcatalog.TemplateRef{{ID: template.ID, Version: template.Version}}, DefaultInstanceID: instance.ID, DefaultTemplate: sandboxcatalog.TemplateRef{ID: template.ID, Version: template.Version}}
	_, _ = service.SavePolicy(t.Context(), admin, sandboxcatalog.SavePolicyRequest{Policy: policy})
	for _, request := range []sandboxcatalog.MatchRequest{{WorkspaceID: "workspace-a", Platform: "linux/amd64"}, {WorkspaceID: "workspace-a", Platform: "linux/arm64", RequiredFeatures: []sandboxcatalog.Feature{{Name: "snapshot-restore", Version: 1}}}, {WorkspaceID: "workspace-a", InstanceID: "outside", Platform: "linux/arm64"}} {
		if _, err := service.Resolve(t.Context(), request); !errors.Is(err, sandboxcatalog.ErrNoMatch) {
			t.Fatalf("request %#v error = %v", request, err)
		}
	}
}

func TestBootstrapRepairsDeploymentOwnedPolicyAfterBuiltinProviderSwitch(t *testing.T) {
	repository := sandboxcatalogtest.NewMemoryRepository()
	service, err := sandboxcatalog.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	bootstrap := identity.Principal{SubjectID: "bootstrap", Roles: []identity.Role{identity.RoleSystemAdmin}}

	oldDefinition := fixtureDefinition()
	oldDefinition.ID = "fusion-kubernetes"
	oldInstance := fixtureInstance("fusion-kubernetes-local")
	oldInstance.ProviderID = oldDefinition.ID
	oldTemplate := fixtureTemplate()
	oldTemplate.ID = "fusion-runner"
	oldTemplate.ProviderID = oldDefinition.ID
	if _, err = service.SaveDefinition(t.Context(), bootstrap, sandboxcatalog.SaveDefinitionRequest{Definition: oldDefinition}); err != nil {
		t.Fatal(err)
	}
	if _, err = service.SaveInstance(t.Context(), bootstrap, sandboxcatalog.SaveInstanceRequest{Instance: oldInstance}); err != nil {
		t.Fatal(err)
	}
	if _, err = service.PublishTemplate(t.Context(), bootstrap, sandboxcatalog.PublishTemplateRequest{Template: oldTemplate}); err != nil {
		t.Fatal(err)
	}

	newDefinition := fixtureDefinition()
	newDefinition.ID = "fusion-agent-sandbox"
	newInstance := fixtureInstance("fusion-agent-sandbox-local")
	newInstance.ProviderID = newDefinition.ID
	if _, err = service.SaveDefinition(t.Context(), bootstrap, sandboxcatalog.SaveDefinitionRequest{Definition: newDefinition}); err != nil {
		t.Fatal(err)
	}
	if _, err = service.SaveInstance(t.Context(), bootstrap, sandboxcatalog.SaveInstanceRequest{Instance: newInstance}); err != nil {
		t.Fatal(err)
	}
	workspaceID := "platform-engineering"
	stale := sandboxcatalog.WorkspacePolicy{
		WorkspaceID:       workspaceID,
		AllowedInstances:  []string{newInstance.ID},
		AllowedTemplates:  []sandboxcatalog.TemplateRef{{ID: oldTemplate.ID, Version: oldTemplate.Version}},
		DefaultInstanceID: newInstance.ID,
		DefaultTemplate:   sandboxcatalog.TemplateRef{ID: oldTemplate.ID, Version: oldTemplate.Version},
		RequiredFeatures:  append([]sandboxcatalog.Feature(nil), oldTemplate.RequiredFeatures...),
	}
	if _, err = service.SavePolicy(t.Context(), bootstrap, sandboxcatalog.SavePolicyRequest{Policy: stale}); err != nil {
		t.Fatal(err)
	}
	if _, err = service.Resolve(t.Context(), sandboxcatalog.MatchRequest{WorkspaceID: workspaceID, Platform: "linux/arm64"}); !errors.Is(err, sandboxcatalog.ErrNoMatch) {
		t.Fatalf("stale policy resolve error = %v, want %v", err, sandboxcatalog.ErrNoMatch)
	}

	newTemplate := fixtureTemplate()
	newTemplate.ID = "fusion-agent-sandbox-runner"
	newTemplate.ProviderID = newDefinition.ID
	if err = service.Bootstrap(t.Context(), newDefinition, newInstance, newTemplate, []string{workspaceID}); err != nil {
		t.Fatal(err)
	}
	selection, err := service.Resolve(t.Context(), sandboxcatalog.MatchRequest{WorkspaceID: workspaceID, Platform: "linux/arm64"})
	if err != nil {
		t.Fatalf("resolve after bootstrap repair: %v", err)
	}
	if selection.ProviderID != newDefinition.ID || selection.InstanceID != newInstance.ID || selection.Template.ID != newTemplate.ID {
		t.Fatalf("selection after bootstrap repair = %#v", selection)
	}
}

func TestBootstrapPreservesAdministratorOwnedWorkspacePolicy(t *testing.T) {
	repository := sandboxcatalogtest.NewMemoryRepository()
	service, _ := sandboxcatalog.New(repository)
	definition := fixtureDefinition()
	instance := fixtureInstance("instance-a")
	template := fixtureTemplate()
	workspaceID := "workspace-a"
	if err := service.Bootstrap(t.Context(), definition, instance, template, []string{workspaceID}); err != nil {
		t.Fatal(err)
	}
	bootstrapPolicy, err := repository.GetPolicy(t.Context(), workspaceID)
	if err != nil {
		t.Fatal(err)
	}
	admin := identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}}
	if _, err = service.SavePolicy(t.Context(), admin, sandboxcatalog.SavePolicyRequest{Policy: bootstrapPolicy, ExpectedRevision: bootstrapPolicy.Revision}); err != nil {
		t.Fatal(err)
	}
	newTemplate := template
	newTemplate.ID = "next-runner"
	if err = service.Bootstrap(t.Context(), definition, instance, newTemplate, []string{workspaceID}); err != nil {
		t.Fatal(err)
	}
	preserved, err := repository.GetPolicy(t.Context(), workspaceID)
	if err != nil {
		t.Fatal(err)
	}
	if preserved.UpdatedBy != admin.SubjectID || preserved.DefaultTemplate.ID != template.ID {
		t.Fatalf("administrator policy was overwritten: %#v", preserved)
	}
}

func TestBootstrapRejectsImmutableTemplateCollisionAcrossProviders(t *testing.T) {
	repository := sandboxcatalogtest.NewMemoryRepository()
	service, _ := sandboxcatalog.New(repository)
	oldDefinition := fixtureDefinition()
	oldInstance := fixtureInstance("instance-a")
	oldTemplate := fixtureTemplate()
	if err := service.Bootstrap(t.Context(), oldDefinition, oldInstance, oldTemplate, nil); err != nil {
		t.Fatal(err)
	}
	newDefinition := oldDefinition
	newDefinition.ID = "other-provider"
	newInstance := oldInstance
	newInstance.ID = "other-instance"
	newInstance.ProviderID = newDefinition.ID
	conflictingTemplate := oldTemplate
	conflictingTemplate.ProviderID = newDefinition.ID
	if err := service.Bootstrap(t.Context(), newDefinition, newInstance, conflictingTemplate, nil); !errors.Is(err, sandboxcatalog.ErrReleaseExists) {
		t.Fatalf("bootstrap collision error = %v, want %v", err, sandboxcatalog.ErrReleaseExists)
	}
}

func TestServiceAuthorizationReleaseImmutabilityAndCAS(t *testing.T) {
	repository := sandboxcatalogtest.NewMemoryRepository()
	service, _ := sandboxcatalog.New(repository)
	member := identity.Principal{SubjectID: "member", Roles: []identity.Role{identity.RoleWorkspaceMember}, WorkspaceIDs: []string{"workspace-a"}}
	if _, err := service.SaveDefinition(t.Context(), member, sandboxcatalog.SaveDefinitionRequest{Definition: fixtureDefinition()}); !errors.Is(err, sandboxcatalog.ErrForbidden) {
		t.Fatalf("member save error=%v", err)
	}
	admin := identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}}
	saved, err := service.SaveDefinition(t.Context(), admin, sandboxcatalog.SaveDefinitionRequest{Definition: fixtureDefinition()})
	if err != nil {
		t.Fatal(err)
	}
	request := sandboxcatalog.SaveDefinitionRequest{Definition: saved, ExpectedRevision: saved.Revision}
	request.Definition.Name = "Updated"
	if _, err = service.SaveDefinition(t.Context(), admin, request); err != nil {
		t.Fatal(err)
	}
	if _, err = service.SaveDefinition(t.Context(), admin, request); !errors.Is(err, sandboxcatalog.ErrRevisionConflict) {
		t.Fatalf("stale save error=%v", err)
	}
	_, _ = service.SaveInstance(t.Context(), admin, sandboxcatalog.SaveInstanceRequest{Instance: fixtureInstance("instance-a")})
	if _, err = service.PublishTemplate(t.Context(), admin, sandboxcatalog.PublishTemplateRequest{Template: fixtureTemplate()}); err != nil {
		t.Fatal(err)
	}
	if _, err = service.PublishTemplate(t.Context(), admin, sandboxcatalog.PublishTemplateRequest{Template: fixtureTemplate()}); !errors.Is(err, sandboxcatalog.ErrReleaseExists) {
		t.Fatalf("duplicate release error=%v", err)
	}
}

func TestBootstrapMovesOnlyBootstrapManagedPolicyToNewTemplate(t *testing.T) {
	repository := sandboxcatalogtest.NewMemoryRepository()
	service, _ := sandboxcatalog.New(repository)
	definition := fixtureDefinition()
	instance := fixtureInstance("instance-a")
	first := fixtureTemplate()
	if err := service.Bootstrap(t.Context(), definition, instance, first, []string{"workspace-a"}); err != nil {
		t.Fatal(err)
	}
	second := first
	second.Version = "1.0.0-bbbbbbbbbbbb"
	second.Artifact.Digest = "sha256:" + repeat("b", 64)
	if err := service.Bootstrap(t.Context(), definition, instance, second, []string{"workspace-a"}); err != nil {
		t.Fatal(err)
	}
	policy, err := repository.GetPolicy(t.Context(), "workspace-a")
	if err != nil {
		t.Fatal(err)
	}
	if policy.DefaultTemplate.Version != second.Version || policy.Revision != 2 || policy.UpdatedBy != "bootstrap" {
		t.Fatalf("bootstrap policy = %#v", policy)
	}

	admin := identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}}
	if _, err = service.SavePolicy(t.Context(), admin, sandboxcatalog.SavePolicyRequest{Policy: policy, ExpectedRevision: policy.Revision}); err != nil {
		t.Fatal(err)
	}
	third := second
	third.Version = "1.0.0-cccccccccccc"
	third.Artifact.Digest = "sha256:" + repeat("c", 64)
	if err = service.Bootstrap(t.Context(), definition, instance, third, []string{"workspace-a"}); err != nil {
		t.Fatal(err)
	}
	preserved, _ := repository.GetPolicy(t.Context(), "workspace-a")
	if preserved.DefaultTemplate.Version != second.Version || preserved.UpdatedBy != "admin" {
		t.Fatalf("administrator policy was overwritten: %#v", preserved)
	}
}

func fixtureDefinition() sandboxcatalog.ProviderDefinition {
	return sandboxcatalog.ProviderDefinition{ID: "agent-sandbox", Name: "Agent Sandbox", ProtocolVersions: []string{sandboxcatalog.ProtocolVersion}, Features: []sandboxcatalog.Feature{{Name: "lifecycle", Version: 1}, {Name: "network-policy", Version: 1}, {Name: "runner-access", Version: 1}, {Name: "secret-lease", Version: 1}}, ArtifactKinds: []sandboxcatalog.ArtifactKind{sandboxcatalog.ArtifactOCIImage}, Platforms: []string{"linux/arm64"}}
}
func fixtureInstance(id string) sandboxcatalog.ProviderInstance {
	return sandboxcatalog.ProviderInstance{ID: id, ProviderID: "agent-sandbox", Endpoint: "builtin://agent-sandbox", ProtocolVersions: []string{sandboxcatalog.ProtocolVersion}, Features: fixtureDefinition().Features, ArtifactKinds: []sandboxcatalog.ArtifactKind{sandboxcatalog.ArtifactOCIImage}, Platforms: []string{"linux/arm64"}, RunnerAccessModes: []sandboxcatalog.RunnerAccessMode{sandboxcatalog.RunnerAccessDirect, sandboxcatalog.RunnerAccessRelay}, State: sandboxcatalog.InstanceEnabled, Capacity: sandboxcatalog.CapacityAvailable}
}
func fixtureTemplate() sandboxcatalog.TemplateRelease {
	return sandboxcatalog.TemplateRelease{ID: "default-runner", Version: "1.0.0", ProviderID: "agent-sandbox", Artifact: sandboxcatalog.RuntimeArtifactRef{Kind: sandboxcatalog.ArtifactOCIImage, Reference: "registry.example/fusion", Digest: "sha256:" + repeat("a", 64), Platform: "linux/arm64"}, Platforms: []string{"linux/arm64"}, RequiredFeatures: []sandboxcatalog.Feature{{Name: "lifecycle", Version: 1}, {Name: "network-policy", Version: 1}}}
}
func repeat(value string, count int) string {
	result := ""
	for range count {
		result += value
	}
	return result
}
