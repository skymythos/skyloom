package application

import (
	"context"
	"strings"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration/managedruntime"
	capabilityprovisioner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning/capabilityprovisioner"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type recordingProvisioner struct {
	skills [][]string
}

func (p *recordingProvisioner) Prepare(_ context.Context, _ identity.Principal, request capabilityprovisioner.Request) (capabilityprovisioner.Result, error) {
	names := []string{}
	if request.FrozenFlow != nil {
		for _, node := range request.FrozenFlow.WorkNodes {
			names = append(names, node.Skills...)
		}
	}
	p.skills = append(p.skills, names)
	return capabilityprovisioner.Result{}, nil
}

func TestPrepareForwardsOnlyTheSelectedCapabilityRefs(t *testing.T) {
	t.Parallel()
	provisioner := &recordingProvisioner{}
	principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"ws"}}
	skill := func(name, digest string) assetlibrary.ManagedCapabilityReference {
		return assetlibrary.ManagedCapabilityReference{Kind: "skill", Name: name, Version: "1.0.0", Digest: digest}
	}
	prepare := func(refs []assetlibrary.ManagedCapabilityReference) error {
		_, err := prepareManagedRoleCapabilities(t.Context(), principal, provisioner, managedruntime.StartRequest{
			InvocationID: "invoke-" + refs[0].Name,
			Workspace:    managedruntime.WorkspaceBinding{WorkspaceID: "ws"},
			Definition:   managedruntime.Definition{ReleaseID: "release", ReleaseDigest: "sha256:release", RolePrompt: "Act as the role.", Capabilities: refs},
		})
		return err
	}
	goDigest := "sha256:" + strings.Repeat("a", 64)
	javaDigest := "sha256:" + strings.Repeat("b", 64)
	if err := prepare([]assetlibrary.ManagedCapabilityReference{skill("go", goDigest)}); err != nil {
		t.Fatal(err)
	}
	if err := prepare([]assetlibrary.ManagedCapabilityReference{skill("java", javaDigest)}); err != nil {
		t.Fatal(err)
	}
	if len(provisioner.skills) != 2 || len(provisioner.skills[0]) != 1 || provisioner.skills[0][0] != "go@1.0.0" || provisioner.skills[1][0] != "java@1.0.0" {
		t.Fatalf("projected skills = %#v", provisioner.skills)
	}
}
