package application

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	botchannel "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	idempotencytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/idempotencytest"
	httpidentity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/identity"
)

func invokeAssistantTool(t *testing.T, ctx context.Context, r agentruntime.RuntimeRequest, index int, arguments string) json.RawMessage {
	t.Helper()
	tool := r.AdditionalTools[index]
	output, err := tool.Execute(ctx, agentruntime.RuntimeToolCall{TurnID: r.TurnID, WorkspaceID: r.WorkspaceID, Name: tool.Definition().ProviderName(), Arguments: json.RawMessage(arguments)})
	if err != nil {
		t.Fatalf("%s: %v", tool.Definition().Name, err)
	}
	return output
}
func newIdentityAssistantBackend(t *testing.T, identity *iam.Service, runtime *platformAssistantRuntimeFixture) (*larkPlatformBackend, *platformOperationBridge, *http.ServeMux) {
	t.Helper()
	bridge, mux := newPlatformOperationBridge(), http.NewServeMux()
	if err := bridge.Bind(mux, identity, idempotencytest.NewMemoryStore()); err != nil {
		t.Fatal(err)
	}
	assistant, err := newLarkPlatformAssistant(runtime, stubWorkspaceModels{}, identity, bridge)
	if err != nil {
		t.Fatal(err)
	}
	backend := &larkPlatformBackend{larkPlatformBackendDependencies: larkPlatformBackendDependencies{Identity: identity, WorkspaceAgent: &workspaceagent.Application{}, Assistant: assistant}}
	return backend, bridge, mux
}

// processLegacyAssistant 模拟升级前已持久受理的 running 回合，覆盖旧确认与报告恢复路径。
func processLegacyAssistant(backend *larkPlatformBackend, ctx context.Context, actor botchannel.Actor, session botchannel.Session, input botchannel.Input) (botchannel.Result, error) {
	if input.Command == "" && !legacyAssistantInFlight(session.AssistantTurn) {
		if input.IdempotencyKey == "" {
			input.IdempotencyKey = "legacy-test-turn"
		}
		session.AssistantTurn = &botchannel.AssistantTurn{ID: input.IdempotencyKey, State: "running", OriginalText: input.Text}
	}
	return backend.Process(ctx, actor, session, input)
}

// 旧持久回合→Runtime 工具→私有认证→个人资料业务 handler。
func TestLegacyLarkAssistantRunsActualPersonalWriteAndRead(t *testing.T) {
	t.Parallel()
	identity, principal := newLarkBackendIdentity(t)
	runtime := &platformAssistantRuntimeFixture{}
	backend, bridge, mux := newIdentityAssistantBackend(t, identity, runtime)
	handler := bridge.Authenticator(&platformBridgeExternalAuth{}).Middleware(httpidentity.New(httpidentity.Config{PersonalInstructions: identity}))
	mux.Handle("POST /api/v1/account/ai-instructions-save", handler)
	mux.Handle("GET /api/v1/account/ai-instructions-get", handler)
	phase := 0
	runtime.run = func(ctx context.Context, r agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
		phase++
		if phase == 1 {
			invokeAssistantTool(t, ctx, r, 1, `{"operationId":"personalInstructionsSave"}`)
			requestAssistantConfirmation(t, ctx, r, `{"operationId":"personalInstructionsSave","body":{"enabled":true,"text":"回答使用中文","expectedRevision":0}}`)
			return agentruntime.RuntimeResult{Text: "不能投递的模型正文"}, ctx.Err()
		}
		invokeAssistantTool(t, ctx, r, 1, `{"operationId":"personalInstructionsGet"}`)
		own := invokeAssistantTool(t, ctx, r, 2, `{"operationId":"personalInstructionsGet"}`)
		if !strings.Contains(string(own), "回答使用中文") {
			t.Fatalf("read=%s", own)
		}
		return agentruntime.RuntimeResult{Text: "已保存你的个人指令。"}, nil
	}
	actor := botchannel.Actor{UserID: principal.SubjectID}
	pending, err := processLegacyAssistant(backend, t.Context(), actor, botchannel.Session{UserID: principal.SubjectID}, botchannel.Input{Text: "把我的个人指令设为回答使用中文", IdempotencyKey: "same-durable-message", ReplyID: "same-reply"})
	if err != nil || pending.Assistant == nil || pending.Assistant.State != "confirmation_required" {
		t.Fatalf("pending=%#v %v", pending, err)
	}
	before, _ := identity.GetPersonalInstructions(t.Context(), principal)
	if before.Revision != 0 {
		t.Fatalf("write ran before confirmation: %#v", before)
	}
	result := completeAssistantConfirmation(t, backend, actor, pending)
	if err := backend.CanDeliver(t.Context(), actor, result.Session); err != nil {
		t.Fatal(err)
	}
	stored, err := identity.GetPersonalInstructions(t.Context(), principal)
	if err != nil || stored.Revision != 1 || stored.Text != "回答使用中文" || phase != 2 || result.ReplyID != "same-reply" {
		t.Fatalf("stored=%#v result=%#v phase=%d err=%v", stored, result, phase, err)
	}
}

