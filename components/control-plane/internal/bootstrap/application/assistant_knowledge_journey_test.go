package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	registry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	appassistant "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/assistant"
	appknowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/knowledgesync"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	assetlibrarytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/assetlibrarytest"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
)

const journeySnapshotHash = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

type journeyInstructions struct{}

func (journeyInstructions) GetPersonalInstructions(context.Context, iam.Principal) (iam.PersonalInstructions, error) {
	return iam.PersonalInstructions{}, nil
}
func (journeyInstructions) ResolveSystemSkills(context.Context, iam.Principal, string) ([]registry.ResolvedSystemSkill, error) {
	return nil, nil
}

type journeyDependencies struct{ principal iam.Principal }

func (d journeyDependencies) ResolveActivePrincipal(context.Context, string) (iam.Principal, error) {
	return d.principal, nil
}
func (journeyDependencies) GetSnapshot(context.Context, iam.Principal, string) (personalmemory.Snapshot, error) {
	return personalmemory.Snapshot{ID: "snapshot", SHA256: journeySnapshotHash}, nil
}
func (journeyDependencies) Lock(context.Context) (workspaceagent.ModelLock, error) {
	return workspaceagent.ModelLock{}, nil
}
func (journeyDependencies) Resolve(context.Context, workspaceagent.ModelLock) (modelconfig.FrozenModel, error) {
	return modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: "https://gateway.invalid/v1", Model: "test"}, nil
}

type journeyKnowledge struct {
	workspaceagent.KnowledgeWorkspace
	recall      knowledge.SessionRecallRequest
	recallActor knowledge.Principal
	usage       knowledge.SessionQualityUsageRequest
	usageActor  knowledge.Principal
	searchCalls int
	recalls     int
	reports     int
}

func (k *journeyKnowledge) Search(context.Context, knowledge.Principal, string, int) ([]knowledge.SearchHit, error) {
	k.searchCalls++
	return nil, errors.New("unexpected transient search")
}
func (k *journeyKnowledge) RecallSession(_ context.Context, p knowledge.Principal, req knowledge.SessionRecallRequest) (knowledge.SessionRecallResult, error) {
	k.recalls++
	k.recallActor, k.recall = p, req
	return knowledge.SessionRecallResult{EvidenceID: "evidence-a", Count: 1, Hits: []knowledge.SearchHit{{KnowledgeBaseID: req.KnowledgeBaseID, DocumentID: "document-a", DocumentRevisionID: "revision-a", ChunkID: "chunk-a", Content: "权限需要校验"}}}, nil
}
func (k *journeyKnowledge) ReportSessionUsage(_ context.Context, p knowledge.Principal, req knowledge.SessionQualityUsageRequest) (knowledge.QualityReceipt, error) {
	k.reports++
	k.usageActor, k.usage = p, req
	return knowledge.QualityReceipt{ID: req.ReportID, Status: "accepted"}, nil
}

type journeyRuntime struct {
	err     error
	content string
	result  knowledge.SessionRecallResult
}

// 只模拟模型选择工具的顺序；Worker、工具装配、授权包装和入参绑定均走真实实现。
func (r *journeyRuntime) Run(ctx context.Context, req agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
	r.err = r.run(ctx, req)
	if r.err != nil {
		return agentruntime.RuntimeResult{}, r.err
	}
	return agentruntime.RuntimeResult{Text: "已根据召回结果回答。"}, nil
}

func (r *journeyRuntime) run(ctx context.Context, req agentruntime.RuntimeRequest) error {
	if !strings.Contains(req.SystemPrompt, "builtin:skymythos-kg-query") {
		return errors.New("missing frozen knowledge skill instruction")
	}
	tools, err := agentruntime.ResolveRuntimeTools(req)
	if err != nil {
		return err
	}
	if len(tools) != 4 {
		return fmt.Errorf("retrieval test exposed tools outside the evidence path: %d", len(tools))
	}
	output, err := journeyCall(ctx, req, tools, "system_skill_read__v1", json.RawMessage(`{"skillId":"builtin:skymythos-kg-query","path":"SKILL.md"}`))
	if err != nil {
		return err
	}
	var skill struct {
		Content string `json:"content"`
	}
	if err = json.Unmarshal(output, &skill); err != nil {
		return err
	}
	r.content = skill.Content
	if !strings.Contains(skill.Content, "SkyMythos KG Query") || !strings.Contains(skill.Content, "knowledge_usage_report__v1") {
		return errors.New("missing knowledge method body")
	}
	output, err = journeyCall(ctx, req, tools, "knowledge_recall__v1", json.RawMessage(`{"query":"权限边界"}`))
	if err != nil {
		return err
	}
	var result struct {
		Status string `json:"status"`
		knowledge.SessionRecallResult
	}
	if err = json.Unmarshal(output, &result); err != nil {
		return err
	}
	if result.Status != "ok" || result.EvidenceID == "" || result.Count != 1 || len(result.Hits) != 1 {
		return fmt.Errorf("invalid recall result: %s", output)
	}
	r.result = result.SessionRecallResult
	return journeyReport(ctx, req, tools, r.result)
}

