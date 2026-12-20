package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
)

type authoringCaptureRuntime struct {
	requests []agentruntime.RuntimeRequest
}

func (r *authoringCaptureRuntime) Run(_ context.Context, req agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
	r.requests = append(r.requests, req)
	return agentruntime.RuntimeResult{Text: "ok"}, nil
}

func newAuthoringWorker(t *testing.T, repo *chattest.MemoryRepository, proposalService *workspaceagent.ProposalService, runtime agentruntime.Runtime) *workspaceagent.Worker {
	t.Helper()
	worker, err := workspaceagent.NewWorker(workspaceagent.WorkerConfig{
		Repository:     repo,
		Proposals:      proposalService,
		Runtime:        runtime,
		Principals:     workerPrincipalResolver{principal: identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}},
		PersonalMemory: workerSnapshotReader{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256}},
		Models:         workerModelResolver{},
		WorkerID:       "authoring-worker",
	})
	if err != nil {
		t.Fatal(err)
	}
	return worker
}

func hasRuntimeTool(tools []agentruntime.RuntimeTool, providerName string) bool {
	for _, tool := range tools {
		if tool.Definition().ProviderName() == providerName {
			return true
		}
	}
	return false
}

func TestAssistantResourceAuthoringToolsExposedAndFollowsQuestionContinuations(t *testing.T) {
	repo := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repo)
	proposals, _ := workspaceagent.NewProposalService(chattest.NewMemoryProposalRepository())
	rt := &authoringCaptureRuntime{}
	worker := newAuthoringWorker(t, repo, proposals, rt)

	createMsg := "帮我创建一个发布巡检专员\n\n<fusion-assistant-page-context version=\"1\">\n" +
		`{"title":"创建员工","feature":"agentbot","page":{"pageId":"employees.create","title":"创建员工","feature":"agentbot","view":{"operation":"create","type":"employee"}}}` +
		"\n</fusion-assistant-page-context>"
	turn1, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{
		WorkspaceID: "workspace-a", UserID: "user-a", Text: createMsg,
		IdempotencyKey: "authoring-1", ConversationType: workspaceagent.ConversationTypeAssistantChat,
		PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock,
	})
	if err != nil {
		t.Fatal(err)
	}
	if processed, processErr := worker.ProcessOne(t.Context()); processErr != nil || !processed {
		t.Fatalf("turn1 failed: processed=%v err=%v", processed, processErr)
	}
	if len(rt.requests) != 1 {
		t.Fatalf("expected 1 runtime call, got %d", len(rt.requests))
	}
	req1 := rt.requests[0]
	if !hasRuntimeTool(req1.AdditionalTools, workspaceagent.NativeAskUserTool) {
		t.Fatal("expected skymythos_ask_user__v1 to be exposed in authoring assistant_chat")
	}
	if hasRuntimeTool(req1.AdditionalTools, agentruntime.NativePlanTool) {
		t.Fatal("unexpected skymythos_plan_update__v1 in authoring assistant_chat")
	}
	if !hasRuntimeTool(req1.AdditionalTools, workspaceagent.ProposalResourceProviderName) {
		t.Fatal("expected prepare_resource_create__v1 to be exposed in authoring assistant_chat")
	}
	if !strings.Contains(req1.SystemPrompt, "builtin:skymythos-resource-authoring") || !strings.Contains(req1.SystemPrompt, "references/employee.md") {
		t.Fatalf("expected authoring guidance in system prompt, got: %q", req1.SystemPrompt)
	}

	// Emulate skymythos_ask_user__v1 being executed during turn1 by recording an EventQuestionRequested on a running turn,
	// or test QuestionResponse continuation across accept/decline/cancel:
	qTurn2, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{
		WorkspaceID: "workspace-a", UserID: "user-a", ConversationID: turn1.Conversation.ID, Text: createMsg,
		IdempotencyKey: "authoring-ask", ConversationType: workspaceagent.ConversationTypeAssistantChat,
		PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock,
	})
	if err != nil {
		t.Fatal(err)
	}
	askRuntime := &assistantAskRuntime{message: "涉及外部写入时如何处理？"}
	askWorker := newAuthoringWorker(t, repo, proposals, askRuntime)
	if processed, processErr := askWorker.ProcessOne(t.Context()); processErr != nil || !processed {
		t.Fatalf("ask turn failed: processed=%v err=%v", processed, processErr)
	}

	for idx, action := range []workspaceagent.QuestionResponseAction{workspaceagent.QuestionResponseAccept, workspaceagent.QuestionResponseDecline, workspaceagent.QuestionResponseCancel} {
		// Re-ask before each continuation since each QuestionResponse starts a fresh Turn on the latest question
		respReq := workspaceagent.StartTurnRequest{
			WorkspaceID: "workspace-a", UserID: "user-a", ConversationID: turn1.Conversation.ID,
			Text: "用户回答", IdempotencyKey: "resp-" + string(action), ConversationType: workspaceagent.ConversationTypeAssistantChat,
			PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock,
			QuestionResponse: &workspaceagent.QuestionResponse{TurnID: qTurn2.Turn.ID, QuestionID: askRuntime.lastQuestionID, Action: action, Answer: map[workspaceagent.QuestionResponseAction]string{workspaceagent.QuestionResponseAccept: "先人工确认"}[action]},
		}
		if idx > 0 {
			// Prepare a fresh question turn on the conversation so validateQuestionContinuation passes
			nextAsk, askErr := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{
				WorkspaceID: "workspace-a", UserID: "user-a", ConversationID: turn1.Conversation.ID, Text: createMsg,
				IdempotencyKey: "reask-" + string(action), ConversationType: workspaceagent.ConversationTypeAssistantChat,
				PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock,
			})
			if askErr != nil {
				t.Fatal(askErr)
			}
			if processed, pErr := askWorker.ProcessOne(t.Context()); pErr != nil || !processed {
				t.Fatalf("reask(%s) failed: processed=%v err=%v", action, processed, pErr)
			}
			respReq.QuestionResponse.TurnID = nextAsk.Turn.ID
			respReq.QuestionResponse.QuestionID = askRuntime.lastQuestionID
		}
		acceptedResp, respErr := service.StartTurn(t.Context(), respReq)
		if respErr != nil {
			t.Fatalf("StartTurn(%s) failed: %v", action, respErr)
		}
		if processed, pErr := worker.ProcessOne(t.Context()); pErr != nil || !processed {
			t.Fatalf("ProcessOne(%s) failed: processed=%v err=%v", action, processed, pErr)
		}
		latestReq := rt.requests[len(rt.requests)-1]
		if latestReq.TurnID != acceptedResp.Turn.ID {
			t.Fatalf("unexpected turn id %q != %q", latestReq.TurnID, acceptedResp.Turn.ID)
		}
		if !hasRuntimeTool(latestReq.AdditionalTools, workspaceagent.NativeAskUserTool) || !hasRuntimeTool(latestReq.AdditionalTools, workspaceagent.ProposalResourceProviderName) {
			t.Fatalf("question continuation %s lost authoring tools", action)
		}
	}

	// Plain assistant_chat without creation context must NOT expose skymythos_ask_user__v1 or prepare_resource_create__v1
	plainTurn, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{
		WorkspaceID: "workspace-a", UserID: "user-a", Text: "平台概览怎么查看？",
		IdempotencyKey: "plain-1", ConversationType: workspaceagent.ConversationTypeAssistantChat,
		PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock,
	})
	if err != nil {
		t.Fatal(err)
	}
	if processed, pErr := worker.ProcessOne(t.Context()); pErr != nil || !processed {
		t.Fatalf("plain turn failed: %v", pErr)
	}
	plainReq := rt.requests[len(rt.requests)-1]
	if plainReq.TurnID != plainTurn.Turn.ID {
		t.Fatalf("expected plainTurn %q, got %q", plainTurn.Turn.ID, plainReq.TurnID)
	}
	if hasRuntimeTool(plainReq.AdditionalTools, workspaceagent.NativeAskUserTool) || hasRuntimeTool(plainReq.AdditionalTools, workspaceagent.ProposalResourceProviderName) {
		t.Fatal("plain assistant_chat must not expose creation authoring tools")
	}

	// MCP creation context must NOT expose skymythos_ask_user__v1, prepare_resource_create__v1, or authoring SOP
	for _, tc := range []struct {
		name string
		view string
	}{
		{"create view", `{"operation":"create","type":"mcp"}`},
		{"resourceDraft", `{"resourceDraft":"{\"draftId\":\"draft-mcp\",\"resourceKind\":\"mcp\",\"revision\":1,\"scope\":\"workspace\"}"}`},
	} {
		mcpMsg := "帮我接入一个 MCP 服务\n\n<fusion-assistant-page-context version=\"1\">\n" +
			`{"title":"创建 MCP","feature":"marketplace","page":{"pageId":"marketplace.mcp.create","title":"创建 MCP","feature":"marketplace","view":` + tc.view + `}}` +
			"\n</fusion-assistant-page-context>"
		mcpTurn, mcpErr := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{
			WorkspaceID: "workspace-a", UserID: "user-a", Text: mcpMsg,
			IdempotencyKey: "mcp-" + tc.name, ConversationType: workspaceagent.ConversationTypeAssistantChat,
			PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock,
		})
		if mcpErr != nil {
			t.Fatal(mcpErr)
		}
		if processed, pErr := worker.ProcessOne(t.Context()); pErr != nil || !processed {
			t.Fatalf("mcp turn(%s) failed: %v", tc.name, pErr)
		}
		mcpReq := rt.requests[len(rt.requests)-1]
		if mcpReq.TurnID != mcpTurn.Turn.ID {
			t.Fatalf("expected mcpTurn %q, got %q", mcpTurn.Turn.ID, mcpReq.TurnID)
		}
		if hasRuntimeTool(mcpReq.AdditionalTools, workspaceagent.NativeAskUserTool) || hasRuntimeTool(mcpReq.AdditionalTools, workspaceagent.ProposalResourceProviderName) {
			t.Fatalf("mcp assistant_chat (%s) must not expose creation authoring tools", tc.name)
		}
		if strings.Contains(mcpReq.SystemPrompt, "builtin:skymythos-resource-authoring") || strings.Contains(mcpReq.SystemPrompt, "references/mcp.md") {
			t.Fatalf("mcp assistant_chat (%s) must not inject authoring SOP prompt", tc.name)
		}
	}

	// Managed Agent creation context must expose skymythos_ask_user__v1, prepare_resource_create__v1, and references/managed_agent.md
	maMsg := "帮我创建一个云端值守运维助手\n\n<fusion-assistant-page-context version=\"1\">\n" +
		`{"title":"新建 Managed Agent","feature":"cowork","page":{"pageId":"autopilot.managed.create","title":"新建 Managed Agent","feature":"cowork","view":{"operation":"create","type":"managed_agent"}}}` +
		"\n</fusion-assistant-page-context>"
	maTurn, maErr := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{
		WorkspaceID: "workspace-a", UserID: "user-a", Text: maMsg,
		IdempotencyKey: "managed-agent-1", ConversationType: workspaceagent.ConversationTypeAssistantChat,
		PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock,
	})
	if maErr != nil {
		t.Fatal(maErr)
	}
	if processed, pErr := worker.ProcessOne(t.Context()); pErr != nil || !processed {
		t.Fatalf("managed_agent turn failed: processed=%v err=%v", processed, pErr)
	}
	maReq := rt.requests[len(rt.requests)-1]
	if maReq.TurnID != maTurn.Turn.ID {
		t.Fatalf("expected maTurn %q, got %q", maTurn.Turn.ID, maReq.TurnID)
	}
	if !hasRuntimeTool(maReq.AdditionalTools, workspaceagent.NativeAskUserTool) || !hasRuntimeTool(maReq.AdditionalTools, workspaceagent.ProposalResourceProviderName) {
		t.Fatal("managed_agent assistant_chat must expose authoring tools")
	}
	if !strings.Contains(maReq.SystemPrompt, "builtin:skymythos-resource-authoring") || !strings.Contains(maReq.SystemPrompt, "references/managed_agent.md") {
		t.Fatalf("expected managed_agent authoring guidance in system prompt, got: %q", maReq.SystemPrompt)
	}
}

