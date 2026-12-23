package application

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	skillbundle "github.com/SkyMythos-ai/fusion-harness/libraries/platform/capabilitybundle"
)

type previewModelsFixture struct {
	lock        workspaceagent.ModelLock
	model       modelconfig.FrozenModel
	err         error
	selectedRef workspaceagent.ModelRef
	selected    bool
}

func (f *previewModelsFixture) Lock(context.Context) (workspaceagent.ModelLock, error) {
	return f.lock, f.err
}

func (f *previewModelsFixture) Resolve(context.Context, workspaceagent.ModelLock) (modelconfig.FrozenModel, error) {
	return f.model, f.err
}

func (f *previewModelsFixture) LockModel(_ context.Context, ref workspaceagent.ModelRef, _ string) (workspaceagent.ModelLock, error) {
	f.selected, f.selectedRef = true, ref
	return f.lock, f.err
}

type previewSkillsFixture struct {
	items     []capabilityregistry.Capability
	bundle    capabilityregistry.InstallableSkillBundle
	listErr   error
	bundleErr error
	requests  []capabilityregistry.ReleaseBundleRequest
}

func (f *previewSkillsFixture) List(context.Context, iam.Principal, capabilityregistry.ListRequest) ([]capabilityregistry.Capability, error) {
	return f.items, f.listErr
}

func (f *previewSkillsFixture) GetInstallableSkillBundle(_ context.Context, _ iam.Principal, request capabilityregistry.ReleaseBundleRequest) (capabilityregistry.InstallableSkillBundle, error) {
	f.requests = append(f.requests, request)
	return f.bundle, f.bundleErr
}

func previewFixtureRuntime() *platformAssistantRuntimeFixture {
	return &platformAssistantRuntimeFixture{result: agentruntimeRuntimeResult("已核对来源后再总结")}
}

func previewTestPrincipal() iam.Principal {
	return iam.Principal{SubjectID: "alice", Status: iam.UserActive, WorkspaceIDs: []string{"ws"}}
}

func previewTestRequest() employee.PreviewRequest {
	return employee.PreviewRequest{
		DisplayName: "研究助理",
		Prompt:      "总结这份资料",
		Configuration: employee.Configuration{
			Responsibility: "核对来源",
			Instructions:   "先核对来源再回答",
			Capabilities: []employee.CapabilityRef{
				{Kind: "skill", Name: "cite", Version: "1.0.0", Digest: "sha256:skill-digest", AssetID: "skill-id"},
				{Kind: "mcp", Name: "search", Version: "1.0.0", Digest: "sha256:mcp-digest", AssetID: "mcp-id"},
			},
		},
		ExecutionScope: employee.ExecutionScope{WorkspaceID: "ws"},
	}
}

func previewFixtureSkills() *previewSkillsFixture {
	return &previewSkillsFixture{
		bundle: capabilityregistry.InstallableSkillBundle{
			Name:   "cite",
			SHA256: "skill-digest",
			Files:  []skillbundle.File{{Path: "SKILL.md", Mode: 0o644, Content: []byte("# 核对来源\n逐项列出出处。")}},
		},
	}
}

func findPreviewDependency(t *testing.T, dependencies []employee.PreviewDependency, kind, name string) employee.PreviewDependency {
	t.Helper()
	for _, dependency := range dependencies {
		if dependency.Kind == kind && dependency.Name == name {
			return dependency
		}
	}
	t.Fatalf("dependency %s/%s missing from %#v", kind, name, dependencies)
	return employee.PreviewDependency{}
}