func journeyReport(ctx context.Context, req agentruntime.RuntimeRequest, tools []agentruntime.RuntimeTool, result knowledge.SessionRecallResult) error {
	hit := result.Hits[0]
	input := map[string]any{"reportId": "report-a", "evidenceId": result.EvidenceID, "helpfulness": "helpful", "uses": []map[string]string{{"knowledgeBaseId": hit.KnowledgeBaseID, "documentId": hit.DocumentID, "revisionId": hit.DocumentRevisionID, "chunkId": hit.ChunkID, "usage": "cited"}}, "issueCodes": []string{}}
	encoded, err := json.Marshal(input)
	if err != nil {
		return err
	}
	output, err := journeyCall(ctx, req, tools, "knowledge_usage_report__v1", encoded)
	if err != nil {
		return err
	}
	var receipt knowledge.QualityReceipt
	if err = json.Unmarshal(output, &receipt); err != nil {
		return err
	}
	if receipt.Status != "accepted" || receipt.ID != "report-a" {
		return fmt.Errorf("usage was not accepted: %s", output)
	}
	return nil
}

func journeyCall(ctx context.Context, req agentruntime.RuntimeRequest, tools []agentruntime.RuntimeTool, name string, args json.RawMessage) (json.RawMessage, error) {
	for _, tool := range tools {
		if tool.Definition().ProviderName() != name {
			continue
		}
		output, err := tool.Execute(ctx, agentruntime.RuntimeToolCall{Name: name, TurnID: req.TurnID, WorkspaceID: req.WorkspaceID, Arguments: args})
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		return output, nil
	}
	return nil, fmt.Errorf("missing runtime tool %s", name)
}

func TestAssistantKnowledgeJourney(t *testing.T) {
	t.Parallel()
	principal := iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}, Memberships: []iam.Membership{{UserID: "user-a", WorkspaceID: "workspace-a", OrganizationID: "org-a", Role: iam.WorkspaceMember}}}
	resolver := chatInstructionResolver{personal: journeyInstructions{}, skills: journeyInstructions{}}
	sources, err := resolver.ResolveInstructions(t.Context(), principal, "workspace-a", workspaceagent.ConversationTypeAssistantChat)
	if err != nil {
		t.Fatal(err)
	}
	repository := chattest.NewMemoryRepository()
	service, err := workspaceagent.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	message := "查询权限边界\n\n<fusion-assistant-page-context version=\"1\">\n" + `{"feature":"knowledge","page":{"view":{"operation":"retrieval_test"},"resources":[{"kind":"knowledge_base","id":"base-a"}]}}` + "\n</fusion-assistant-page-context>"
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", Text: message, ConversationType: workspaceagent.ConversationTypeAssistantChat, IdempotencyKey: "journey", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: journeySnapshotHash, Instructions: &workspaceagent.InstructionSnapshot{CapturedAt: time.Now(), Sources: sources}})
	if err != nil {
		t.Fatal(err)
	}
	backend, runtime := &journeyKnowledge{}, &journeyRuntime{}
	worker := journeyWorker(t, repository, principal, backend, runtime)
	if processed, processErr := worker.ProcessOne(t.Context()); processErr != nil || !processed || runtime.err != nil {
		t.Fatalf("ProcessOne=%v, %v; runtime=%v", processed, processErr, runtime.err)
	}
	journeyAssertResult(t, service, accepted, backend, runtime, "base-a")
}