type assistantAskRuntime struct {
	message        string
	lastQuestionID string
}

func (r *assistantAskRuntime) Run(ctx context.Context, req agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
	for _, tool := range req.AdditionalTools {
		if tool.Definition().ProviderName() != workspaceagent.NativeAskUserTool {
			continue
		}
		args, _ := json.Marshal(map[string]any{"message": r.message, "options": []string{"仅输出检查清单", "写操作前人工确认"}})
		out, err := tool.Execute(ctx, agentruntime.RuntimeToolCall{TurnID: req.TurnID, WorkspaceID: req.WorkspaceID, Name: workspaceagent.NativeAskUserTool, Arguments: args})
		if err != nil {
			return agentruntime.RuntimeResult{}, err
		}
		var envelope struct {
			Question agentruntime.NativeQuestion `json:"question"`
		}
		if jsonErr := json.Unmarshal(out, &envelope); jsonErr != nil {
			return agentruntime.RuntimeResult{}, jsonErr
		}
		r.lastQuestionID = envelope.Question.ID
		text, _ := agentruntime.NativeQuestionText(workspaceagent.NativeAskUserTool, out)
		return agentruntime.RuntimeResult{Text: text}, nil
	}
	return agentruntime.RuntimeResult{Text: "no question tool"}, nil
}

