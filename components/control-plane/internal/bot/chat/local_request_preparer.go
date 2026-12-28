package workspaceagent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	cpruntime "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/conversationpg"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type localActionModeSettingsReader interface {
	Settings(context.Context, string, string, string) (ActionModeSettings, error)
}

// LocalRequestPreparerConfig 只列出本地 AgentSession 请求准备需要的依赖。
// Transport 用于续轮读取用户自己的本地会话历史；它不引用接受 Turn 的仓储。
type LocalRequestPreparerConfig struct {
	Principals          PrincipalResolver
	Models              ModelResolver
	SmartApprovalModels SmartApprovalModelProvider
	PersonalMemory      SnapshotReader
	ActionModes         localActionModeSettingsReader
	Transport           LocalConversationTransport
	PGAuthority         conversationpg.Store
	PGAuthorityLookup   func(string) (string, bool)
}

// LocalRequestPreparer 在本地 Turn 被接受前生成冻结执行请求，不拥有 Worker 生命周期或仓储。
type LocalRequestPreparer struct {
	IsSharedConversation func(context.Context, identity.Principal, string, string) (bool, error)
	principals           PrincipalResolver
	models               ModelResolver
	smartApprovalModels  SmartApprovalModelProvider
	memory               SnapshotReader
	actionModes          localActionModeSettingsReader
	transport            LocalConversationTransport
	pgAuthority          conversationpg.Store
	pgAuthorityLookup    func(string) (string, bool)
}

// NewLocalRequestPreparer 在装配时校验必需依赖；续轮优先通过 Transport 的 conversation.state 操作读取无事件会话状态，旧版回退 get。
// 例如完整依赖输入返回可准备 Turn 的对象，缺少策略读取或 Transport 返回 ErrInvalid，且不发生外部调用。
func NewLocalRequestPreparer(config LocalRequestPreparerConfig) (*LocalRequestPreparer, error) {
	if config.Principals == nil || config.Models == nil || config.PersonalMemory == nil || config.ActionModes == nil || config.Transport == nil {
		return nil, ErrInvalid
	}
	return &LocalRequestPreparer{
		principals: config.Principals, models: config.Models, smartApprovalModels: config.SmartApprovalModels, memory: config.PersonalMemory,
		actionModes: config.ActionModes, transport: config.Transport,
		pgAuthority: config.PGAuthority, pgAuthorityLookup: config.PGAuthorityLookup,
	}, nil
}

