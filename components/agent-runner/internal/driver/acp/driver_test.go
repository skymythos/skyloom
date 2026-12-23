package acpdriver

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentbridge"
	agentdriver "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/driver"
	dagrun "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/dag"
	nativecore "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/harness"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/model"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/sessiongateway"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
	modelv1 "github.com/SkyMythos-ai/fusion-harness/contracts/model/v1"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
	llmcost "github.com/SkyMythos-ai/fusion-harness/libraries/platform/llmpricing"
	acp "github.com/coder/acp-go-sdk"
	"github.com/coder/websocket"
)

func TestDriverExecutesFrozenACPStageAndProjectsEvents(t *testing.T) {
	root := t.TempDir()
	work := filepath.Join(root, "work")
	attempt := filepath.Join(root, "attempt")
	output := filepath.Join(attempt, "outputs")
	for _, directory := range []string{work, output} {
		if err := os.MkdirAll(directory, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	resolved := model.Resolved{GatewayID: "gateway", GatewayRevision: 1, CredentialRevision: 2, Model: "profile", ProviderID: "openai", ModelID: "gpt-test", BaseURL: "https://gateway.invalid/v1", Secret: "secret"}
	var mu sync.Mutex
	var events []dagrun.Event
	driver, err := New(Config{Adapters: map[string]Adapter{"codex": {RuntimeID: "codex", Version: "test", Command: []string{os.Args[0], "-test.run=TestACPHelperProcess", "--"}}}, Model: resolved, Environment: []string{"GO_WANT_ACP_HELPER=1", "GO_ACP_MODEL_CONFIG=1", "GO_ACP_EXPECT_PERSONAL_MEMORY=1", "GO_ACP_EXPECT_ENV=1"}, CaptureContent: true, PlatformSystem: "platform completion policy", Emit: func(event dagrun.Event) { mu.Lock(); events = append(events, event); mu.Unlock() }})
	if err != nil {
		t.Fatal(err)
	}
	request := dagrun.StageRequest{TaskID: "task-1", Attempt: 1, Stage: dagrun.Stage{ID: "code", Title: "Code", Outputs: []string{"change.md"}, AgentRuntime: dagrun.AgentRuntimeSelection{RuntimeID: "codex", AdapterVersion: "test", ProtocolVersion: 1}}, Model: dagrun.ModelSelection{GatewayID: "gateway", GatewayRevision: 1, CredentialRevision: 2, Profile: "profile", ProviderID: "openai", ModelID: "gpt-test", Pricing: llmcost.Freeze("gateway@1/profile", llmcost.Prices{Input: 1, Output: 2})}, TaskContext: dagrun.TaskContext{PersonalMemory: dagrun.PersonalMemorySnapshot{SnapshotID: "memory-snapshot-1", SHA256: "sha256:memory", Profile: &dagrun.PersonalAgentProfileSnapshot{ProfileID: "profile-1", Revision: 2, Name: "Architecture partner", Role: "Architecture reviewer", BehaviorInstructions: "先给出简洁设计结论。", LongTermGoals: []string{"保持架构决策可追溯"}}, Entries: []dagrun.PersonalMemoryEntrySnapshot{{MemoryID: "memory-1", Revision: 3, Category: "preference", Title: "语言", Content: "使用中文回复。"}}}}, WorkDir: work, RuntimeDir: root, AttemptDir: attempt, OutputDir: output}
	request.Stage.Environment = []executionmanifest.EnvironmentVariable{{Name: "GO_ACP_FROZEN_VALUE", Value: "stage-literal"}, {Name: "GO_ACP_FROZEN_REFERENCE", ValueFromSystemEnv: "FUSION_TEST_TASK_REFERENCE"}}
	t.Setenv("FUSION_TEST_TASK_REFERENCE", "reference-value")
	if err := driver.Execute(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	want := map[string]bool{"session.started": false, "session.turn.started": false, "session.assistant_message": false, "session.tool.started": false, "session.tool.completed": false, "session.usage": false, "session.turn.completed": false, "session.completed": false}
	contentSources := map[string]int{}
	for _, event := range events {
		if _, ok := want[event.Type]; ok {
			want[event.Type] = true
		}
		if event.Runtime != "codex@test" {
			t.Fatalf("unexpected runtime on event %#v", event)
		}
		if event.Type == "session.usage" && (event.InputTokens != 17 || event.OutputTokens != 7 || event.ReasoningTokens != 3 || event.CacheReadTokens != 5 || event.UnclassifiedTokens != 0 || event.Cost.TotalUSD != 0.000031) {
			t.Fatalf("ACP detailed usage was not normalized: %#v", event)
		}
		if event.Type == "session.usage" && event.ModelCallID == "" {
			t.Fatalf("ACP usage event is missing a model call identity: %#v", event)
		}
		if event.Type == "observation.content" {
			var metadata struct {
				Source string `json:"contentSource"`
			}
			if err := json.Unmarshal(event.Data, &metadata); err != nil {
				t.Fatal(err)
			}
			contentSources[metadata.Source]++
		}
	}
	for kind, seen := range want {
		if !seen {
			t.Fatalf("missing %s event in %#v", kind, events)
		}
	}
	if contentSources["platform_system"] != 2 || contentSources["user_prompt"] != 1 {
		t.Fatalf("private content sources = %v, want two actual platform inputs and one direct user prompt", contentSources)
	}
}

func TestCompletedWorkNodeContinuesOriginalACPSession(t *testing.T) {
	root := t.TempDir()
	work, attempt := filepath.Join(root, "work"), filepath.Join(root, "worknodes", "code", "attempt-1")
	for _, path := range []string{work, filepath.Join(attempt, "outputs")} {
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	gatewayRoot, err := os.MkdirTemp("/tmp", "fusion-acp-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(gatewayRoot) })
	gateway, err := sessiongateway.New(gatewayRoot)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = gateway.Close() })
	trace := filepath.Join(root, "acp-trace")
	resolved := model.Resolved{GatewayID: "gateway", GatewayRevision: 1, CredentialRevision: 2, Model: "profile", ProviderID: "openai", ModelID: "gpt-test", BaseURL: "https://gateway.invalid/v1", Secret: "secret"}
	var eventMu sync.Mutex
	var events []dagrun.Event
	driver, err := New(Config{Adapters: map[string]Adapter{"codex": {RuntimeID: "codex", Version: "test", Command: []string{os.Args[0], "-test.run=TestACPHelperProcess", "--"}}}, Model: resolved, SessionGateway: gateway, Environment: []string{"GO_WANT_ACP_HELPER=1", "GO_ACP_LOAD_SESSION=1", "GO_ACP_MODEL_CONFIG=1", "GO_ACP_TRACE=" + trace}, Emit: func(event dagrun.Event) { eventMu.Lock(); events = append(events, event); eventMu.Unlock() }})
	if err != nil {
		t.Fatal(err)
	}
	request := dagrun.StageRequest{TaskID: "task-1", Attempt: 1, RuntimeGeneration: 1, Stage: dagrun.Stage{ID: "code", Title: "Code", AgentRuntime: dagrun.AgentRuntimeSelection{RuntimeID: "codex", AdapterVersion: "test", ProtocolVersion: 1}}, Model: dagrun.ModelSelection{GatewayID: "gateway", GatewayRevision: 1, CredentialRevision: 2, Profile: "profile", ProviderID: "openai", ModelID: "gpt-test"}, WorkDir: work, RuntimeDir: root, AttemptDir: attempt, OutputDir: filepath.Join(attempt, "outputs")}
	if err := driver.Execute(t.Context(), request); err != nil {
		raw, _ := os.ReadFile(trace)
		t.Fatalf("initial ACP execution: %v; trace=%q", err, raw)
	}
	request.Model.ModelID = "gpt-other" // persisted selection from the preceding authorized turn
	request.Model.Profile = "other"
	if err := driver.Continue(t.Context(), request, "session-test", "继续检查代码"); err != nil {
		t.Fatal(err)
	}
	if err := driver.Continue(t.Context(), request, "session-test", "再检查一次"); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(trace)
	if err != nil {
		t.Fatal(err)
	}
	got := string(raw)
	if strings.Count(got, "session/new\n") != 1 || strings.Count(got, "session/load\n") != 2 || strings.Count(got, "session/prompt\n") != 3 {
		t.Fatalf("ACP calls = %q, want one new, two loads, three prompts", got)
	}
	if !strings.Contains(got, "model=gpt-other\n") {
		t.Fatalf("continuation did not restore the latest model selection: %q", got)
	}
	if strings.Contains(got, "session/new\nsession/new") {
		t.Fatalf("continuation created a new session: %q", got)
	}
	eventMu.Lock()
	defer eventMu.Unlock()
	for _, event := range events {
		if strings.Contains(event.Message, "replayed-history") {
			t.Fatalf("session/load replayed old transcript into the WorkNode timeline: %#v", event)
		}
	}
}

func traceACPHelper(method string) {
	path := os.Getenv("GO_ACP_TRACE")
	if path == "" {
		return
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		os.Exit(98)
	}
	_, err = file.WriteString(method + "\n")
	if err != nil {
		os.Exit(98)
	}
	_ = file.Close()
}

func TestStagePromptKeepsCompletionPolicyOutOfUserMessage(t *testing.T) {
	prompt := stagePrompt(dagrun.StageRequest{
		Stage:      dagrun.Stage{ID: "deliver", Title: "整理交付", Prompt: "完成发布说明并验证链接。", Outputs: []string{"delivery.md", "release-notes.md"}},
		WorkDir:    "/workspace/task",
		AttemptDir: "/runtime/attempt-1",
		OutputDir:  "/runtime/attempt-1/outputs",
	})
	if prompt != "完成发布说明并验证链接。" {
		t.Fatalf("visible Stage prompt = %q, want only the business prompt", prompt)
	}
	for _, hidden := range []string{"Stage:", "Worktree:", "delivery.md", "artifacts.json", "result.md", "# Stage Summary", "final assistant response"} {
		if strings.Contains(prompt, hidden) {
			t.Fatalf("stage prompt exposes hidden completion policy %q:\n%s", hidden, prompt)
		}
	}
}

func TestMaterializeStageContextKeepsDynamicContractPrivate(t *testing.T) {
	attempt := t.TempDir()
	path, err := materializeStageContext(dagrun.StageRequest{
		Stage:       dagrun.Stage{ID: "deliver", Title: "整理交付", Outputs: []string{"delivery.md", "release-notes.md"}},
		TaskContext: dagrun.TaskContext{RequirementSnapshotID: "task-1-requirements-a", RequirementSHA256: "sha256:abc", RequirementPath: "/workspace/task/.fusion/requirements", PersonalMemory: dagrun.PersonalMemorySnapshot{SnapshotID: "memory-snapshot-1", SHA256: "sha256:memory", Profile: &dagrun.PersonalAgentProfileSnapshot{ProfileID: "profile-1", Revision: 2, Name: "Architecture partner", Role: "Architecture reviewer", BehaviorInstructions: "先给出简洁设计结论。", LongTermGoals: []string{"保持架构决策可追溯"}}, Entries: []dagrun.PersonalMemoryEntrySnapshot{{MemoryID: "memory-1", Revision: 3, Category: "preference", Title: "语言", Content: "使用中文回复。", SourceURI: "https://personal-memory.invalid/private"}}}},
		WorkDir:     "/workspace/task",
		AttemptDir:  attempt,
		OutputDir:   filepath.Join(attempt, "outputs"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if path != filepath.Join(attempt, ".fusion-stage-context.md") {
		t.Fatalf("Stage context path = %q", path)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{"deliver", "/workspace/task", "/workspace/task/.fusion/requirements", "task-1-requirements-a", "sha256:abc", filepath.Join(attempt, "outputs", "delivery.md"), filepath.Join(attempt, "result.md"), `{"artifacts":[{"name":"delivery.md","path":"delivery.md"},{"name":"release-notes.md","path":"release-notes.md"}]}`, "Frozen Personal Memory (read-only)", "Architecture partner", "Architecture reviewer", "先给出简洁设计结论。", "保持架构决策可追溯", "preference", "语言", "使用中文回复。", "does not grant any Memory write capability"} {
		if !strings.Contains(string(raw), expected) {
			t.Fatalf("private Stage context does not contain %q:\n%s", expected, raw)
		}
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("private Stage context mode = %v, %v", info.Mode().Perm(), err)
	}
	if strings.Contains(string(raw), "https://personal-memory.invalid/private") {
		t.Fatalf("private Stage context must not expose Memory source URI:\n%s", raw)
	}
}

func TestMaterializeStageContextOmitsPausedPersonalMemory(t *testing.T) {
	attempt := t.TempDir()
	path, err := materializeStageContext(dagrun.StageRequest{
		Stage:      dagrun.Stage{ID: "deliver", Title: "整理交付"},
		AttemptDir: attempt,
		TaskContext: dagrun.TaskContext{PersonalMemory: dagrun.PersonalMemorySnapshot{
			Paused:  true,
			Profile: &dagrun.PersonalAgentProfileSnapshot{Name: "must not be exposed", BehaviorInstructions: "must not be exposed"},
			Entries: []dagrun.PersonalMemoryEntrySnapshot{{Title: "must not be exposed", Content: "must not be exposed"}},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "Frozen Personal Memory") || strings.Contains(string(raw), "must not be exposed") {
		t.Fatalf("paused Personal Memory must not enter Stage context:\n%s", raw)
	}
}

func TestMaterializePersonalMemoryContextCarriesIndependentWorkflowLearningPause(t *testing.T) {
	content := materializePersonalMemoryContext(dagrun.PersonalMemorySnapshot{Paused: true, WorkflowLearningPaused: true})
	for _, expected := range []string{"Frozen Personal Memory (read-only)", "Workflow learning: disabled", "Do not create memory-contribution.json"} {
		if !strings.Contains(content, expected) {
			t.Fatalf("learning pause context does not contain %q:\n%s", expected, content)
		}
	}
}

func TestDriverRejectsTypedACPSessionFailure(t *testing.T) {
	root := t.TempDir()
	work := filepath.Join(root, "work")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	resolved := model.Resolved{GatewayID: "gateway", GatewayRevision: 1, CredentialRevision: 2, Model: "profile", ProviderID: "openai", ModelID: "gpt-test", BaseURL: "https://gateway.invalid/v1", Secret: "secret"}
	var events []dagrun.Event
	driver, err := New(Config{
		Adapters:    map[string]Adapter{"codex": {RuntimeID: "codex", Version: "test", Command: []string{os.Args[0], "-test.run=TestACPHelperProcess", "--"}}},
		Model:       resolved,
		Environment: []string{"GO_WANT_ACP_HELPER=1", "GO_ACP_MODEL_CONFIG=1", "GO_ACP_TYPED_FAILURE=1"},
		Emit:        func(event dagrun.Event) { events = append(events, event) },
	})
	if err != nil {
		t.Fatal(err)
	}
	request := dagrun.StageRequest{TaskID: "task-1", Attempt: 1, Stage: dagrun.Stage{ID: "code", Title: "Code", AgentRuntime: dagrun.AgentRuntimeSelection{RuntimeID: "codex", AdapterVersion: "test", ProtocolVersion: 1}}, Model: dagrun.ModelSelection{GatewayID: "gateway", GatewayRevision: 1, CredentialRevision: 2, Profile: "profile", ProviderID: "openai", ModelID: "gpt-test"}, WorkDir: work, RuntimeDir: root, AttemptDir: filepath.Join(root, "attempt"), OutputDir: filepath.Join(root, "attempt", "outputs")}
	err = driver.Execute(context.Background(), request)
	if err == nil || !strings.Contains(err.Error(), "auth_required") || !strings.Contains(err.Error(), "Sign in to continue using Codex") {
		t.Fatalf("typed ACP session failure = %v", err)
	}
	for _, event := range events {
		if event.Type == "session.completed" {
			t.Fatalf("failed ACP session must not emit completion: %#v", events)
		}
	}
}

func TestDriverFailsClosedWhenACPFrameExceedsSDKLimit(t *testing.T) {
	root := t.TempDir()
	work := filepath.Join(root, "work")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	resolved := model.Resolved{GatewayID: "gateway", GatewayRevision: 1, CredentialRevision: 2, Model: "profile", ProviderID: "openai", ModelID: "gpt-test", BaseURL: "https://gateway.invalid/v1", Secret: "secret"}
	var events []dagrun.Event
	driver, err := New(Config{
		Adapters:    map[string]Adapter{"codex": {RuntimeID: "codex", Version: "test", Command: []string{os.Args[0], "-test.run=TestACPHelperProcess", "--"}}},
		Model:       resolved,
		Environment: []string{"GO_WANT_ACP_HELPER=1", "GO_ACP_OVERSIZED_FRAME=1"},
		Emit:        func(event dagrun.Event) { events = append(events, event) },
	})
	if err != nil {
		t.Fatal(err)
	}
	request := dagrun.StageRequest{TaskID: "task-large-frame", Attempt: 1, Stage: dagrun.Stage{ID: "code", Title: "Code", AgentRuntime: dagrun.AgentRuntimeSelection{RuntimeID: "codex", AdapterVersion: "test", ProtocolVersion: 1}}, Model: dagrun.ModelSelection{GatewayID: "gateway", GatewayRevision: 1, CredentialRevision: 2, Profile: "profile", ProviderID: "openai", ModelID: "gpt-test"}, WorkDir: work, RuntimeDir: root, AttemptDir: filepath.Join(root, "attempt"), OutputDir: filepath.Join(root, "attempt", "outputs")}
	if err := driver.Execute(context.Background(), request); err == nil {
		t.Fatal("oversized ACP frame must fail the Stage instead of being silently dropped")
	}
	for _, event := range events {
		if event.Type == "session.completed" {
			t.Fatalf("oversized ACP frame must not emit completion: %#v", events)
		}
	}
}

func TestDefaultAdaptersRegistersPinnedPiACPAndUsesFrozenCredentialEnvironment(t *testing.T) {
	adapters := nativecore.Adapters(map[string][]string{"codex": agentruntime.CommandOverride("codex", "codex-acp"), "claude": agentruntime.CommandOverride("claude", "claude-agent-acp"), "pi": agentruntime.CommandOverride("pi", "fusion-pi-acp"), "deepseek": agentruntime.CommandOverride("deepseek", "dsh")})
	pi := adapters["pi"]
	if pi.RuntimeID != "pi" || pi.Version != "0.1.0" || len(pi.Command) != 1 || pi.Command[0] != "fusion-pi-acp" {
		t.Fatalf("Pi adapter = %#v", pi)
	}
	driver, err := New(Config{Adapters: adapters, Model: model.Resolved{ModelID: "main", Secret: "runtime-secret"}})
	if err != nil {
		t.Fatal(err)
	}
	environment := strings.Join(driver.environmentForWorkNode("pi", "node"), "\n")
	if !strings.Contains(environment, "FUSION_LLM_GATEWAY_API_KEY=runtime-secret") || strings.Contains(environment, "CODEX_CONFIG=") || strings.Contains(environment, "ANTHROPIC_API_KEY=") {
		t.Fatalf("Pi environment = %s", environment)
	}
}

func TestDriverRejectsRuntimeAndModelLockDrift(t *testing.T) {
	resolved := model.Resolved{GatewayID: "gateway", GatewayRevision: 1, CredentialRevision: 1, Model: "profile", ProviderID: "openai", ModelID: "gpt", RuntimeCapabilities: modelv1.RuntimeCapabilities{ContextWindowTokens: 200000, MaxOutputTokens: 16384}}
	driver, err := New(Config{Adapters: map[string]Adapter{"codex": {RuntimeID: "codex", Version: "1", Command: []string{"unused"}}}, Model: resolved})
	if err != nil {
		t.Fatal(err)
	}
	request := dagrun.StageRequest{TaskID: "task", Stage: dagrun.Stage{ID: "stage", AgentRuntime: dagrun.AgentRuntimeSelection{RuntimeID: "claude", AdapterVersion: "1", ProtocolVersion: 1}}}
	if err := driver.Execute(context.Background(), request); err == nil {
		t.Fatal("expected runtime lock rejection")
	}
	request.Stage.AgentRuntime = dagrun.AgentRuntimeSelection{RuntimeID: "codex", AdapterVersion: "1", ProtocolVersion: 1}
	request.Model = dagrun.ModelSelection{GatewayID: "other"}
	if err := driver.Execute(context.Background(), request); err == nil {
		t.Fatal("expected model lock rejection")
	}
	request.Model = dagrun.ModelSelection{GatewayID: "gateway", GatewayRevision: 1, CredentialRevision: 1, Profile: "profile", ProviderID: "openai", ModelID: "gpt", RuntimeCapabilities: modelv1.RuntimeCapabilities{ContextWindowTokens: 128000, MaxOutputTokens: 16384}}
	if err := driver.Execute(context.Background(), request); err == nil || !strings.Contains(err.Error(), "model lock") {
		t.Fatalf("expected model capacity lock rejection, got %v", err)
	}
}

func TestHandleUpdateSeparatesContextOccupancyFromBillingUsage(t *testing.T) {
	var events []dagrun.Event
	driver := &Driver{config: Config{Emit: func(event dagrun.Event) { events = append(events, event) }}}
	raw, err := json.Marshal(map[string]any{"sessionId": "session-1", "update": map[string]any{"sessionUpdate": "usage_update", "used": 42, "size": 200000}})
	if err != nil {
		t.Fatal(err)
	}
	var notification acp.SessionNotification
	if err := json.Unmarshal(raw, &notification); err != nil {
		t.Fatal(err)
	}
	driver.handleUpdate(dagrun.StageRequest{TaskID: "task-1", Stage: dagrun.Stage{ID: "code"}}, Adapter{RuntimeID: "claude", Version: "test"}, notification)
	if len(events) != 1 || events[0].Type != "session.context.updated" || events[0].InputTokens != 0 || events[0].Cost.Available {
		t.Fatalf("context occupancy must be published independently of billing usage: %#v", events)
	}
	var data struct {
		Kind         string `json:"kind"`
		Used, Size   int
		ContextUsage *agentbotv1.ContextUsage `json:"contextUsage"`
	}
	if err := json.Unmarshal(events[0].Data, &data); err != nil {
		t.Fatal(err)
	}
	if data.Kind != "context" || data.Used != 42 || data.Size != 200000 || data.ContextUsage == nil || data.ContextUsage.ObservedAt == "" || data.ContextUsage.BreakdownReason != "not_reported" {
		t.Fatalf("unexpected context occupancy: %s", events[0].Data)
	}
}

func TestHandleUpdateKeepsOnlyConsistentContextBreakdown(t *testing.T) {
	var events []dagrun.Event
	driver := &Driver{config: Config{Emit: func(event dagrun.Event) { events = append(events, event) }}}
	request := dagrun.StageRequest{TaskID: "task-1", Attempt: 1, Stage: dagrun.Stage{ID: "code"}}
	for _, tokens := range []int{60, 61} {
		raw, err := json.Marshal(map[string]any{"sessionId": "session-1", "update": map[string]any{
			"sessionUpdate": "usage_update", "used": 100, "size": 1000,
			"_meta": map[string]any{"fusion/context": map[string]any{"schemaVersion": 1, "segments": []map[string]any{{"category": "messages", "tokens": tokens}, {"category": "agents", "tokens": 40}}}},
		}})
		if err != nil {
			t.Fatal(err)
		}
		var notification acp.SessionNotification
		if err := json.Unmarshal(raw, &notification); err != nil {
			t.Fatal(err)
		}
		driver.handleUpdate(request, Adapter{RuntimeID: "claude", Version: "test"}, notification)
	}
	if len(events) != 2 {
		t.Fatalf("expected two context events, got %#v", events)
	}
	for index, event := range events {
		var data struct {
			ContextUsage *agentbotv1.ContextUsage `json:"contextUsage"`
		}
		if err := json.Unmarshal(event.Data, &data); err != nil {
			t.Fatal(err)
		}
		if data.ContextUsage == nil || data.ContextUsage.UsedTokens != 100 || (len(data.ContextUsage.Breakdown) == 2) != (index == 0) {
			t.Fatalf("unexpected context breakdown: %s", event.Data)
		}
	}
}

func TestHandleUpdateUsesClaudeClassifiedUsageAndProviderCost(t *testing.T) {
	var events []dagrun.Event
	driver := &Driver{config: Config{Emit: func(event dagrun.Event) { events = append(events, event) }}}
	raw, err := json.Marshal(map[string]any{
		"sessionId": "session-1",
		"update": map[string]any{
			"sessionUpdate": "usage_update",
			"used":          38,
			"size":          200000,
			"cost":          map[string]any{"amount": 0.00123, "currency": "USD"},
			"_meta": map[string]any{"fusion/usage": map[string]any{
				"schemaVersion": 1, "scope": "turn", "inputTokens": 20, "outputTokens": 10,
				"reasoningTokens": 0, "cacheReadTokens": 5, "cacheWriteTokens": 3,
				"reasoningIncludedInOutput": true,
			}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	var notification acp.SessionNotification
	if err := json.Unmarshal(raw, &notification); err != nil {
		t.Fatal(err)
	}
	request := dagrun.StageRequest{TaskID: "task-1", Attempt: 1, Stage: dagrun.Stage{ID: "code"}, Model: dagrun.ModelSelection{ProviderID: "anthropic", ModelID: "claude-test"}}
	driver.handleUpdate(request, Adapter{RuntimeID: "claude", Version: "test"}, notification)
	if len(events) != 1 {
		t.Fatalf("expected one classified usage event, got %#v", events)
	}
	event := events[0]
	if event.InputTokens != 20 || event.OutputTokens != 10 || event.CacheReadTokens != 5 || event.CacheWriteTokens != 3 || event.ProviderID != "anthropic" || event.ModelID != "claude-test" {
		t.Fatalf("unexpected Claude usage normalization: %#v", event)
	}
	if !event.Cost.Available || event.Cost.Source != "provider_reported" || event.Cost.Currency != "USD" || event.Cost.TotalUSD != 0.00123 {
		t.Fatalf("unexpected Claude provider cost: %#v", event.Cost)
	}
}

func TestHandleUpdateProjectsTypedACPVariantsWithoutDroppingThem(t *testing.T) {
	var events []dagrun.Event
	driver := &Driver{config: Config{Emit: func(event dagrun.Event) { events = append(events, event) }}}
	status := acp.ToolCallStatusCompleted
	title := "inspect"
	updates := []acp.SessionUpdate{
		{UserMessageChunk: &acp.SessionUpdateUserMessageChunk{Content: acp.TextBlock("question")}},
		{AgentMessageChunk: &acp.SessionUpdateAgentMessageChunk{Content: acp.TextBlock("answer")}},
		{AgentThoughtChunk: &acp.SessionUpdateAgentThoughtChunk{Content: acp.TextBlock("reasoning")}},
		{ToolCall: &acp.SessionUpdateToolCall{ToolCallId: "tool-1", Title: title, Kind: acp.ToolKindRead, RawInput: map[string]any{"path": "README.md"}}},
		{ToolCallUpdate: &acp.SessionToolCallUpdate{ToolCallId: "tool-1", Title: &title, Status: &status, RawOutput: map[string]any{"ok": true}}},
		{Plan: &acp.SessionUpdatePlan{}},
		{PlanUpdate: &acp.SessionPlanUpdate{Plan: acp.NewPlanUpdateContentMarkdown("plan-1", "inspect")}},
		{PlanRemoved: &acp.SessionUpdatePlanRemoved{Id: "plan-1"}},
		{AvailableCommandsUpdate: &acp.SessionAvailableCommandsUpdate{}},
		{CurrentModeUpdate: &acp.SessionCurrentModeUpdate{CurrentModeId: "agent"}},
		{ConfigOptionUpdate: &acp.SessionConfigOptionUpdate{}},
		{SessionInfoUpdate: &acp.SessionSessionInfoUpdate{Title: &title}},
	}
	for _, update := range updates {
		driver.handleUpdate(dagrun.StageRequest{TaskID: "task-1", Attempt: 2, Stage: dagrun.Stage{ID: "code"}}, Adapter{RuntimeID: "codex", Version: "test"}, acp.SessionNotification{SessionId: "session-1", Update: update})
	}
	if len(events) != len(updates) {
		t.Fatalf("projected %d events, want %d: %#v", len(events), len(updates), events)
	}
	for _, event := range events {
		if event.SchemaVersion != 1 || event.SessionID != "session-1" || event.WorkNodeID != "code" || event.Attempt != 2 || len(event.Data) == 0 {
			t.Fatalf("incomplete typed event projection: %#v", event)
		}
	}
	if events[4].Type != "session.tool.completed" || !strings.Contains(events[4].Message, `"ok": true`) {
		t.Fatalf("tool result was not projected: %#v", events[4])
	}
	if !strings.Contains(events[3].Message, `"path": "README.md"`) || strings.Contains(events[3].Message, `"output"`) {
		t.Fatalf("tool request content was not isolated: %#v", events[3])
	}
	for index, wantSource := range map[int]string{0: "session_echo", 1: "assistant_history", 3: "tool_request", 4: "tool_result"} {
		var metadata struct {
			Source string `json:"contentSource"`
		}
		if err := json.Unmarshal(events[index].Data, &metadata); err != nil || metadata.Source != wantSource {
			t.Fatalf("event %d content source = %q, %v; want %q", index, metadata.Source, err, wantSource)
		}
	}
}

func TestHandleUpdateCapturesFailedToolResultAtTheResultBoundary(t *testing.T) {
	var events []dagrun.Event
	driver := &Driver{config: Config{Emit: func(event dagrun.Event) { events = append(events, event) }}}
	status := acp.ToolCallStatusFailed
	driver.handleUpdate(
		dagrun.StageRequest{TaskID: "task-failed-tool", Attempt: 1, Stage: dagrun.Stage{ID: "code"}},
		Adapter{RuntimeID: "codex", Version: "test"},
		acp.SessionNotification{SessionId: "session-1", Update: acp.SessionUpdate{ToolCallUpdate: &acp.SessionToolCallUpdate{
			ToolCallId: "tool-1", Status: &status, RawOutput: map[string]any{"error": "permission denied"},
		}}},
	)
	if len(events) != 1 || events[0].Type != "session.tool.failed" || !strings.Contains(events[0].Message, "permission denied") {
		t.Fatalf("failed tool result = %#v", events)
	}
	var metadata struct {
		Role   string `json:"contentRole"`
		Source string `json:"contentSource"`
	}
	if err := json.Unmarshal(events[0].Data, &metadata); err != nil || metadata.Role != "tool_result" || metadata.Source != "tool_result" {
		t.Fatalf("failed tool result metadata = %#v, %v", metadata, err)
	}
}

func TestDriverExecutesClaudeAdapterWithFrozenNativeEnvironment(t *testing.T) {
	tests := []struct {
		name       string
		providerID string
		protocol   string
		auth       string
	}{
		{name: "native Anthropic API key", providerID: "anthropic", auth: "api-key"},
		{name: "DeepSeek compatible auth token", providerID: "deepseek", protocol: string(runnerv1.ModelProtocolAnthropicMessages), auth: "auth-token"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			work := filepath.Join(root, "work")
			if err := os.MkdirAll(work, 0o755); err != nil {
				t.Fatal(err)
			}
			resolved := model.Resolved{GatewayID: "gateway", GatewayRevision: 1, CredentialRevision: 2, Model: "profile", ProviderID: test.providerID, ModelID: "claude-test", Protocol: test.protocol, BaseURL: "https://gateway.invalid/anthropic", Secret: "claude-secret"}
			driver, err := New(Config{
				Adapters:    map[string]Adapter{"claude": {RuntimeID: "claude", Version: "test", Command: []string{os.Args[0], "-test.run=TestACPHelperProcess", "--"}}},
				Model:       resolved,
				Environment: []string{"GO_WANT_ACP_HELPER=1", "GO_ACP_CLAUDE_AUTH=" + test.auth},
			})
			if err != nil {
				t.Fatal(err)
			}
			request := dagrun.StageRequest{
				TaskID: "task-claude", Attempt: 1,
				Stage:   dagrun.Stage{ID: "review", Title: "Review", AgentRuntime: dagrun.AgentRuntimeSelection{RuntimeID: "claude", AdapterVersion: "test", ProtocolVersion: 1}},
				Model:   dagrun.ModelSelection{GatewayID: "gateway", GatewayRevision: 1, CredentialRevision: 2, Profile: "profile", ProviderID: test.providerID, ModelID: "claude-test", Protocol: test.protocol},
				WorkDir: work, RuntimeDir: root, AttemptDir: root, OutputDir: root,
			}
			if err := driver.Execute(context.Background(), request); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestGatewayHeadersFollowFrozenModelProtocol(t *testing.T) {
	tests := []struct {
		name     string
		resolved model.Resolved
		header   string
		value    string
		absent   string
	}{
		{name: "OpenAI Responses", resolved: model.Resolved{ProviderID: "deepseek", Protocol: string(runnerv1.ModelProtocolOpenAIResponses), Secret: "secret"}, header: "Authorization", value: "Bearer secret", absent: "x-api-key"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			headers := gatewayHeaders(test.resolved)
			if headers[test.header] != test.value || headers[test.absent] != "" || len(headers) != 1 {
				t.Fatalf("gateway headers = %#v", headers)
			}
		})
	}
}

func TestStopKeepsNativeSessionBoundUntilFollowup(t *testing.T) {
	root, err := os.MkdirTemp("/tmp", "fusion-acp-stop-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	work := filepath.Join(root, "work")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	gateway, err := sessiongateway.NewWithConfig(filepath.Join(root, "gateway"), sessiongateway.Config{OwnerRoot: filepath.Join(root, "owners")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = gateway.Close() })
	resolved := model.Resolved{GatewayID: "gateway", GatewayRevision: 1, CredentialRevision: 2, Model: "profile", ProviderID: "openai", ModelID: "gpt-test", BaseURL: "https://gateway.invalid/v1", Secret: "secret"}
	native := testExecutable(t, root, "fake-codex", "TestACPCodexNativeHelper")
	bridge := filepath.Join(root, "agent-bridge")
	bridgeScript := "#!/bin/sh\nGO_WANT_ACP_AGENT_BRIDGE=1 exec \"" + os.Args[0] + "\" -test.run=TestACPAgentBridgeHelper -- \"$@\"\n"
	if err := os.WriteFile(bridge, []byte(bridgeScript), 0o700); err != nil {
		t.Fatal(err)
	}
	driver, err := New(Config{Adapters: map[string]Adapter{"codex": {RuntimeID: "codex", Version: "test", Command: []string{os.Args[0], "-test.run=TestACPHelperProcess", "--"}}}, Model: resolved, Environment: []string{"GO_WANT_ACP_HELPER=1", "GO_ACP_BLOCK_CANCEL=1", "GO_ACP_VERIFY_CODEX_ATTACH=1", "GO_WANT_ACP_CODEX_NATIVE=1", "GO_WANT_ACP_AGENT_BRIDGE=1"}, SessionGateway: gateway, AgentBridge: bridge, NativeCommands: map[string]string{"codex": native}})
	if err != nil {
		t.Fatal(err)
	}
	request := dagrun.StageRequest{TaskID: "task-stop", Attempt: 2, RuntimeGeneration: 7, Stage: dagrun.Stage{ID: "code", Title: "Code", AgentRuntime: dagrun.AgentRuntimeSelection{RuntimeID: "codex", AdapterVersion: "test", ProtocolVersion: 1}}, Model: dagrun.ModelSelection{GatewayID: "gateway", GatewayRevision: 1, CredentialRevision: 2, Profile: "profile", ProviderID: "openai", ModelID: "gpt-test"}, WorkDir: work, RuntimeDir: root, AttemptDir: root, OutputDir: root}
	result := make(chan error, 1)
	go func() { result <- driver.Execute(t.Context(), request) }()
	deadline := time.Now().Add(15 * time.Second)
	pollTicker := time.NewTicker(10 * time.Millisecond)
	defer pollTicker.Stop()
	for {
		if binding, ok := gateway.Binding("task-stop", "code", 2); ok && binding.RuntimeGeneration == 7 && binding.NativeSessionID == "session-test" && binding.ProviderSocket != "" {
			break
		}
		select {
		case executeErr := <-result:
			t.Fatalf("ACP execution ended before publishing binding: %v", executeErr)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("session binding was not published")
		}
		<-pollTicker.C
	}
	for {
		err = driver.Stop(t.Context(), "task-stop", "code")
		if err == nil {
			break
		}
		if !errors.Is(err, agentdriver.ErrSessionNotRunning) || time.Now().After(deadline) {
			t.Fatal(err)
		}
		<-pollTicker.C
	}
	select {
	case err := <-result:
		t.Fatalf("Stop ended the Stage session: %v", err)
	case <-time.After(75 * time.Millisecond):
	}
	if err := driver.Queue(t.Context(), "task-stop", "code", "continue in the same native session"); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-result:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Until(deadline)):
		t.Fatal("follow-up did not resume the stopped native session")
	}
	terminal, err := sessiongateway.WaitForBinding(t.Context(), filepath.Join(root, "gateway"), "task-stop", "code", 2)
	if err != nil || terminal.TurnStatus != "closed" {
		t.Fatalf("terminal binding = %#v, %v", terminal, err)
	}
}

func TestClaudeDriverUsesRunnerOwnedNativeProcess(t *testing.T) {
	root, err := os.MkdirTemp("/tmp", "fusion-acp-claude-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	work := filepath.Join(root, "work")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	gateway, err := sessiongateway.NewWithConfig(filepath.Join(root, "gateway"), sessiongateway.Config{OwnerRoot: filepath.Join(root, "owners")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = gateway.Close() })
	native := filepath.Join(root, "fake-claude")
	marker := filepath.Join(root, "native-started")
	nativeScript := "#!/bin/sh\nprintf 'started' > \"$CLAUDE_TEST_MARKER\"\nprintf '%s\\n' '{\"type\":\"system\",\"subtype\":\"init\",\"session_id\":\"session-test\"}'\nIFS= read -r line\nprintf '%s\\n' '{\"type\":\"assistant\",\"echo\":\"native-owner-input\"}'\n"
	if err := os.WriteFile(native, []byte(nativeScript), 0o700); err != nil {
		t.Fatal(err)
	}
	bridge := filepath.Join(root, "agent-bridge")
	bridgeScript := "#!/bin/sh\nGO_WANT_ACP_AGENT_BRIDGE=1 exec \"" + os.Args[0] + "\" -test.run=TestACPAgentBridgeHelper -- \"$@\"\n"
	if err := os.WriteFile(bridge, []byte(bridgeScript), 0o700); err != nil {
		t.Fatal(err)
	}
	resolved := model.Resolved{GatewayID: "gateway", GatewayRevision: 1, CredentialRevision: 2, Model: "profile", ProviderID: "anthropic", ModelID: "claude-test", Protocol: string(runnerv1.ModelProtocolAnthropicMessages), BaseURL: "https://gateway.invalid/anthropic", Secret: "secret"}
	driver, err := New(Config{
		Adapters:       map[string]Adapter{"claude": {RuntimeID: "claude", Version: "test", Command: []string{os.Args[0], "-test.run=TestACPHelperProcess", "--"}}},
		Model:          resolved,
		Environment:    []string{"GO_WANT_ACP_HELPER=1", "GO_ACP_VERIFY_CLAUDE_ATTACH=1", "CLAUDE_TEST_MARKER=" + marker},
		SessionGateway: gateway,

		AgentBridge: bridge, NativeCommands: map[string]string{"claude": native},
	})
	if err != nil {
		t.Fatal(err)
	}
	request := dagrun.StageRequest{TaskID: "task-claude-native", Attempt: 1, RuntimeGeneration: 9, Stage: dagrun.Stage{ID: "code", Title: "Code", AgentRuntime: dagrun.AgentRuntimeSelection{RuntimeID: "claude", AdapterVersion: "test", ProtocolVersion: 1}}, Model: dagrun.ModelSelection{GatewayID: "gateway", GatewayRevision: 1, CredentialRevision: 2, Profile: "profile", ProviderID: "anthropic", ModelID: "claude-test", Protocol: string(runnerv1.ModelProtocolAnthropicMessages)}, WorkDir: work, RuntimeDir: root, AttemptDir: root, OutputDir: root}
	if err := driver.Execute(t.Context(), request); err != nil {
		started, _ := os.ReadFile(marker)
		t.Fatalf("%v (native marker %q)", err, started)
	}
	if started, err := os.ReadFile(marker); err != nil || string(started) != "started" {
		t.Fatalf("Runner did not launch native Claude: marker %q, %v", started, err)
	}
	binding, err := sessiongateway.WaitForBinding(t.Context(), filepath.Join(root, "gateway"), "task-claude-native", "code", 1)
	if err != nil {
		t.Fatal(err)
	}
	if binding.AgentRuntime != "claude@test" || binding.NativeSessionID != "session-test" || binding.ProviderSocket == "" || binding.TurnStatus != "closed" {
		t.Fatalf("terminal Claude binding = %#v", binding)
	}
}

func TestACPHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_ACP_HELPER") != "1" {
		return
	}
	if os.Getenv("GO_ACP_EXPECT_ENV") == "1" && (os.Getenv("GO_ACP_FROZEN_VALUE") != "stage-literal" || os.Getenv("GO_ACP_FROZEN_REFERENCE") != "reference-value") {
		os.Exit(91)
	}
	modelConfig := os.Getenv("GO_ACP_MODEL_CONFIG") == "1"
	typedFailure := os.Getenv("GO_ACP_TYPED_FAILURE") == "1"
	blockCancel := os.Getenv("GO_ACP_BLOCK_CANCEL") == "1"
	oversizedFrame := os.Getenv("GO_ACP_OVERSIZED_FRAME") == "1"
	if os.Getenv("GO_ACP_VERIFY_CODEX_ATTACH") == "1" {
		bridge := exec.Command(os.Getenv("CODEX_PATH"), "app-server")
		bridge.Env = os.Environ()
		input, inputErr := bridge.StdinPipe()
		output, outputErr := bridge.StdoutPipe()
		if inputErr != nil || outputErr != nil || bridge.Start() != nil {
			os.Exit(7)
		}
		_, _ = input.Write([]byte("{\"jsonrpc\":\"2.0\",\"id\":91,\"method\":\"initialize\"}\n"))
		line, readErr := bufio.NewReader(output).ReadString('\n')
		if readErr != nil || !strings.Contains(line, `"id":91`) {
			os.Exit(8)
		}
		_ = input.Close()
		_ = bridge.Wait()
	}
	if os.Getenv("GO_ACP_VERIFY_CLAUDE_ATTACH") == "1" {
		bridge := exec.Command(os.Getenv("CLAUDE_CODE_EXECUTABLE"), "--session-id", "session-test")
		bridge.Env = os.Environ()
		bridge.Stderr = os.Stderr
		input, inputErr := bridge.StdinPipe()
		output, outputErr := bridge.StdoutPipe()
		if inputErr != nil || outputErr != nil || bridge.Start() != nil {
			_, _ = os.Stderr.WriteString("start Claude owner bridge failed\n")
			os.Exit(11)
		}
		_, _ = input.Write([]byte("native-owner-input\n"))
		_ = input.Close()
		scanner := bufio.NewScanner(output)
		seenInit, seenEcho := false, false
		for scanner.Scan() {
			seenInit = seenInit || strings.Contains(scanner.Text(), `"subtype":"init"`)
			seenEcho = seenEcho || strings.Contains(scanner.Text(), `"echo":"native-owner-input"`)
		}
		if bridge.Wait() != nil || !seenInit || !seenEcho {
			_, _ = os.Stderr.WriteString("Claude owner bridge verification failed\n")
			os.Exit(12)
		}
	}
	claudeAuth := os.Getenv("GO_ACP_CLAUDE_AUTH")
	if claudeAuth != "" {
		if os.Getenv("ANTHROPIC_BASE_URL") != "https://gateway.invalid/anthropic" || os.Getenv("ANTHROPIC_MODEL") != "claude-test" || os.Getenv("CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC") != "1" {
			os.Exit(4)
		}
		if claudeAuth == "api-key" && (os.Getenv("ANTHROPIC_API_KEY") != "claude-secret" || os.Getenv("ANTHROPIC_AUTH_TOKEN") != "") {
			os.Exit(4)
		}
		if claudeAuth == "auth-token" && (os.Getenv("ANTHROPIC_API_KEY") != "" || os.Getenv("ANTHROPIC_AUTH_TOKEN") != "claude-secret") {
			os.Exit(4)
		}
	}
	if modelConfig {
		var codexConfig map[string]any
		if json.Unmarshal([]byte(os.Getenv("CODEX_CONFIG")), &codexConfig) != nil || codexConfig["model"] != "gpt-test" || os.Getenv("DEFAULT_AUTH_REQUEST") != "" {
			os.Exit(3)
		}
		policy, _ := codexConfig["developer_instructions"].(string)
		if !strings.Contains(policy, "skymythos-codegraph") {
			os.Exit(3)
		}
		stageContext, err := os.ReadFile(os.Getenv(stageContextEnvironment))
		if err != nil || !strings.Contains(string(stageContext), "# Frozen Fusion Stage execution context") {
			os.Exit(3)
		}
		if os.Getenv("GO_ACP_EXPECT_PERSONAL_MEMORY") == "1" {
			for _, expected := range []string{"Frozen Personal Memory (read-only)", "Architecture partner", "先给出简洁设计结论。", "保持架构决策可追溯", "使用中文回复。", "does not grant any Memory write capability"} {
				if !strings.Contains(string(stageContext), expected) {
					os.Exit(3)
				}
			}
		}
	}
	decoder := bufio.NewScanner(os.Stdin)
	encoder := json.NewEncoder(os.Stdout)
	var blockedPromptID json.RawMessage
	promptCount := 0
	for decoder.Scan() {
		var request struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if json.Unmarshal(decoder.Bytes(), &request) != nil {
			os.Exit(2)
		}
		switch request.Method {
		case "initialize":
			if typedFailure {
				var params struct {
					ClientCapabilities struct {
						Meta struct {
							JetBrains struct {
								Air struct {
									Version      int      `json:"version"`
									Capabilities []string `json:"capabilities"`
								} `json:"air"`
							} `json:"jetbrains"`
						} `json:"_meta"`
					} `json:"clientCapabilities"`
				}
				if json.Unmarshal(request.Params, &params) != nil || params.ClientCapabilities.Meta.JetBrains.Air.Version != 1 || !slices.Contains(params.ClientCapabilities.Meta.JetBrains.Air.Capabilities, "sessionFailure") {
					os.Exit(8)
				}
			}
			_ = encoder.Encode(map[string]any{"jsonrpc": "2.0", "id": request.ID, "result": map[string]any{"protocolVersion": 1, "agentCapabilities": map[string]any{"loadSession": os.Getenv("GO_ACP_LOAD_SESSION") == "1", "mcpCapabilities": map[string]any{"http": os.Getenv("GO_ACP_NO_HTTP") != "1"}}, "authMethods": []any{}}})
		case "authenticate":
			if claudeAuth != "" {
				os.Exit(6)
			}
			var params struct {
				MethodID string `json:"methodId"`
				Meta     struct {
					Gateway struct {
						BaseURL string            `json:"baseUrl"`
						Headers map[string]string `json:"headers"`
					} `json:"gateway"`
				} `json:"_meta"`
			}
			expectedBaseURL, expectedHeader, expectedValue := "https://gateway.invalid/v1", "Authorization", "Bearer secret"
			if json.Unmarshal(request.Params, &params) != nil || params.MethodID != "gateway" || params.Meta.Gateway.BaseURL != expectedBaseURL || params.Meta.Gateway.Headers[expectedHeader] != expectedValue {
				os.Exit(5)
			}
			_ = encoder.Encode(map[string]any{"jsonrpc": "2.0", "id": request.ID, "result": map[string]any{}})
		case "session/new":
			traceACPHelper(request.Method)
			if os.Getenv("GO_ACP_ASK_QUESTION") == "1" {
				verifyACPAskQuestionServer(request.Params)
			}
			result := map[string]any{"sessionId": "session-test"}
			if modelConfig {
				result["configOptions"] = []any{map[string]any{"id": "model", "category": "model", "type": "select", "currentValue": "gpt-other", "options": []any{map[string]any{"value": "gpt-other"}, map[string]any{"value": "gpt-test"}}}}
			}
			_ = encoder.Encode(map[string]any{"jsonrpc": "2.0", "id": request.ID, "result": result})
		case "session/load":
			traceACPHelper(request.Method)
			var params acp.LoadSessionRequest
			if json.Unmarshal(request.Params, &params) != nil || params.SessionId != "session-test" {
				os.Exit(97)
			}
			_ = encoder.Encode(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": "session-test", "update": map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "replayed-history"}}}})
			result := map[string]any{}
			if modelConfig {
				result["configOptions"] = []any{map[string]any{"id": "model", "category": "model", "type": "select", "currentValue": "gpt-test", "options": []any{map[string]any{"value": "gpt-test"}, map[string]any{"value": "gpt-other"}}}}
			}
			_ = encoder.Encode(map[string]any{"jsonrpc": "2.0", "id": request.ID, "result": result})
		case "session/set_config_option":
			var selection struct {
				Value string `json:"value"`
			}
			if err := json.Unmarshal(request.Params, &selection); err != nil {
				os.Exit(96)
			}
			traceACPHelper("model=" + selection.Value)
			_ = encoder.Encode(map[string]any{"jsonrpc": "2.0", "id": request.ID, "result": map[string]any{"configOptions": []any{map[string]any{"id": "model", "category": "model", "type": "select", "currentValue": selection.Value, "options": []any{map[string]any{"value": "gpt-test"}, map[string]any{"value": "gpt-other"}}}}}})
		case "session/prompt":
			traceACPHelper(request.Method)
			promptCount++
			if oversizedFrame {
				_ = encoder.Encode(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": "session-test", "update": map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": strings.Repeat("x", 10<<20)}}}})
				continue
			}
			if typedFailure {
				_ = encoder.Encode(map[string]any{"jsonrpc": "2.0", "id": request.ID, "result": map[string]any{"stopReason": "end_turn", "_meta": map[string]any{"jetbrains": map[string]any{"air": map[string]any{"version": 1, "sessionFailure": map[string]any{"id": "turn-error", "revision": 1, "phase": "active", "category": "auth_required", "source": "codex", "safeMessage": "Sign in to continue using Codex.", "retryable": false, "actions": []string{"login"}}}}}}})
				continue
			}
			_ = encoder.Encode(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": "session-test", "update": map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "working"}}}})
			_ = encoder.Encode(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": "session-test", "update": map[string]any{"sessionUpdate": "tool_call", "toolCallId": "tool-1", "title": "inspect", "status": "pending"}}})
			_ = encoder.Encode(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": "session-test", "update": map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": "tool-1", "title": "inspect", "status": "completed"}}})
			_ = encoder.Encode(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": "session-test", "update": map[string]any{"sessionUpdate": "usage_update", "used": 32, "size": 258400, "_meta": map[string]any{"fusion/usage": map[string]any{"schemaVersion": 1, "scope": "model_call", "inputTokens": 17, "outputTokens": 7, "reasoningTokens": 3, "cacheReadTokens": 5, "cacheWriteTokens": 0, "reasoningIncludedInOutput": true}}}}})
			if blockCancel && promptCount == 1 {
				blockedPromptID = append(json.RawMessage(nil), request.ID...)
			} else {
				_ = encoder.Encode(map[string]any{"jsonrpc": "2.0", "id": request.ID, "result": map[string]any{"stopReason": "end_turn"}})
			}
		case "session/cancel":
			if len(blockedPromptID) > 0 {
				_ = encoder.Encode(map[string]any{"jsonrpc": "2.0", "id": blockedPromptID, "result": map[string]any{"stopReason": "cancelled"}})
				blockedPromptID = nil
			}
		default:
			_ = encoder.Encode(map[string]any{"jsonrpc": "2.0", "id": request.ID, "error": map[string]any{"code": -32601, "message": "unknown"}})
		}
	}
	os.Exit(0)
}

func testExecutable(t *testing.T, root, name, testName string) string {
	t.Helper()
	path := filepath.Join(root, name)
	script := "#!/bin/sh\nexec \"" + os.Args[0] + "\" -test.run=" + testName + " -- \"$@\"\n"
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestACPAgentBridgeHelper(t *testing.T) {
	if os.Getenv("GO_WANT_ACP_AGENT_BRIDGE") != "1" {
		return
	}
	if socket := os.Getenv("FUSION_CLAUDE_OWNER_SOCKET"); socket != "" {
		cwd, _ := os.Getwd()
		arguments := os.Args[1:]
		for index, argument := range arguments {
			if argument == "--" {
				arguments = arguments[index+1:]
				break
			}
		}
		code, err := agentbridge.BridgeClaudeStream(context.Background(), socket, "owner", "", cwd, arguments, os.Stdin, os.Stdout, os.Stderr)
		if err != nil {
			_, _ = os.Stderr.WriteString("Claude owner bridge failed: " + err.Error() + "\n")
			os.Exit(13)
		}
		os.Exit(code)
	}
	if err := agentbridge.BridgeNDJSONWebSocket(context.Background(), os.Getenv("FUSION_CODEX_SOCKET"), os.Stdin, os.Stdout); err != nil {
		os.Exit(9)
	}
	os.Exit(0)
}

func TestACPCodexNativeHelper(t *testing.T) {
	if os.Getenv("GO_WANT_ACP_CODEX_NATIVE") != "1" {
		return
	}
	var socketPath string
	for index, argument := range os.Args {
		if argument == "--listen" && index+1 < len(os.Args) {
			socketPath = strings.TrimPrefix(os.Args[index+1], "unix://")
		}
	}
	listener, err := net.Listen("unix", socketPath)
	if err != nil {
		os.Exit(10)
	}
	server := &http.Server{Handler: http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		connection, acceptErr := websocket.Accept(writer, request, nil)
		if acceptErr != nil {
			return
		}
		defer connection.CloseNow()
		for {
			_, encoded, readErr := connection.Read(request.Context())
			if readErr != nil {
				return
			}
			var envelope struct {
				ID json.RawMessage `json:"id"`
			}
			_ = json.Unmarshal(encoded, &envelope)
			response, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": envelope.ID, "result": map[string]any{"ok": true}})
			if connection.Write(request.Context(), websocket.MessageText, response) != nil {
				return
			}
		}
	})}
	_ = server.Serve(listener)
	os.Exit(0)
}

// 每个节点都复验，防止第一节点通过后机器 CLI 或权限变化仍继续执行。
func TestDriverRevalidatesExecutionBeforeEveryWorkNode(t *testing.T) {
	calls := 0
	changed := errors.New("CLI executable changed")
	driver, err := New(Config{Adapters: map[string]Adapter{"codex": {RuntimeID: "codex", Version: "1", Command: []string{"never-start"}}}, ValidateExecution: func(context.Context) error { calls++; return changed }})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"plan", "implement"} {
		err := driver.Execute(context.Background(), dagrun.StageRequest{Stage: dagrun.Stage{ID: id}})
		if !errors.Is(err, changed) {
			t.Fatalf("expected capability drift refusal, got %v", err)
		}
	}
	if calls != 2 {
		t.Fatalf("validation count=%d", calls)
	}
}

func verifyACPAskQuestionServer(rawParams json.RawMessage) {
	var params acp.NewSessionRequest
	if json.Unmarshal(rawParams, &params) != nil {
		os.Exit(93)
	}
	found := false
	for _, server := range params.McpServers {
		if server.Http == nil || server.Http.Name != "skymythos_user_question" {
			continue
		}
		out, err := callWorkflowMCP(context.Background(), server)
		raw, _ := json.Marshal(out)
		if err != nil || out.IsError || !strings.Contains(string(raw), "updated") {
			os.Exit(94)
		}
		found = true
	}
	if !found {
		os.Exit(95)
	}
}