func TestEmployeePreviewRunsModelWithSkillAndMarksMCPDisconnected(t *testing.T) {
	t.Parallel()
	runtime := previewFixtureRuntime()
	skills := previewFixtureSkills()
	models := &previewModelsFixture{lock: workspaceagent.ModelLock{LogicalModel: "model-a"}, model: modelconfig.FrozenModel{Model: "model-a"}}
	preview := employeePreview{runtime: runtime, models: models, skills: skills}

	result, err := preview.Preview(t.Context(), previewTestPrincipal(), previewTestRequest())
	if err != nil {
		t.Fatal(err)
	}
	if result.Output != "已核对来源后再总结" || result.Model != "model-a" || result.Persisted {
		t.Fatalf("result = %#v", result)
	}
	if !strings.Contains(runtime.request.SystemPrompt, "先核对来源再回答") || !strings.Contains(runtime.request.SystemPrompt, "逐项列出出处") {
		t.Fatalf("system prompt = %q", runtime.request.SystemPrompt)
	}
	if runtime.request.UserMessage != "总结这份资料" {
		t.Fatalf("user message = %q", runtime.request.UserMessage)
	}
	if len(runtime.request.AdditionalTools) != 0 || runtime.request.ToolDefinitions != nil || runtime.request.ToolExecutor != nil {
		t.Fatalf("preview wired tools: %#v", runtime.request)
	}
	skill := findPreviewDependency(t, result.Dependencies, "skill", "cite")
	if skill.Status != "connected" || skill.Version != "1.0.0" {
		t.Fatalf("skill dependency = %#v", skill)
	}
	mcp := findPreviewDependency(t, result.Dependencies, "mcp", "search")
	if mcp.Status != "not_connected" || mcp.Reason != "mcp_not_connected" {
		t.Fatalf("mcp dependency = %#v", mcp)
	}
	if !strings.Contains(strings.Join(result.Limitations, ","), "mcp_not_connected") {
		t.Fatalf("limitations = %#v", result.Limitations)
	}
	if len(skills.requests) != 1 || skills.requests[0].CapabilityID != "skill-id" || skills.requests[0].Version != "1.0.0" {
		t.Fatalf("skill requests = %#v", skills.requests)
	}
}

func TestEmployeePreviewReportsUnavailableSkillAndStillRunsModel(t *testing.T) {
	t.Parallel()
	runtime := previewFixtureRuntime()
	skills := previewFixtureSkills()
	skills.bundleErr = capabilityregistry.ErrNotFound
	models := &previewModelsFixture{lock: workspaceagent.ModelLock{LogicalModel: "model-a"}, model: modelconfig.FrozenModel{Model: "model-a"}}
	preview := employeePreview{runtime: runtime, models: models, skills: skills}

	result, err := preview.Preview(t.Context(), previewTestPrincipal(), previewTestRequest())
	if err != nil {
		t.Fatal(err)
	}
	if !runtime.called || result.Output == "" {
		t.Fatalf("model was not called: %#v", result)
	}
	skill := findPreviewDependency(t, result.Dependencies, "skill", "cite")
	if skill.Status != "unavailable" || skill.Reason != "skill_not_found" {
		t.Fatalf("skill dependency = %#v", skill)
	}
	if !strings.Contains(strings.Join(result.Limitations, ","), "skill_unavailable") {
		t.Fatalf("limitations = %#v", result.Limitations)
	}
}

func TestEmployeePreviewUsesDraftModelReference(t *testing.T) {
	t.Parallel()
	runtime := previewFixtureRuntime()
	models := &previewModelsFixture{lock: workspaceagent.ModelLock{LogicalModel: "model-b"}, model: modelconfig.FrozenModel{Model: "model-b"}}
	preview := employeePreview{runtime: runtime, models: models, skills: previewFixtureSkills()}
	request := previewTestRequest()
	request.Configuration.DefaultModel = &employee.ModelRef{GatewayID: "models", Model: "model-b"}
	request.Configuration.Capabilities = nil

	result, err := preview.Preview(t.Context(), previewTestPrincipal(), request)
	if err != nil {
		t.Fatal(err)
	}
	if !models.selected || models.selectedRef.GatewayID != "models" || models.selectedRef.Model != "model-b" {
		t.Fatalf("selected ref = %#v", models.selectedRef)
	}
	if result.Model != "model-b" {
		t.Fatalf("result = %#v", result)
	}
}

func TestEmployeePreviewRequiresPersonalCredential(t *testing.T) {
	t.Parallel()
	models := &previewModelsFixture{err: workspaceagent.ErrPersonalCredentialUnavailable}
	preview := employeePreview{runtime: previewFixtureRuntime(), models: models, skills: previewFixtureSkills()}
	if _, err := preview.Preview(t.Context(), previewTestPrincipal(), previewTestRequest()); !errors.Is(err, employee.ErrPersonalCredentialRequired) {
		t.Fatalf("Preview() error = %v", err)
	}
}

func agentruntimeRuntimeResult(text string) agentruntime.RuntimeResult {
	return agentruntime.RuntimeResult{Text: text}
}