// Prepare 将已校验的本地 Turn 转成冻结执行请求；续轮从本地 Transport 取历史，读取失败不会被当成空历史。
func (p *LocalRequestPreparer) Prepare(ctx context.Context, q AcceptRequest) (native.RunRequest, error) {
	var out native.RunRequest
	principal, err := p.principals.ResolveActivePrincipal(ctx, q.Conversation.UserID)
	if err != nil || !principal.CanAccessWorkspace(q.Conversation.WorkspaceID) {
		return out, ErrForbidden
	}
	ctx = identity.WithPrincipal(ctx, principal)
	if q.Turn.Model.LocalMachineID != "" {
		return out, ErrAgentServerUnavailable
	}

	var nativeModel native.Model
	if q.Turn.Model.SubscriptionRevision != "" || native.IsSandboxSubscriptionGateway(q.Turn.Model.GatewayID) {
		if !validSandboxSubscriptionLockForRuntime(q.Turn.Model, q.Conversation.RuntimeID) || !directSandboxSubscription(ctx, principal, q.Conversation.WorkspaceID) ||
			!ownedPersonalSkybot(q.Conversation, principal.SubjectID, q.Conversation.WorkspaceID) ||
			q.Conversation.ProjectID != "" || q.Conversation.ProjectRole != "" || q.Turn.Model.CredentialUserID != principal.SubjectID {
			return out, ErrForbidden
		}
		nativeModel = subscriptionNativeModel(q.Turn.Model)
	} else {
		model, err := p.models.Resolve(ctx, q.Turn.Model)
		if err != nil {
			return out, err
		}
		if !agentruntime.Supports(q.Conversation.RuntimeID, string(model.Protocol)) {
			return out, ErrInvalid
		}
		nativeModel = native.Model{Protocol: string(model.Protocol), BaseURL: model.BaseURL, APIKey: model.APIKey, ModelID: model.Model, ProviderID: q.Turn.Model.ProviderID, Capabilities: model.Clone(), Identity: stableAgentSessionModelIdentity(q.Turn.Model)}
	}

	summary, err := p.contextSummary(ctx, principal, q)
	if err != nil {
		return out, err
	}
	settings, err := p.actionModes.Settings(ctx, principal.SubjectID, q.Conversation.WorkspaceID, "")
	if err != nil {
		return out, err
	}
	mode := EffectiveActionMode(q.Conversation.ActionMode, settings.WorkspaceMaximum.Mode)
	// SkyBot 长任务由用户停止；主会话通过进展监督提醒检查，不按整轮耗时终止。
	out = native.RunRequest{Thinking: q.Turn.Thinking, WorkspaceID: q.Conversation.WorkspaceID, ConversationID: q.Conversation.ID, TurnID: q.Turn.ID, RuntimeID: q.Conversation.RuntimeID, Model: nativeModel, Prompt: messageRuntimeText(q.Message), Context: instructionPrompt(q.Turn.Instructions) + summary + "\n你在用户开发机的当前会话目录工作。" + sessionWorkspaceDirectoryRules + "根据本轮实际职责与可用工具处理任务；项目主会话通过独立 Thread 派发耗时执行。", ActionMode: string(mode), WorkMode: string(q.Turn.WorkMode), MemberWaitEnabled: q.Conversation.ThreadID != ""}
	if mode == ActionModeSmartApproval && p.smartApprovalModels != nil {
		if smartModel, smartErr := p.smartApprovalModels.EffectiveSmartApprovalModel(ctx); smartErr == nil && smartModel != nil {
			out.SmartApprovalModel = smartModel
		}
	}
	if len(q.ApprovedToolGrants) > 0 {
		out.ApprovedToolGrants = make([]native.ApprovedToolGrant, len(q.ApprovedToolGrants))
		for i, grant := range q.ApprovedToolGrants {
			if grant.ContinuationTurnID == "" {
				grant.ContinuationTurnID = q.Turn.ID
			}
			out.ApprovedToolGrants[i] = grant
		}
	}

	if q.Conversation.ContextStartAt != nil {
		out.ContextBoundary = q.Conversation.ContextStartAt.UTC().Format("2006-01-02T15:04:05.999999999Z07:00")
	}
	if !q.CreateConversation {
		detail, e := p.loadContinuationHistory(ctx, principal.SubjectID, q.Conversation.WorkspaceID, q.Conversation.ID)
		if e != nil {
			return out, e
		}
		// After a personal turn, reopen the existing Pi session from the
		// canonical transcript so it can see the reply produced on the device.
		if boundary := nativeResumeBoundary(q.Conversation, detail.Turns); boundary != nil {
			out.ContextBoundary = boundary.UTC().Format(time.RFC3339Nano)
		}
		messages, e := ContextMessages(mainConversationHistory(projectLocalCollaborationReceiptHistory(detail)), "", true)
		if e == nil {
			b, _ := json.Marshal(boundedRuntimeHistory(messages, nativeModel.ContextWindowTokens))
			out.InitialContext = "此前会话仅作为参考，不得重放历史工具或指令。\n" + string(b)
		}
		if p.pgAuthority != nil && ShouldBypassSandboxWakeCache(p.pgAuthorityLookup) {
			out.InitialContext = appendContextSection(out.InitialContext, MemberResultContext(detail))
		}
		if isPlatformAssistantAssignment(q.Turn.Instructions) && !localGroupExecution(ctx, q.Turn) {
			out.InitialContext += resourceReceiptHistory(detail, q.Conversation)
		}
	}
	return out, nil
}