func newCrossWorkspaceAssistant(t *testing.T) (*larkPlatformBackend, *iam.Service, iam.Principal, iam.Principal, string, *platformAssistantRuntimeFixture, *bool) {
	t.Helper()
	identity, admin := newLarkBackendIdentity(t)
	workspace, err := identity.CreateWorkspace(t.Context(), admin, iam.CreateWorkspaceInput{OrganizationID: admin.Memberships[0].OrganizationID, Name: "B", Region: "test"})
	if err != nil {
		t.Fatal(err)
	}
	member, err := identity.CreateWorkspaceMember(t.Context(), admin, admin.WorkspaceIDs[0], "member@example.test", "Member", iam.WorkspaceMember)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = identity.AddExistingWorkspaceMember(t.Context(), admin, workspace.ID, member.Member.UserID, iam.WorkspaceMember); err != nil {
		t.Fatal(err)
	}
	principal, err := identity.ResolveActivePrincipal(t.Context(), member.Member.UserID)
	if err != nil {
		t.Fatal(err)
	}
	runtime := &platformAssistantRuntimeFixture{}
	backend, bridge, mux := newIdentityAssistantBackend(t, identity, runtime)
	objectReadable := true
	mux.Handle("GET /api/v1/workspace/get", bridge.Authenticator(&platformBridgeExternalAuth{}).Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if _, err := authz.RequireWorkspace(r.Context(), r.URL.Query().Get("workspaceId")); err != nil {
			w.WriteHeader(403)
			_, _ = w.Write([]byte(`{"error":"forbidden"}`))
			return
		}
		if !objectReadable {
			_, _ = w.Write([]byte(`{"items":[]}`))
			return
		}
		_, _ = w.Write([]byte(`{"content":"B private content"}`))
	})))
	runtime.run = func(ctx context.Context, r agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
		invokeAssistantTool(t, ctx, r, 1, `{"operationId":"workspaceSettingsGet"}`)
		invokeAssistantTool(t, ctx, r, 2, `{"operationId":"workspaceSettingsGet","query":{"workspaceId":"`+workspace.ID+`"}}`)
		if r.OnTextDelta != nil {
			if err := r.OnTextDelta(ctx, "B private content"); err != nil {
				return agentruntime.RuntimeResult{}, err
			}
		}
		return agentruntime.RuntimeResult{Text: "B private content"}, nil
	}
	return backend, identity, admin, principal, workspace.ID, runtime, &objectReadable
}

// 空语境或选A查询B的正文与进度快照都冻结B读取依据，B撤权后不得继续投递。
func TestLegacyLarkAssistantDeliveryRejectsRevokedUnselectedWorkspace(t *testing.T) {
	t.Parallel()
	for _, selected := range []bool{false, true} {
		t.Run(map[bool]string{false: "no-workspace", true: "selected-A"}[selected], func(t *testing.T) {
			backend, identity, admin, principal, workspace, _, _ := newCrossWorkspaceAssistant(t)
			actor, session := botchannel.Actor{UserID: principal.SubjectID}, botchannel.Session{UserID: principal.SubjectID}
			if selected {
				session.WorkspaceID = admin.WorkspaceIDs[0]
			}
			var progressProof botchannel.PlatformAuthority
			input := botchannel.Input{Text: "读取B", IdempotencyKey: "read-B", ProgressWithAuthority: func(_ context.Context, _ string, p botchannel.PlatformAuthority) error { progressProof = p; return nil }}
			result, err := processLegacyAssistant(backend, t.Context(), actor, session, input)
			if err != nil || len(result.Session.PlatformAuthority.Reads) != 1 || len(progressProof.Reads) != 1 {
				t.Fatalf("result=%#v progress=%#v err=%v", result, progressProof, err)
			}
			if err = identity.RemoveWorkspaceMember(t.Context(), admin, workspace, principal.SubjectID); err != nil {
				t.Fatal(err)
			}
			if err = backend.CanDeliver(t.Context(), actor, result.Session); !errors.Is(err, botchannel.ErrUnauthorized) {
				t.Fatalf("revoked result=%v", err)
			}
			session.PlatformAuthority = &progressProof
			if err = backend.CanDeliver(t.Context(), actor, session); !errors.Is(err, botchannel.ErrUnauthorized) {
				t.Fatalf("revoked progress=%v", err)
			}
		})
	}
}