func journeyWorker(t *testing.T, repository workspaceagent.Repository, principal iam.Principal, backend *journeyKnowledge, runtime *journeyRuntime) *workspaceagent.Worker {
	t.Helper()
	queries, err := workspaceagent.NewQueryToolRegistry(appknowledge.RecallRegistration(backend))
	if err != nil {
		t.Fatal(err)
	}
	assets, err := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	if err != nil {
		t.Fatal(err)
	}
	policy := appassistant.NewBuiltinAgentToolPolicy(assets)
	queries.UseToolPolicy(policy)
	authorizer, err := workspaceagent.NewWorkspaceQueryToolAuthorizer(workspaceagent.QueryToolRef{Name: "knowledge_recall", Version: "v1"})
	if err != nil {
		t.Fatal(err)
	}
	deps := journeyDependencies{principal: principal}
	worker, err := workspaceagent.NewWorker(workspaceagent.WorkerConfig{Repository: repository, Runtime: runtime, Principals: deps, PersonalMemory: deps, Models: deps, QueryTools: queries, ToolAuthorizer: authorizer, KnowledgeTools: &workspaceagent.KnowledgeTools{Service: backend, Policy: policy}, WorkerID: "journey", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	return worker
}

func TestAssistantWorkspaceKnowledgeJourney(t *testing.T) {
	t.Parallel()
	principal := iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}, Memberships: []iam.Membership{{UserID: "user-a", WorkspaceID: "workspace-a", OrganizationID: "org-a", Role: iam.WorkspaceMember}}}
	resolver := chatInstructionResolver{personal: journeyInstructions{}, skills: journeyInstructions{}}
	sources, err := resolver.ResolveInstructions(t.Context(), principal, "workspace-a", workspaceagent.ConversationTypeAssistantChat)
	if err != nil {
		t.Fatal(err)
	}
	repository := chattest.NewMemoryRepository()
	service, err := workspaceagent.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	message := "查询权限边界\n\n<fusion-assistant-page-context version=\"1\">\n" + `{"feature":"knowledge","page":{"pageId":"knowledge.search","view":{"operation":"retrieval_test"},"resources":[]}}` + "\n</fusion-assistant-page-context>"
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", Text: message, ConversationType: workspaceagent.ConversationTypeAssistantChat, IdempotencyKey: "workspace-journey", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: journeySnapshotHash, Instructions: &workspaceagent.InstructionSnapshot{CapturedAt: time.Now(), Sources: sources}})
	if err != nil {
		t.Fatal(err)
	}
	backend, runtime := &journeyKnowledge{}, &journeyRuntime{}
	worker := journeyWorker(t, repository, principal, backend, runtime)
	if processed, processErr := worker.ProcessOne(t.Context()); processErr != nil || !processed || runtime.err != nil {
		t.Fatalf("ProcessOne=%v, %v; runtime=%v", processed, processErr, runtime.err)
	}
	journeyAssertResult(t, service, accepted, backend, runtime, "")
}

func journeyAssertResult(t *testing.T, service *workspaceagent.Service, accepted workspaceagent.Acceptance, backend *journeyKnowledge, runtime *journeyRuntime, expectedBaseID string) {
	t.Helper()
	recall := backend.recall
	if backend.recalls != 1 || backend.searchCalls != 0 || recall.WorkspaceID != "workspace-a" || recall.ConversationID != accepted.Conversation.ID || recall.TurnID != accepted.Turn.ID || recall.KnowledgeBaseID != expectedBaseID || recall.Query != "权限边界" || recall.Limit != 5 || recall.ExecutionKind != "assistant_chat" || backend.recallActor.SubjectID != "user-a" {
		t.Fatalf("unbound recall: calls=%d search=%d request=%+v actor=%+v", backend.recalls, backend.searchCalls, recall, backend.recallActor)
	}
	usage := backend.usage
	if backend.reports != 1 || usage.WorkspaceID != recall.WorkspaceID || usage.ConversationID != recall.ConversationID || usage.TurnID != recall.TurnID || usage.EvidenceID != runtime.result.EvidenceID || usage.Skill != "skymythos-kg-query" || usage.WorkNodeID != "" || usage.Attempt != 0 || backend.usageActor.SubjectID != "user-a" {
		t.Fatalf("unbound usage: calls=%d request=%+v actor=%+v", backend.reports, usage, backend.usageActor)
	}
	if len(usage.Uses) != 1 || usage.Uses[0].KnowledgeBaseID != expectedBaseID || usage.Uses[0].DocumentID != "document-a" || usage.Uses[0].RevisionID != "revision-a" || usage.Uses[0].ChunkID != "chunk-a" || usage.Uses[0].Usage != "cited" {
		t.Fatalf("usage did not reference returned hit: %+v", usage.Uses)
	}
	detail, err := service.GetConversation(t.Context(), "user-a", "workspace-a", accepted.Conversation.ID)
	if err != nil || len(detail.Turns) != 1 || detail.Turns[0].Status != workspaceagent.TurnSucceeded || detail.Turns[0].WorkRootID != "" || detail.Conversation.ProjectID != "" || len(detail.Messages) != 2 || detail.Messages[1].Text != "已根据召回结果回答。" {
		t.Fatalf("unexpected completed conversation: %+v, %v", detail, err)
	}
}