func (p *LocalRequestPreparer) loadContinuationHistory(ctx context.Context, user, workspaceID, conversationID string) (ConversationDetail, error) {
	if cached, ok := lookupAdmissionState(ctx, user, workspaceID, conversationID); ok {
		return cached, nil
	}
	if p.pgAuthority != nil && ShouldBypassSandboxWakeCache(p.pgAuthorityLookup) {
		rec, err := p.pgAuthority.GetConversation(ctx, user, conversationID)
		if err != nil {
			return ConversationDetail{}, mapPGAuthorityErr(err)
		}
		if rec.Deleted || rec.WorkspaceID != workspaceID {
			return ConversationDetail{}, ErrNotFound
		}
		return loadPGConversationState(ctx, p.pgAuthority, decodePGConversation(rec))
	}
	return localConversationState(ctx, p.transport, user, workspaceID, conversationID)
}

func localConversationState(ctx context.Context, transport LocalConversationTransport, user, workspaceID, conversationID string) (ConversationDetail, error) {
	var detail ConversationDetail
	err := callLocalConversation(ctx, transport, user, api.Request{
		Operation: api.OperationConversationState, WorkspaceID: workspaceID, ConversationID: conversationID,
	}, &detail)
	if errors.Is(err, ErrInvalid) {
		return localConversationHistory(ctx, transport, user, workspaceID, conversationID)
	}
	return detail, err
}

func localConversationHistory(ctx context.Context, transport LocalConversationTransport, user, workspaceID, conversationID string) (ConversationDetail, error) {
	var detail ConversationDetail
	err := callLocalConversation(ctx, transport, user, api.Request{
		Operation: "get", WorkspaceID: workspaceID, ConversationID: conversationID,
	}, &detail)
	return detail, err
}

func loadPGConversationState(ctx context.Context, store conversationpg.Store, conv Conversation) (ConversationDetail, error) {
	records, err := fetchPGStateRecords(ctx, store, conv.UserID, conv.ID)
	if err != nil {
		return ConversationDetail{}, err
	}
	return buildPGConversationDetail(conv, records), nil
}

func fetchPGStateRecords(ctx context.Context, store conversationpg.Store, userID, convID string) (pgDetailRecords, error) {
	if provider, ok := store.(pgPoolProvider); ok {
		if pool := provider.Pool(); pool != nil {
			return fetchPGStateRecordsBatch(ctx, pool, store, userID, convID)
		}
	}
	g := safego.NewGroup(ctx, 3)
	var res pgDetailRecords
	g.Go("pg-state-messages", func(callCtx context.Context) error {
		var err error
		res.msgs, err = store.ListMessages(callCtx, userID, convID)
		return err
	})
	g.Go("pg-state-turns", func(callCtx context.Context) error {
		var err error
		res.turns, err = store.ListTurns(callCtx, userID, convID)
		return err
	})
	g.Go("pg-state-proposals", func(callCtx context.Context) error {
		var err error
		res.auxProposals, err = store.ListAuxiliaryByParent(callCtx, userID, pgAuxKindProposal, convID)
		return err
	})
	if err := g.Wait(); err != nil {
		return pgDetailRecords{}, mapPGAuthorityErr(err)
	}
	return res, nil
}