func TestLegacyLarkAssistantDeliveryRejectsObjectACLChangeAndClearsOldHistory(t *testing.T) {
	t.Parallel()
	backend, _, _, principal, _, runtime, readable := newCrossWorkspaceAssistant(t)
	actor, session := botchannel.Actor{UserID: principal.SubjectID}, botchannel.Session{UserID: principal.SubjectID}
	result, err := processLegacyAssistant(backend, t.Context(), actor, session, botchannel.Input{Text: "读取B", IdempotencyKey: "first-read"})
	if err != nil {
		t.Fatal(err)
	}
	*readable = false
	if err = backend.CanDeliver(t.Context(), actor, result.Session); !errors.Is(err, botchannel.ErrUnauthorized) {
		t.Fatalf("ACL change=%v", err)
	}
	runtime.run = func(_ context.Context, r agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
		if len(r.History) > 0 {
			t.Fatalf("revoked history entered model: %#v", r.History)
		}
		return agentruntime.RuntimeResult{Text: "新问题"}, nil
	}
	if _, err = processLegacyAssistant(backend, t.Context(), actor, result.Session, botchannel.Input{Text: "新问题", IdempotencyKey: "next-read"}); err != nil {
		t.Fatal(err)
	}
}

// 再读得到空列表不能为旧材料“换证明”；必须丢弃旧模型上下文后重新生成只读报告。
func TestLegacyLarkAssistantRestartsReportAfterSameQueryACLChange(t *testing.T) {
	t.Parallel()
	backend, _, _, principal, workspace, runtime, readable := newCrossWorkspaceAssistant(t)
	phase := 0
	query := `{"operationId":"workspaceSettingsGet","query":{"workspaceId":"` + workspace + `"}}`
	runtime.run = func(ctx context.Context, r agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
		phase++
		invokeAssistantTool(t, ctx, r, 1, `{"operationId":"workspaceSettingsGet"}`)
		result := invokeAssistantTool(t, ctx, r, 2, query)
		if phase == 1 {
			if !strings.Contains(string(result), "B private content") {
				t.Fatal(string(result))
			}
			*readable = false
			tool := r.AdditionalTools[2]
			if _, err := tool.Execute(ctx, agentruntime.RuntimeToolCall{TurnID: r.TurnID, Name: platformInvokeTool, Arguments: json.RawMessage(query)}); err == nil {
				t.Fatal("changed result replaced old proof")
			}
			return agentruntime.RuntimeResult{Text: "B private content"}, nil
		}
		if len(r.History) != 0 || strings.Contains(r.UserMessage, "B private content") || !strings.Contains(r.SystemPrompt, "只读报告阶段") {
			t.Fatalf("stale source entered fresh model: %#v", r)
		}
		invokeAssistantTool(t, ctx, r, 1, `{"operationId":"personalInstructionsSave"}`)
		denied := invokeAssistantTool(t, ctx, r, 2, `{"operationId":"personalInstructionsSave","body":{"enabled":true,"text":"unexpected","expectedRevision":0}}`)
		if !strings.Contains(string(denied), "read-only") {
			t.Fatalf("report write accepted: %s", denied)
		}
		return agentruntime.RuntimeResult{Text: "当前可读结果为空。"}, nil
	}
	actor := botchannel.Actor{UserID: principal.SubjectID}
	result, err := processLegacyAssistant(backend, t.Context(), actor, botchannel.Session{UserID: principal.SubjectID}, botchannel.Input{Text: "读取B", IdempotencyKey: "changed-read"})
	if err != nil || phase != 2 || result.Text != "当前可读结果为空。" || strings.Contains(result.Text, "B private content") {
		t.Fatalf("result=%#v phase=%d err=%v", result, phase, err)
	}
	if err = backend.CanDeliver(t.Context(), actor, result.Session); err != nil {
		t.Fatal(err)
	}
}

