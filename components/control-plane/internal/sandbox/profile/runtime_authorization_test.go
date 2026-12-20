package environmentconfig_test

import (
	"errors"
	"strings"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	ec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	sandboxprofiletest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/sandboxprofiletest"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
)

// 已获资产权限不代表可使用任意环境；缓存重放也必须重新校验环境权限与工作区。
func TestArtifactResolutionRechecksEnvironmentScopeBeforeSecrets(t *testing.T) {
	for _, runtime := range []bool{false, true} {
		t.Run(map[bool]string{false: "snapshot", true: "runtime"}[runtime], func(t *testing.T) {
			service, _ := ec.New(sandboxprofiletest.NewMemoryRepository(), testCipher{}, &allowAuthorizer{})
			environment, err := service.SaveEnvironment(t.Context(), admin(), ec.SaveEnvironmentRequest{Environment: ec.Environment{Name: "Private", WorkspaceID: "workspace-b"}})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := service.SavePlatformValue(t.Context(), admin(), ec.SaveValueRequest{EnvironmentID: environment.ID, Key: "TOKEN", Value: "private-environment-secret"}); err != nil {
				t.Fatal(err)
			}
			content := []byte(`{"mcpServers":{"docs":{"url":"https://docs.example/mcp","headers":{"Authorization":"Bearer {{platform.TOKEN}}"}}}}`)
			if err := service.SetMCPTemplateSource(staticMCPSource{release: ec.Release{Version: "1", Content: content, PlatformKeys: []string{"TOKEN"}}}); err != nil {
				t.Fatal(err)
			}
			resolve := func(principal iam.Principal, workspace, use string) error {
				if runtime {
					_, err := service.ResolveRuntime(t.Context(), principal, workspace, use, &artifactruntime.Selection{EnvironmentID: environment.ID, Artifacts: []artifactruntime.Binding{{Kind: "mcp", ID: "docs", Version: "1", TemplateVersion: "1"}}})
					return err
				}
				_, err := service.ResolveForUse(t.Context(), principal, ec.ResolveRequest{ArtifactKind: ec.ArtifactMCP, ArtifactID: "docs", ArtifactVersion: "1", TemplateVersion: "1", WorkspaceID: workspace, EnvironmentID: environment.ID, UseID: use})
				return err
			}
			owner := iam.Principal{SubjectID: "member", WorkspaceIDs: []string{"workspace-b"}}
			if err := resolve(owner, "workspace-b", "cached"); err != nil {
				t.Fatal(err)
			}
			removed := iam.Principal{SubjectID: owner.SubjectID, WorkspaceIDs: []string{"workspace-a"}}
			if err := resolve(removed, "workspace-b", "cached"); !errors.Is(err, ec.ErrForbidden) {
				t.Errorf("cached resolution after environment membership removal = %v", err)
			}
			for _, memberships := range [][]string{{"workspace-a"}, {"workspace-a", "workspace-b"}} {
				for _, use := range []string{"fresh-" + strings.Join(memberships, "-"), "cached"} {
					principal := iam.Principal{SubjectID: owner.SubjectID, WorkspaceIDs: memberships}
					if err := resolve(principal, "workspace-a", use); !errors.Is(err, ec.ErrForbidden) {
						t.Errorf("memberships=%v use=%s: cross-workspace secret resolution = %v", memberships, use, err)
					}
				}
			}
		})
	}
}
