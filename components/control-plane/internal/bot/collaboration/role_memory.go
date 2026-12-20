package collaboration

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/google/uuid"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	rolememory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/role"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/managedrole"
)

const (
	memoryIntentVersion = 1
	// MemoryPolicyOwnerPrivate 是本批唯一的受众策略：记忆只属于 owner 本人的私聊/会话。
	// 群共享受众需要由持久 route 派生，尚无权威，因此显式拒绝而不是推断为 user。
	MemoryPolicyOwnerPrivate = "owner_private"
	// MemoryStatusNotCollected 表示本次结果没有进入任何记忆沉淀；沉淀（C2）尚未接通。
	MemoryStatusNotCollected = "not_collected"
)

// RoleMemoryStore 是 rolememory.Store 被 collaboration 消费的窄面。
type RoleMemoryStore interface {
	Freeze(context.Context, identity.Principal, string, rolememory.Frame) (rolememory.Snapshot, error)
	Replay(context.Context, identity.Principal, string, rolememory.Frame) (rolememory.Snapshot, error)
	Discard(context.Context, string) error
}

// ConversationScope 是服务端从 conversation 权威解析出的真实作用域。
// ProjectID 为空只表示权威明确确认该 conversation 没有项目；解析失败必须返回错误。
type ConversationScope struct {
	OwnerUserID    string
	WorkspaceID    string
	ConversationID string
	ProjectID      string
	// Audience 是权威对该 conversation 输出受众的证明。只有 ConversationAudienceOwnerPrivate
	// 才能得到 owner 私有记忆；群、渠道或未知受众必须失败关闭，不能默认成个人记忆。
	Audience   ConversationAudience
	AudienceID string
}

type ConversationAudience string

const (
	ConversationAudienceOwnerPrivate ConversationAudience = "owner_private"
	ConversationAudienceShared       ConversationAudience = "audience_shared"
)

type ConversationScopeResolver interface {
	ResolveConversationScope(ctx context.Context, principal identity.Principal, workspaceID, conversationID string) (ConversationScope, error)
}

type MemoryPhase string

const (
	// MemoryPhaseIntent：Frame 已随 Working 一起持久化，Start 从未发出。
	MemoryPhaseIntent MemoryPhase = "intent"
	// MemoryPhaseFrozen：回执已发布并记录摘要，Start 可能已经发出。
	MemoryPhaseFrozen MemoryPhase = "frozen"
)

// MemoryIntent 复用 Session 的 Working 意图，不新增队列。它只含 Frame 与摘要。
type MemoryIntent struct {
	Version        int              `json:"version"`
	Phase          MemoryPhase      `json:"phase"`
	Frame          rolememory.Frame `json:"frame"`
	BindingDigest  string           `json:"bindingDigest,omitempty"`
	SnapshotDigest string           `json:"snapshotDigest,omitempty"`
	TextDigest     string           `json:"textDigest,omitempty"`
}

// FrozenMemory 是交给执行边界的有界冻结上下文。Text 只用于本次 Start 请求，不写入 Session。
type FrozenMemory struct {
	Policy         string
	Frame          rolememory.Frame
	BindingDigest  string
	SnapshotDigest string
	TextDigest     string
	Text           string
}

// memoryScopeError 报告 conversation 权威没有给出完整执行 scope。它按不可用处理，
// 但保留缺失字段名（不含内容）供日志与测试核对影响范围。
type memoryScopeError struct{ missing []string }

func (e memoryScopeError) Error() string {
	return "Role Agent memory scope is incomplete: " + strings.Join(e.missing, ",")
}
func (e memoryScopeError) Is(target error) bool { return target == ErrMemoryUnavailable }

type sessionHintKey struct{}

// withSessionHint 只是查找线索，授权端口必须回到仓储核对，不能信任它。
func withSessionHint(ctx context.Context, sessionID string) context.Context {
	return context.WithValue(ctx, sessionHintKey{}, sessionID)
}

func sessionHint(ctx context.Context) string {
	value, _ := ctx.Value(sessionHintKey{}).(string)
	return value
}

