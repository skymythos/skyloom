package v1alpha1

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestEncodeDecodeStrictRoundTripIsDeterministic(t *testing.T) {
	manifest := validManifest()
	first, firstDigest, err := Encode(manifest)
	if err != nil {
		t.Fatal(err)
	}
	second, secondDigest, err := Encode(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first, second) || firstDigest != secondDigest || !strings.HasPrefix(firstDigest, "sha256:") {
		t.Fatalf("manifest encoding is not deterministic: %q %q", firstDigest, secondDigest)
	}
	decoded, err := DecodeStrict(first, firstDigest)
	if err != nil {
		t.Fatal(err)
	}
	if decoded.Spec.Task.Sandbox.Services.CodeServer.Port != DefaultCodeServerPort || decoded.Spec.Task.Sandbox.Services.Terminal.Port != DefaultTerminalPort {
		t.Fatalf("developer services lost: %#v", decoded.Spec.Task.Sandbox.Services)
	}
}

func TestModelCapabilityLimitsRoundTripAndOmitWhenUnknown(t *testing.T) {
	manifest := validManifest()
	model := &manifest.Spec.Flow.WorkNodes[0].Agent.Model
	model.ContextWindowTokens = 262144
	model.MaxOutputTokens = 16384
	content, _, err := Encode(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(content, []byte("contextWindowTokens: 262144")) || !bytes.Contains(content, []byte("maxOutputTokens: 16384")) {
		t.Fatalf("model capabilities were not serialized: %s", content)
	}
	decoded, err := DecodeStrict(content, "")
	if err != nil || decoded.Spec.Flow.WorkNodes[0].Agent.Model.ContextWindowTokens != 262144 || decoded.Spec.Flow.WorkNodes[0].Agent.Model.MaxOutputTokens != 16384 {
		t.Fatalf("YAML capability round trip = %#v, %v", decoded.Spec.Flow.WorkNodes[0].Agent.Model, err)
	}
	jsonContent, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err = DecodeStrict(jsonContent, "")
	if err != nil || decoded.Spec.Flow.WorkNodes[0].Agent.Model.ContextWindowTokens != 262144 || decoded.Spec.Flow.WorkNodes[0].Agent.Model.MaxOutputTokens != 16384 {
		t.Fatalf("JSON capability parsing = %#v, %v", decoded.Spec.Flow.WorkNodes[0].Agent.Model, err)
	}

	manifest = validManifest()
	content, _, err = Encode(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(content, []byte("contextWindowTokens:")) || bytes.Contains(content, []byte("maxOutputTokens:")) {
		t.Fatalf("unknown model capabilities must remain absent: %s", content)
	}
	if _, err := DecodeStrict(content, ""); err != nil {
		t.Fatalf("YAML without model capabilities must stay compatible: %v", err)
	}
}

func TestDecodeStrictRejectsUnknownFieldsAndDigestMismatch(t *testing.T) {
	content, digest, err := Encode(validManifest())
	if err != nil {
		t.Fatal(err)
	}
	unknown := append(append([]byte(nil), content...), []byte("unexpected: true\n")...)
	if _, err := DecodeStrict(unknown, ""); err == nil || !strings.Contains(err.Error(), "field unexpected not found") {
		t.Fatalf("unknown field error = %v", err)
	}
	if _, err := DecodeStrict(content, strings.Replace(digest, "a", "b", 1)); err == nil || !strings.Contains(err.Error(), "digest mismatch") {
		t.Fatalf("digest error = %v", err)
	}
}

func TestManifestUsesWorknodesAndRejectsLegacyStages(t *testing.T) {
	content, _, err := Encode(validManifest())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(content, []byte("worknodes:")) || bytes.Contains(content, []byte("stages:")) {
		t.Fatal("执行清单必须只输出 worknodes 集合")
	}
	legacy := bytes.Replace(content, []byte("worknodes:"), []byte("stages:"), 1)
	if _, err := DecodeStrict(legacy, ""); err == nil || !strings.Contains(err.Error(), "field stages not found") {
		t.Fatalf("旧字段必须明确拒绝，不能静默丢失节点: %v", err)
	}
}

func TestValidateRejectsStageDeveloperAccessAndUnsafeWorkspaceBySchema(t *testing.T) {
	content, _, err := Encode(validManifest())
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := yaml.Unmarshal(content, &raw); err != nil {
		t.Fatal(err)
	}
	stage := raw["spec"].(map[string]any)["flow"].(map[string]any)["worknodes"].([]any)[0].(map[string]any)
	stage["developerAccess"] = map[string]any{"enabled": false}
	content, err = yaml.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeStrict(content, ""); err == nil || !strings.Contains(err.Error(), "field developerAccess not found") {
		t.Fatalf("stage developer access must be rejected, got %v", err)
	}
	manifest := validManifest()
	manifest.Spec.Flow.WorkNodes[0].Workspace = "/tmp/outside"
	if _, _, err := Encode(manifest); err == nil || !strings.Contains(err.Error(), "inside Task worknodes root") {
		t.Fatalf("unsafe workspace error = %v", err)
	}
	manifest = validManifest()
	manifest.Spec.Task.Sandbox.Services.CodeServer.ListenAddress = "0.0.0.0"
	if _, _, err := Encode(manifest); err == nil || !strings.Contains(err.Error(), "loopback") {
		t.Fatalf("non-loopback developer service error = %v", err)
	}
}

func TestParseDuration(t *testing.T) {
	duration, err := ParseDuration("PT1H30M5S")
	if err != nil || duration.String() != "1h30m5s" {
		t.Fatalf("duration = %s, %v", duration, err)
	}
	for _, invalid := range []string{"45m", "PT", "PT1D", "PTM"} {
		if _, err := ParseDuration(invalid); err == nil {
			t.Fatalf("expected %q to fail", invalid)
		}
	}
}

func TestValidateRejectsCyclicFlowAndInvalidAdvancedSettings(t *testing.T) {
	manifest := validManifest()
	second := manifest.Spec.Flow.WorkNodes[0]
	second.ID, second.Workspace = "review", manifest.Spec.Task.Workspace+"/worknodes/review"
	manifest.Spec.Flow.WorkNodes[0].DependsOn = []string{"review"}
	second.DependsOn = []string{"code"}
	manifest.Spec.Flow.WorkNodes = append(manifest.Spec.Flow.WorkNodes, second)
	if _, _, err := Encode(manifest); err == nil || !strings.Contains(err.Error(), "dependency cycle") {
		t.Fatalf("cyclic Flow error = %v", err)
	}

	manifest = validManifest()
	manifest.Spec.Flow.WorkNodes[0].Agent.Hooks = []RuntimeHook{{Name: "audit", Version: "1.0.0"}}
	if _, _, err := Encode(manifest); err == nil || !strings.Contains(err.Error(), "runtime hook") {
		t.Fatalf("invalid hook error = %v", err)
	}
	manifest = validManifest()
	manifest.Spec.Flow.WorkNodes[0].Agent.Hooks = []RuntimeHook{{Name: "knowledge-quality", Version: "1.0.0", Phase: "skill.complete", Enabled: true, FailurePolicy: "continue", Timeout: "PT1S"}}
	if _, _, err := Encode(manifest); err == nil || !strings.Contains(err.Error(), "unsupported") {
		t.Fatalf("unsupported hook phase error = %v", err)
	}
	manifest = validManifest()
	manifest.Spec.Flow.WorkNodes[0].Agent.Hooks = []RuntimeHook{{Name: "knowledge-quality", Version: "1.0.0", Phase: "worknode.complete", Enabled: true, FailurePolicy: "continue", Timeout: "PT1S"}}
	if _, _, err := Encode(manifest); err != nil {
		t.Fatalf("valid platform hook error = %v", err)
	}
	manifest = validManifest()
	manifest.Spec.Flow.WorkNodes[0].Environment = []EnvironmentVariable{{Name: "TOKEN", Value: "literal", ValueFromSystemEnv: "TOKEN"}}
	if _, _, err := Encode(manifest); err == nil || !strings.Contains(err.Error(), "environment variable") {
		t.Fatalf("ambiguous environment error = %v", err)
	}
}

func TestValidateAcceptsAllRequirementSourceShapes(t *testing.T) {
	manifest := validManifest()
	markdownAuth := Authentication{Type: "aws-sigv4", RegionFromSystemEnv: "AWS_REGION", AccessKeyIDFromSystemEnv: "AWS_ACCESS_KEY_ID", SecretAccessKeyFromSystemEnv: "AWS_SECRET_ACCESS_KEY"}
	manifest.Spec.Task.Requirement.Sources = []RequirementSource{
		{ID: "prd", Kind: "markdown", Title: "PRD", Required: true, URI: "s3://task-inputs/task-1/prd.md", MediaType: "text/markdown", Authentication: &markdownAuth},
		{ID: "issue", Kind: "git-issue", Title: "Issue", Required: true, Connector: &Connector{Name: "github-issue", Version: "1.0.0", Address: "https://api.github.com", Authentication: Authentication{Type: "bearer", TokenFromSystemEnv: "FUSION_GITHUB_TOKEN"}, Headers: map[string]Header{"X-Fusion-Task-Id": {ValueFromManifest: "metadata.taskId"}}}, Locator: map[string]any{"url": "https://github.com/example/repo/issues/1"}},
		{ID: "lark", Kind: "lark-doc", Title: "Lark", Required: true, Connector: &Connector{Name: "lark-document", Version: "1.0.0", Address: "https://open.feishu.cn", Authentication: Authentication{Type: "bearer", TokenFromSystemEnv: "FUSION_LARK_ACCESS_TOKEN"}}, Locator: map[string]any{"documentToken": "doc"}},
		{ID: "slack", Kind: "slack-message", Title: "Slack", Connector: &Connector{Name: "slack-message", Version: "1.0.0", Address: "https://slack.com/api", Authentication: Authentication{Type: "bearer", TokenFromSystemEnv: "FUSION_SLACK_ACCESS_TOKEN"}}, Locator: map[string]any{"channelId": "C1", "messageTs": "1.0"}},
	}
	if _, _, err := Encode(manifest); err != nil {
		t.Fatal(err)
	}
}

func validManifest() Manifest {
	taskWorkspace := "/workspace/tasks/task-1"
	return Manifest{
		APIVersion: APIVersion, Kind: Kind,
		Metadata: Metadata{ID: "aem-task-1", Revision: 1, TaskID: "task-1", WorkspaceID: "workspace-1", ProjectID: "project-1", CreatedByUserID: "user-1", GeneratedAt: "2026-08-15T10:30:00Z"},
		Spec: Spec{
			Platform: Platform{Observability: Observability{Mode: ObservabilityModeFull}},
			Task: Task{
				Title: "Implement manifest", Workspace: taskWorkspace,
				Sandbox: Sandbox{Services: SandboxServices{
					CodeServer: DeveloperService{ListenAddress: "127.0.0.1", Port: DefaultCodeServerPort, Workspace: taskWorkspace},
					Terminal:   TerminalService{ListenAddress: "127.0.0.1", Port: DefaultTerminalPort, Transport: "websocket", WorkingDirectory: taskWorkspace},
				}},
				Repository:  Repository{RepositoryID: "repository-fusion", Provider: "github", CloneURL: "https://github.com/SkyMythos-ai/fusion-harness.git", BaseBranch: "main", DeliveryBranch: "fusion/task-1", CloneBasePath: taskWorkspace + "/repository", Authentication: Authentication{Type: "bearer", TokenFromSystemEnv: "FUSION_GIT_TOKEN"}},
				Requirement: Requirement{Title: "Implement manifest"},
				Inputs:      map[string]LiteralValue{"target": {Type: "string", Value: "runner"}},
			},
			Flow: Flow{
				Source: FlowSource{Kind: "FlowRelease", Name: "feature-delivery", Version: "1.0.0"},
				Policy: FlowPolicy{Recovery: RecoveryPolicy{MaxAttemptsPerStage: 3, MaxRetriesPerAttempt: 1, MaxReworksPerTarget: 1, MaxTotalReworks: 2, MaxGateRepairsPerAttempt: 1}, Failure: FailurePolicy{BlockDependentStages: true, ContinueIndependentBranches: true}},
				WorkNodes: []Stage{{
					ID: "code", DisplayName: "Code", Workspace: taskWorkspace + "/worknodes/code", WorkspaceLayout: StageWorkspaceLayoutV1,
					Inputs: map[string]InputBinding{"repository": {From: "task.repository"}}, Outputs: []StageOutput{{Name: "change", Type: "document", Path: "change.md", Required: true}},
					Agent:  Agent{Model: Model{Provider: "openai", Name: "gpt-5-codex", Profile: "coding", Gateway: ModelGateway{ID: "gateway-1", Revision: 1, CredentialRevision: 1, Address: "https://gateway.example/v1", APIKeyFromSystemEnv: "FUSION_LLM_GATEWAY_API_KEY"}}, Runtime: AgentRuntime{Name: "opencode", Version: "embedded", Profile: VersionReference{Name: "autonomous-coding", Version: "1.0.0"}, Adapter: VersionReference{Name: "opencode-adapter", Version: "1.0.0"}, Resolution: RuntimeResolution{ResolvedBy: "control-plane", Mapping: "embedded-opencode", MappingRevision: "1", ModelKey: "openai/gpt-5-codex"}, Settings: RuntimeSettings{SessionMode: "persistent-per-task"}}},
					Prompt: "Implement the requested change.", AttemptBudget: AttemptBudget{Timeout: "PT45M"}, Interaction: Interaction{Questions: InteractionPolicy{Enabled: true, Timeout: "PT24H", OnTimeout: "fail-task"}, Approval: InteractionPolicy{}}, UnitGate: &UnitGate{Shell: "bash", Command: "go test ./..."},
				}},
			},
		},
	}
}
