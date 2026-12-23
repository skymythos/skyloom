package assetlibrary_test

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	assetlibrarytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/assetlibrarytest"
	"gopkg.in/yaml.v3"
)

var managedRolePayloadFixtures = []string{
	`kind: agent
name: fusion-architect
displayName: Fusion 架构师
content:
  agentKind: fusion_managed_role
  schemaVersion: v1
  name: Fusion 架构师
  description: 负责领域边界、系统设计、技术取舍及可演进的实施和迁移方案。
  version: 1.0.0
  instructions: |-
    你是 Fusion 的架构师。
  capabilityRefs: []
  roles:
    - architect
`,
	`kind: agent
name: fusion-architect-en
displayName: Fusion Architect
content:
  agentKind: fusion_managed_role
  schemaVersion: v1
  name: Fusion Architect
  description: Owns domain boundaries, system design, technical trade-offs, and evolvable migration plans.
  version: 1.0.0
  instructions: |-
    You are Fusion's architect.
  capabilityRefs: []
  roles:
    - architect
`,
}

func TestLocalizedAgentHubRolePayloadsCreatePromoteAndReadBack(t *testing.T) {
	service, err := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	if err != nil {
		t.Fatal(err)
	}
	if err = service.SetAgentCapabilityValidator(managedCapabilityValidatorFunc(func(_ context.Context, _ identity.Principal, workspaceID string, _ []assetlibrary.ManagedCapabilityReference) error {
		if workspaceID != "workspace-a" {
			return assetlibrary.ErrInvalid
		}
		return nil
	})); err != nil {
		t.Fatal(err)
	}
	author := principal("role-author", "workspace-a", identity.WorkspaceMember)
	for index, rawYAML := range managedRolePayloadFixtures {
		var source map[string]any
		if err = yaml.Unmarshal([]byte(rawYAML), &source); err != nil {
			t.Fatalf("decode YAML fixture %d: %v", index, err)
		}
		encoded, err := json.Marshal(source)
		if err != nil {
			t.Fatalf("encode JSON fixture %d: %v", index, err)
		}
		var payload struct {
			Kind        assetlibrary.Kind `json:"kind"`
			Name        string            `json:"name"`
			DisplayName string            `json:"displayName"`
			Content     json.RawMessage   `json:"content"`
		}
		if err = json.Unmarshal(encoded, &payload); err != nil {
			t.Fatalf("decode fixture %d: %v", index, err)
		}
		parsed, err := assetlibrary.ParseAgentContent(payload.Content)
		if err != nil || payload.Kind != assetlibrary.KindAgent || payload.Name == "" || payload.DisplayName == "" || parsed.ExecutionKind != assetlibrary.AgentExecutionManagedRole || parsed.ManagedRole == nil || parsed.ManagedRole.SchemaVersion != "v1" {
			t.Fatalf("role payload %d = %#v, parsed = %#v, err = %v", index, payload, parsed, err)
		}
		created, err := service.Create(t.Context(), author, assetlibrary.CreateRequest{WorkspaceID: "workspace-a", Kind: payload.Kind, Name: payload.Name, DisplayName: payload.DisplayName, Content: payload.Content})
		if err != nil || created.Scope != assetlibrary.ScopeWorkspace || created.Draft == nil {
			t.Fatalf("create fixture %d = %#v, %v", index, created, err)
		}
		promoted, err := service.Publish(t.Context(), author, assetlibrary.PublishRequest{AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, Version: "1.0.0", Notes: "publish bundled role", ExpectedRevision: created.Revision})
		if err != nil || promoted.Scope != assetlibrary.ScopeWorkspace || len(promoted.Releases) != 1 || promoted.Releases[0].Scope != assetlibrary.ScopeWorkspace {
			t.Fatalf("promote fixture %d = %#v, %v", index, promoted, err)
		}
		readBack, err := service.Get(t.Context(), author, promoted.ID)
		if err != nil || readBack.Scope != assetlibrary.ScopeWorkspace || len(readBack.Releases) != 1 {
			t.Fatalf("read back fixture %d = %#v, %v", index, readBack, err)
		}
		release := readBack.Releases[0]
		if release.Version != "1.0.0" || release.Digest == "" {
			t.Fatalf("published release %d = %#v", index, release)
		}
		parsed.ManagedRole.DisplayName = payload.DisplayName
		publishedContent, err := assetlibrary.ParseAgentContent(release.Content)
		if err != nil || publishedContent.ExecutionKind != assetlibrary.AgentExecutionManagedRole || publishedContent.ManagedRole == nil || !reflect.DeepEqual(publishedContent.ManagedRole, parsed.ManagedRole) {
			t.Fatalf("read back managed role %d = %#v, %v", index, publishedContent, err)
		}
	}
}