// usesRoleMemory：Fusion managed 角色（非临时）使用 owner 私有记忆。A2A 保持既有行为，
// 临时角色不读写长期记忆。
func usesRoleMemory(lock AgentLock) bool {
	return lock.IdentitySource != "temporary" && lock.IdentitySource != "employee"
}

func (s *Service) roleMemoryConfigured() bool {
	return s.roleMemory != nil && s.conversationScopes != nil
}

// deriveMemoryFrame 只使用服务端已持久化/已解析的事实：Session、AgentLock 与 conversation 权威。
func (s *Service) deriveMemoryFrame(ctx context.Context, principal identity.Principal, session Session) (rolememory.Frame, error) {
	if !s.roleMemoryConfigured() {
		return rolememory.Frame{Query: session.LastInstruction}, ErrMemoryUnavailable
	}
	scope, err := s.conversationScopes.ResolveConversationScope(ctx, principal, session.WorkspaceID, session.ConversationID)
	if err != nil {
		if errors.Is(err, ErrForbidden) || errors.Is(err, ErrNotFound) {
			return rolememory.Frame{Query: session.LastInstruction}, err
		}
		return rolememory.Frame{Query: session.LastInstruction}, fmt.Errorf("%w: resolve conversation scope: %w", ErrMemoryUnavailable, err)
	}
	if scope.OwnerUserID != principal.SubjectID || scope.OwnerUserID != session.UserID || scope.WorkspaceID != session.WorkspaceID || scope.ConversationID != session.ConversationID {
		return rolememory.Frame{Query: session.LastInstruction}, ErrForbidden
	}
	if scope.Audience != ConversationAudienceOwnerPrivate && (scope.Audience != ConversationAudienceShared || scope.AudienceID == "") {
		slog.Warn("Role Agent memory audience is not owner private", "sessionId", session.ID, "audience", string(scope.Audience))
		return rolememory.Frame{Query: session.LastInstruction}, ErrForbidden
	}
	var missing []string
	for name, value := range map[string]string{
		"ownerId": scope.OwnerUserID, "agentId": session.Agent.AssetID, "releaseId": session.Agent.ReleaseID,
		"releaseDigest": session.Agent.ReleaseDigest, "workspaceId": session.WorkspaceID,
	} {
		if strings.TrimSpace(value) == "" {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		slog.Warn("Role Agent memory scope is incomplete", "sessionId", session.ID, "missing", missing)
		return rolememory.Frame{Query: session.LastInstruction}, memoryScopeError{missing: missing}
	}
	audience := rolememory.Audience{Kind: rolememory.AudienceUser, ID: scope.OwnerUserID}
	if scope.Audience == ConversationAudienceShared {
		audience = rolememory.Audience{Kind: rolememory.AudienceGroup, ID: scope.AudienceID}
	}
	return rolememory.Frame{Query: session.LastInstruction,
		OwnerID: scope.OwnerUserID, AgentID: session.Agent.AssetID,
		Release:     rolememory.ReleaseRef{ReleaseID: session.Agent.ReleaseID, ReleaseDigest: session.Agent.ReleaseDigest},
		Audience:    audience,
		WorkspaceID: session.WorkspaceID, ProjectID: scope.ProjectID,
	}, nil
}

func frozenMemory(frame rolememory.Frame, snapshot rolememory.Snapshot) FrozenMemory {
	sum := sha256.Sum256([]byte(snapshot.Text))
	policy := MemoryPolicyOwnerPrivate
	if frame.Audience.Kind == rolememory.AudienceGroup {
		policy = "audience_shared"
	}
	return FrozenMemory{Policy: policy, Frame: frame, BindingDigest: snapshot.BindingDigest, SnapshotDigest: snapshot.Digest, TextDigest: hex.EncodeToString(sum[:]), Text: snapshot.Text}
}

func (m FrozenMemory) matches(intent *MemoryIntent) bool {
	return intent != nil && intent.BindingDigest == m.BindingDigest && intent.SnapshotDigest == m.SnapshotDigest && intent.TextDigest == m.TextDigest
}

func validMemoryIntent(intent *MemoryIntent, principal identity.Principal, session Session) bool {
	return intent != nil && intent.Version == memoryIntentVersion &&
		intent.Frame.OwnerID == principal.SubjectID && intent.Frame.OwnerID == session.UserID &&
		intent.Frame.AgentID == session.Agent.AssetID && intent.Frame.WorkspaceID == session.WorkspaceID &&
		intent.Frame.Release.ReleaseID == session.Agent.ReleaseID && intent.Frame.Release.ReleaseDigest == session.Agent.ReleaseDigest
}

// prepareRoleMemory 让一个 Working 的 managed 会话取得本次 invocation 的冻结上下文。
//
// 顺序：Working+intent 已持久（授权端口据此核对执行归属）→ Freeze/Replay → intent→frozen CAS → Start。
//   - intent 阶段 Start 从未发出，确定性拒绝可以安全终结；依赖故障保留 intent 以便重试。
//   - frozen 阶段 Start 可能已发出，只 Replay，绝不重新冻结、也不因拒绝而伪造终态。
//   - 没有 MemoryIntent 的 Working 会话是升级前遗留：不读旧记忆、不重新冻结，返回 nil，
//     由 Runner 只接受它已有回执的旧格式请求。
func (s *Service) prepareRoleMemory(ctx context.Context, principal identity.Principal, session Session, turnID string) (Session, *FrozenMemory, error) {
	if !s.roleMemoryConfigured() {
		return session, nil, ErrMemoryUnavailable
	}
	intent := session.MemoryIntent
	if intent == nil {
		return session, nil, nil
	}
	if !validMemoryIntent(intent, principal, session) {
		slog.Warn("Role Agent memory intent does not match its session", "sessionId", session.ID)
		return session, nil, ErrMemoryUnavailable
	}
	hinted := withSessionHint(ctx, session.ID)
	switch intent.Phase {
	case MemoryPhaseIntent:
		snapshot, err := s.roleMemory.Freeze(hinted, principal, session.LastInvocationID, intent.Frame)
		if err != nil {
			return session, nil, s.memoryFreezeFailure(ctx, principal, session, turnID, err)
		}
		frozen := frozenMemory(intent.Frame, snapshot)
		next := cloneSession(session)
		next.Revision, next.UpdatedAt = session.Revision+1, s.now().UTC()
		next.MemoryIntent = &MemoryIntent{Version: memoryIntentVersion, Phase: MemoryPhaseFrozen, Frame: intent.Frame, BindingDigest: frozen.BindingDigest, SnapshotDigest: frozen.SnapshotDigest, TextDigest: frozen.TextDigest}
		data, _ := json.Marshal(map[string]string{"status": "working", "memoryPhase": string(MemoryPhaseFrozen), "memoryDigest": frozen.SnapshotDigest})
		event := Event{ID: uuid.NewString(), ConversationID: next.ConversationID, SessionID: next.ID, TurnID: turnID, Type: EventInvocationProgress, ActorUserID: principal.SubjectID, Data: data, OccurredAt: next.UpdatedAt}
		updated, err := s.repository.UpdateSession(ctx, next, session.Revision, event)
		if err != nil {
			// CAS 竞争失败：不执行；回执已发布，重试会收敛到同一回执。
			return session, nil, err
		}
		return updated, &frozen, nil
	case MemoryPhaseFrozen:
		snapshot, err := s.roleMemory.Replay(hinted, principal, session.LastInvocationID, intent.Frame)
		if err != nil {
			if errors.Is(err, rolememory.ErrForbidden) {
				return session, nil, ErrForbidden
			}
			return session, nil, fmt.Errorf("%w: replay frozen memory: %w", ErrMemoryUnavailable, err)
		}
		frozen := frozenMemory(intent.Frame, snapshot)
		if !frozen.matches(intent) {
			slog.Warn("Role Agent frozen memory digest changed", "sessionId", session.ID)
			return session, nil, ErrMemoryUnavailable
		}
		return session, &frozen, nil
	default:
		return session, nil, ErrMemoryUnavailable
	}
}

func (s *Service) memoryFreezeFailure(ctx context.Context, principal identity.Principal, session Session, turnID string, cause error) error {
	code := ""
	switch {
	case errors.Is(cause, rolememory.ErrForbidden):
		code = "role_memory_forbidden"
	case errors.Is(cause, rolememory.ErrConflict), errors.Is(cause, rolememory.ErrClosed):
		code = "role_memory_conflict"
	case errors.Is(cause, rolememory.ErrTooLarge):
		code = "role_memory_too_large"
	case errors.Is(cause, rolememory.ErrInvalid):
		code = "role_memory_scope_invalid"
	}
	if code == "" {
		// 依赖故障或取消：intent 阶段 Start 从未发出，保留意图供重试，不换 scope、不换条目。
		return fmt.Errorf("%w: freeze memory: %w", ErrMemoryUnavailable, cause)
	}
	return s.failInvocation(ctx, principal, session, turnID, session.LastInvocationID, code, ErrMemoryUnavailable)
}

// RoleOutputAuthorizer 决定 owner 当前能否读取 managed 会话中的私有记忆结果。
// 返回 nil 有效；rolememory.ErrForbidden/ErrForbidden 明确撤权；其他错误是未知（依赖故障）。
type RoleOutputAuthorizer interface {
	AuthorizeRoleOutput(context.Context, identity.Principal, Session) error
}

// memoryAccess 是私有记忆授权的三态：有效、明确撤权、未知。未知绝不等同有效，
// 也不等同撤权（不取消运行、不终结会话），只是不释放任何私有输出并允许稍后重试。
type memoryAccess int

const (
	memoryAccessValid memoryAccess = iota
	memoryAccessRevoked
	memoryAccessUnknown
)

func classifyMemoryAccess(err error) memoryAccess {
	switch {
	case err == nil:
		return memoryAccessValid
	case errors.Is(err, rolememory.ErrForbidden), errors.Is(err, ErrForbidden):
		return memoryAccessRevoked
	default:
		return memoryAccessUnknown
	}
}

// roleMemoryAccess 用于仍在运行的 frozen 调用：通过冻结回执重放核对当前授权。
// 损坏或缺失的 intent、未配置端口都按未知处理（失败关闭）。
func (s *Service) roleMemoryAccess(ctx context.Context, principal identity.Principal, session Session) memoryAccess {
	intent := session.MemoryIntent
	if intent == nil || intent.Phase != MemoryPhaseFrozen || !s.roleMemoryConfigured() || !validMemoryIntent(intent, principal, session) {
		return memoryAccessUnknown
	}
	_, err := s.roleMemory.Replay(withSessionHint(ctx, session.ID), principal, session.LastInvocationID, intent.Frame)
	return classifyMemoryAccess(err)
}

// authorizeRoleOutput 在向调用方释放任何由私有记忆上下文产生的结果前执行，包括已终态的缓存结果。
// 终态回执可能已清理，所以优先用不依赖回执的 RoleOutput 授权；未配置时才退化为冻结回执重放，
// 回执不存在同样是未知，失败关闭。升级前遗留（无 MemoryIntent）与 A2A/临时角色不涉及私有记忆。
func (s *Service) authorizeRoleOutput(ctx context.Context, principal identity.Principal, session Session) error {
	if session.MemoryIntent == nil || (strings.TrimSpace(session.LastOutput) == "" && len(session.LastContent) == 0) {
		return nil
	}
	var err error
	if s.roleOutput != nil {
		err = s.roleOutput.AuthorizeRoleOutput(ctx, principal, session)
	} else if !s.roleMemoryConfigured() || !validMemoryIntent(session.MemoryIntent, principal, session) {
		err = ErrMemoryUnavailable
	} else {
		_, err = s.roleMemory.Replay(withSessionHint(ctx, session.ID), principal, session.LastInvocationID, session.MemoryIntent.Frame)
	}
	switch classifyMemoryAccess(err) {
	case memoryAccessValid:
		return nil
	case memoryAccessRevoked:
		return ErrForbidden
	default:
		return ErrMemoryUnavailable
	}
}

// originalExecutionID 返回 Working 会话原执行的确定性目标。Start 响应丢失时 ExecutionID 尚未持久，
// 但 Runner 与 CP 使用同一 managedrole.ExecutionID(invocationID)，因此只读核对/取消永远指向原执行，
// 绝不会经由 Start 创建新执行。role-memory 会话仍处于 intent 阶段说明 Start 从未发出，没有原执行可核对。
func originalExecutionID(session Session) string {
	if id := strings.TrimSpace(session.ExecutionID); id != "" {
		return id
	}
	if session.Agent.ExecutionKind != assetlibrary.AgentExecutionManagedRole || session.LastInvocationID == "" {
		return ""
	}
	if usesRoleMemory(session.Agent) && (session.MemoryIntent == nil || session.MemoryIntent.Phase != MemoryPhaseFrozen) {
		return ""
	}
	return managedrole.ExecutionID(session.LastInvocationID)
}

const revokedFailureCode = "role_memory_revoked"

// reconcileRevoked 处理调用方已被撤权（或会话前置授权已失效）的 Working managed 调用：
//   - 只对原执行回执（固定 ExecutionID 与原 ExecutionBinding）做取消请求与只读核对，永不 Start、不迁移；
//   - 取消被受理不是终态；只有原回执报告 completed 或 failed 才把会话记为终态（不保存远端输出）；
//   - 无法核对（不支持、依赖故障、未找到）保持 Working，不伪造终态；
//   - 永远向调用方返回 ErrForbidden，且不暴露任何远端输出。
func (s *Service) reconcileRevoked(ctx context.Context, principal identity.Principal, session Session) error {
	target := originalExecutionID(session)
	reconciler, ok := s.invoker.(ExecutionReconciler)
	if target == "" || !ok {
		return ErrForbidden
	}
	input := InvokeInput{ExecutionBinding: cloneExecutionBinding(session.ExecutionBinding), ExecutionTarget: cloneExecutionTarget(session.ExecutionTarget), ConversationID: session.ConversationID, SessionID: session.ID, TurnID: session.LastInvocationTurnID, InvocationID: session.LastInvocationID, ExecutionID: target}
	state, err := reconciler.Reconcile(ctx, principal, cloneAgentLock(session.Agent), input)
	if err != nil {
		slog.Warn("reconcile revoked Role Agent execution", "sessionId", session.ID, "error", err)
		return ErrForbidden
	}
	if state == ReconcileTerminal {
		closed := cloneSession(session)
		closed.ExecutionID = target
		if failErr := s.failInvocation(ctx, principal, closed, session.LastInvocationTurnID, session.LastInvocationID, revokedFailureCode, ErrForbidden); failErr != nil && !errors.Is(failErr, ErrInvocationFailed) {
			slog.Warn("record revoked Role Agent execution terminal", "sessionId", session.ID, "error", failErr)
		}
	}
	return ErrForbidden
}

// provenTerminal 只承认可靠的持久终态证据：
//   - ready：完成回执来自原执行（Runner 或 CP 只在执行回执 completed 时写入 ready，且必有执行 ID）；
//   - failed 且失败码属于冻结阶段的确定性拒绝（Start 从未发出），或撤权后由原执行回执确认终止（role_memory_revoked）。
//
// 其余都不是证据：working 与 input_required（可继续 Leave 或开始新 invocation）、left、
// 被后续 invocation 取代、取消请求被受理、以及 poll 依赖故障导致的 failed（远端未必已停止）。
// 这些回执宁可保留，也不能凭 UI 状态切换销毁原调用的冻结上下文。
func provenTerminal(session Session) bool {
	if session.MemoryIntent == nil || session.LastInvocationID == "" {
		return false
	}
	switch session.Status {
	case SessionReady:
		return session.ExecutionID != ""
	case SessionFailed:
		return strings.HasPrefix(session.LastFailureCode, "role_memory_")
	default:
		return false
	}
}

// discardRoleMemory 只在会话已持久证明终态之后调用；
// rolememory 会再经授权端口向仓储核对，这里的失败只记录，不改变业务结果。
func (s *Service) discardRoleMemory(ctx context.Context, session Session, invocationID string) {
	if s.roleMemory == nil || invocationID == "" || session.LastInvocationID != invocationID || !provenTerminal(session) {
		return
	}
	if err := s.roleMemory.Discard(withSessionHint(ctx, session.ID), invocationID); err != nil {
		slog.Warn("discard Role Agent memory receipt", "sessionId", session.ID, "invocationId", invocationID, "error", err)
	}
}