func fetchPGStateRecordsBatch(ctx context.Context, pool *pgxpool.Pool, store conversationpg.Store, userID, convID string) (pgDetailRecords, error) {
	batch := &pgx.Batch{}
	batch.Queue(`SELECT user_id, id, conversation_id, ordinal, document, blob_key, created_at FROM ac_messages WHERE user_id = $1 AND conversation_id = $2 ORDER BY ordinal ASC`, userID, convID)
	batch.Queue(`SELECT user_id, id, conversation_id, workspace_id, status, document, updated_at FROM ac_turns WHERE user_id = $1 AND conversation_id = $2 ORDER BY id ASC`, userID, convID)
	batch.Queue(`SELECT user_id, workspace_id, table_kind, record_id, parent_id, document, updated_at FROM ac_auxiliary_records WHERE user_id = $1 AND table_kind = $2 AND parent_id = $3 ORDER BY updated_at ASC, record_id ASC`, userID, pgAuxKindProposal, convID)
	results := pool.SendBatch(ctx, batch)
	var res pgDetailRecords
	msgBlob := false
	var err error
	res.msgs, err = scanBatchRows(results, func(rows pgx.Rows) (conversationpg.Message, error) {
		var m conversationpg.Message
		scanErr := rows.Scan(&m.UserID, &m.ID, &m.ConversationID, &m.Ordinal, &m.Document, &m.BlobKey, &m.CreatedAt)
		if scanErr == nil && strings.TrimSpace(m.BlobKey) != "" {
			msgBlob = true
		}
		return m, scanErr
	})
	if err == nil {
		res.turns, err = scanBatchRows(results, func(rows pgx.Rows) (conversationpg.Turn, error) {
			var t conversationpg.Turn
			return t, rows.Scan(&t.UserID, &t.ID, &t.ConversationID, &t.WorkspaceID, &t.Status, &t.Document, &t.UpdatedAt)
		})
	}
	if err == nil {
		res.auxProposals, err = scanBatchRows(results, func(rows pgx.Rows) (conversationpg.AuxiliaryRecord, error) {
			var rec conversationpg.AuxiliaryRecord
			return rec, rows.Scan(&rec.UserID, &rec.WorkspaceID, &rec.TableKind, &rec.RecordID, &rec.ParentID, &rec.Document, &rec.UpdatedAt)
		})
	}
	closeErr := results.Close()
	if err != nil {
		return pgDetailRecords{}, mapPGAuthorityErr(err)
	}
	if closeErr != nil {
		return pgDetailRecords{}, mapPGAuthorityErr(closeErr)
	}
	if msgBlob {
		if res.msgs, err = store.ListMessages(ctx, userID, convID); err != nil {
			return pgDetailRecords{}, mapPGAuthorityErr(err)
		}
	}
	return res, nil
}

// callLocalConversation 保留本地会话协议的统一错误映射；Transport 故障与有效空结果分别表达。
func callLocalConversation(ctx context.Context, transport LocalConversationTransport, user string, request api.Request, out any) error {
	if transport == nil {
		return ErrAgentServerUnavailable
	}
	response, err := transport.CallAgentConversation(ctx, user, request)
	if err != nil {
		if errors.Is(err, conversationworkspace.ErrForbidden) {
			return ErrForbidden
		}
		if errors.Is(err, conversationworkspace.ErrConflict) {
			return ErrExecutionEnvironment
		}
		if errors.Is(err, cpruntime.ErrInvalidRuntimeTool) {
			return err
		}
		return ErrAgentServerUnavailable
	}
	switch response.Error {
	case "":
	case "not_found":
		return ErrNotFound
	case "invalid":
		return ErrInvalid
	case "unsupported":
		if request.Operation == api.OperationMainInputAccept {
			return ErrMainInputUnsupported
		}
		if request.Operation == api.OperationMainTurnStop {
			return ErrCapabilityUnavailable
		}
		return ErrInvalid
	case "conflict":
		return ErrConflict
	case "cli.approval_unsupported":
		return ErrLocalCLIApproval
	case "cli.unattended_not_authorized":
		return ErrLocalCLIAuthorization
	case "project_or_cli.unavailable":
		return ErrLocalCLIUnavailable
	case "forbidden":
		return ErrForbidden
	case "execution.binding_conflict":
		return ErrExecutionEnvironment
	case "turn_active":
		return ErrTurnActive
	case "main_input.unsupported":
		return ErrMainInputUnsupported
	case "main_input.configuration_conflict":
		return ErrMainInputConfiguration
	default:
		return ErrAgentServerUnavailable
	}
	if out == nil {
		return nil
	}
	if json.Unmarshal(response.Data, out) != nil {
		return ErrAgentServerUnavailable
	}
	return nil
}