func TestResourceReceiptVerifierSupportsMarketplaceTemplatesFallback(t *testing.T) {
	p := identity.Principal{SubjectID: "user", WorkspaceIDs: []string{"ws"}}
	v := &workspaceagent.ResourceReceiptVerifier{
		Assets: employeeReaderFunc(func(_ context.Context, _ identity.Principal, id string) (assetlibrary.Asset, error) {
			switch id {
			case "tpl-flow":
				return assetlibrary.Asset{ID: id, Kind: assetlibrary.KindFlow, Scope: assetlibrary.ScopeWorkspace, AuthorUserID: "user", MaintenanceWorkspaceID: "ws"}, nil
			case "tpl-worknode":
				return assetlibrary.Asset{ID: id, Kind: assetlibrary.KindWorkNode, Scope: assetlibrary.ScopePublic, AuthorUserID: "user", MaintenanceWorkspaceID: "ws"}, nil
			case "tpl-other-owner":
				return assetlibrary.Asset{ID: id, Kind: assetlibrary.KindFlow, Scope: assetlibrary.ScopeWorkspace, AuthorUserID: "other", MaintenanceWorkspaceID: "ws"}, nil
			default:
				return assetlibrary.Asset{}, errors.New("not found")
			}
		}),
	}
	for _, tc := range []struct {
		kind string
		id   string
		want string
	}{
		{"flow", "tpl-flow", "/w/ws/marketplace/templates/tpl-flow?edit=1"},
		{"worknode", "tpl-worknode", "/w/ws/marketplace/templates/tpl-worknode?edit=1"},
	} {
		payload, _ := json.Marshal(workspaceagent.ResourceProposalInput{ResourceKind: tc.kind, DraftID: "draft", Scope: "workspace"})
		proposal := workspaceagent.ActionProposal{ID: "draft", Kind: workspaceagent.ActionResourceCreate, Payload: payload, UserID: "user", WorkspaceID: "ws"}
		res, err := v.VerifyActionReceipt(t.Context(), p, proposal, workspaceagent.ActionResult{ResourceKind: tc.kind, ResourceID: tc.id})
		if err != nil || res.Link != tc.want {
			t.Fatalf("%s/%s: got (%+v, %v), want link %q", tc.kind, tc.id, res, err, tc.want)
		}
	}
	payload, _ := json.Marshal(workspaceagent.ResourceProposalInput{ResourceKind: "flow", DraftID: "draft", Scope: "workspace"})
	proposal := workspaceagent.ActionProposal{ID: "draft", Kind: workspaceagent.ActionResourceCreate, Payload: payload, UserID: "user", WorkspaceID: "ws"}
	if _, err := v.VerifyActionReceipt(t.Context(), p, proposal, workspaceagent.ActionResult{ResourceKind: "flow", ResourceID: "tpl-other-owner"}); err == nil {
		t.Fatal("expected foreign template owner to be rejected")
	}
}