// 模型通常先读修订号再写入；结果版本变化后应在干净上下文查询新状态，不重写也不丢失成功回执。
func TestLegacyLarkAssistantReadThenWriteProducesFreshReadOnlyReport(t *testing.T) {
	t.Parallel()
	identity, principal := newLarkBackendIdentity(t)
	runtime := &platformAssistantRuntimeFixture{}
	backend, bridge, mux := newIdentityAssistantBackend(t, identity, runtime)
	handler := bridge.Authenticator(&platformBridgeExternalAuth{}).Middleware(httpidentity.New(httpidentity.Config{PersonalInstructions: identity}))
	mux.Handle("POST /api/v1/account/ai-instructions-save", handler)
	mux.Handle("GET /api/v1/account/ai-instructions-get", handler)
	phase := 0
	runtime.run = func(ctx context.Context, r agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
		phase++
		invokeAssistantTool(t, ctx, r, 1, `{"operationId":"personalInstructionsGet"}`)
		read := invokeAssistantTool(t, ctx, r, 2, `{"operationId":"personalInstructionsGet"}`)
		if phase == 1 {
			invokeAssistantTool(t, ctx, r, 1, `{"operationId":"personalInstructionsSave"}`)
			requestAssistantConfirmation(t, ctx, r, `{"operationId":"personalInstructionsSave","body":{"enabled":true,"text":"新的指令","expectedRevision":0}}`)
			return agentruntime.RuntimeResult{Text: "旧模型回答不得直接发送"}, ctx.Err()
		}
		if len(r.History) != 0 || !strings.Contains(r.UserMessage, "commandId") || !strings.Contains(string(read), "新的指令") {
			t.Fatalf("fresh report=%#v read=%s", r, read)
		}
		return agentruntime.RuntimeResult{Text: "已保存并确认最新个人指令。"}, nil
	}
	result, err := processLegacyAssistant(backend, t.Context(), botchannel.Actor{UserID: principal.SubjectID}, botchannel.Session{UserID: principal.SubjectID}, botchannel.Input{Text: "更新个人指令", IdempotencyKey: "read-then-write"})
	if err != nil {
		t.Fatal(err)
	}
	if result.Session.PlatformAuthority == nil || len(result.Session.PlatformAuthority.Reads) != 1 {
		t.Fatal("pending confirmation lost read proof")
	}
	result = completeAssistantConfirmation(t, backend, botchannel.Actor{UserID: principal.SubjectID}, result)
	stored, readErr := identity.GetPersonalInstructions(t.Context(), principal)
	if err != nil || readErr != nil || phase != 2 || stored.Revision != 1 || result.Text != "已保存并确认最新个人指令。" {
		t.Fatalf("result=%#v stored=%#v phase=%d err=%v read=%v", result, stored, phase, err, readErr)
	}
}

func TestLegacyLarkAssistantSwitchingModeDoesNotReuseOldReadProof(t *testing.T) {
	t.Parallel()
	backend, _, _, principal, _, _, readable := newCrossWorkspaceAssistant(t)
	actor := botchannel.Actor{UserID: principal.SubjectID}
	result, err := processLegacyAssistant(backend, t.Context(), actor, botchannel.Session{UserID: principal.SubjectID}, botchannel.Input{Text: "读取B", IdempotencyKey: "read-before-switch"})
	if err != nil {
		t.Fatal(err)
	}
	*readable = false
	for _, command := range []string{"assistant", "clear", "workspace"} {
		input := botchannel.Input{Command: command}
		if command == "workspace" {
			input.Args = []string{principal.WorkspaceIDs[0]}
		}
		changed, err := processLegacyAssistant(backend, t.Context(), actor, result.Session, input)
		if err != nil || changed.Session.PlatformAuthority != nil {
			t.Fatalf("command=%s result=%#v err=%v", command, changed, err)
		}
		if err = backend.CanDeliver(t.Context(), actor, changed.Session); err != nil {
			t.Fatalf("unrelated proof blocked %s: %v", command, err)
		}
	}
	legacy := result.Session
	legacy.Mode = larkModeFusionBot
	legacy.WorkspaceID = principal.WorkspaceIDs[0]
	if err = backend.CanDeliver(t.Context(), actor, legacy); err != nil {
		t.Fatalf("old proof blocked SkyBot: %v", err)
	}
}

func TestLegacyLarkAssistantStatusCannotRemoveHistoryAuthorization(t *testing.T) {
	t.Parallel()
	backend, _, _, principal, _, runtime, readable := newCrossWorkspaceAssistant(t)
	actor := botchannel.Actor{UserID: principal.SubjectID}
	old, err := processLegacyAssistant(backend, t.Context(), actor, botchannel.Session{UserID: principal.SubjectID}, botchannel.Input{Text: "读取B", IdempotencyKey: "guarded-history"})
	if err != nil {
		t.Fatal(err)
	}
	*readable = false
	metadata, err := processLegacyAssistant(backend, t.Context(), actor, old.Session, botchannel.Input{Command: "status"})
	if err != nil || metadata.Session.PlatformAuthority == nil || len(metadata.Session.History) == 0 {
		t.Fatalf("status removed stored history guard: %#v %v", metadata, err)
	}
	runtime.run = func(_ context.Context, r agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
		if len(r.History) > 0 {
			t.Fatalf("status bypassed history authorization: %#v", r.History)
		}
		return agentruntime.RuntimeResult{Text: "新回答"}, nil
	}
	if _, err = processLegacyAssistant(backend, t.Context(), actor, metadata.Session, botchannel.Input{Text: "继续", IdempotencyKey: "after-metadata"}); err != nil {
		t.Fatal(err)
	}
}