func TestAssistantResourceAuthoringRaisesRuntimeBudgetOnlyForAuthoring(t *testing.T) {
	base := agentruntime.RuntimeBudget{MaxModelCalls: 16, MaxToolCalls: 32}
	authoringMsg := "帮我创建一个 Flow\n\n<fusion-assistant-page-context version=\"1\">\n" +
		`{"title":"创建 Flow","page":{"pageId":"marketplace.flows","view":{"operation":"create","type":"flow"}}}` +
		"\n</fusion-assistant-page-context>"
	authoringDetail := workspaceagent.ConversationDetail{
		Conversation: workspaceagent.Conversation{Type: workspaceagent.ConversationTypeAssistantChat},
		Messages:     []workspaceagent.Message{{ID: "m1", Role: "user", Text: authoringMessageText("ignore")}},
	}
	_ = authoringDetail
	detail := workspaceagent.ConversationDetail{
		Conversation: workspaceagent.Conversation{Type: workspaceagent.ConversationTypeAssistantChat},
		Messages:     []workspaceagent.Message{{ID: "m1", Role: "user", Text: authoringMsg}},
	}
	raised := workspaceagent.AuthoringRuntimeBudget(base, detail, workspaceagent.Turn{MessageID: "m1"})
	if raised.MaxModelCalls != 24 || raised.MaxToolCalls != 40 {
		t.Fatalf("authoring budget = %+v, want MaxModelCalls=24 MaxToolCalls=40", raised)
	}
	plain := workspaceagent.AuthoringRuntimeBudget(base, workspaceagent.ConversationDetail{
		Conversation: workspaceagent.Conversation{Type: workspaceagent.ConversationTypeAssistantChat},
		Messages:     []workspaceagent.Message{{ID: "m1", Role: "user", Text: "普通问答"}},
	}, workspaceagent.Turn{MessageID: "m1"})
	if plain.MaxModelCalls != 16 || plain.MaxToolCalls != 32 {
		t.Fatalf("plain budget changed: %+v", plain)
	}
}
