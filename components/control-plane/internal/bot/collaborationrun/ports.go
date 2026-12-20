package collaborationrun

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"reflect"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func isNilReflect(value any) bool {
	v := reflect.ValueOf(value)
	switch v.Kind() {
	case reflect.Ptr, reflect.Map, reflect.Slice, reflect.Func, reflect.Interface, reflect.Chan:
		return v.IsNil()
	}
	return false
}

func digestOf(parts ...string) string {
	h := sha256.New()
	for _, part := range parts {
		h.Write([]byte(part))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// AudienceDigest is the value TargetVerifier must report for a participant that
// belongs to the root's audience.
func AudienceDigest(audience Audience) string {
	return digestOf("audience", string(audience.Kind), audience.ID)
}

// RootProofRequest asks the RootAuthority to prove that the current request is a
// live human request. Only the caller identity and the source coordinates are
// given; everything else must come from the authority's own read.
type RootProofRequest struct {
	Source         SourceKind
	WorkspaceID    string
	ConversationID string
	TurnID         string
}

// IMEvidence is the cross-app message identity B provides for IM roots. It is
// validated strictly here; when it is not conclusive the authority must return
// ErrRootAuthorityUnavailable ("choose the primary Bot"), never a text-similarity
// merge.
type IMEvidence struct {
	ConnectionID      string
	ExternalChatID    string
	ExternalMessageID string
	SenderHumanID     string
	SenderVerified    bool
	// CrossAppMessageIdentity is true only when one message seen by several
	// Bots was matched by a real platform message identity.
	CrossAppMessageIdentity bool
	PrimaryBotSelected      bool
}

// GroupProof proves that a group audience is the verified chat of the source
// message and that the owner is a verified member.
type GroupProof struct {
	Verified       bool
	ExternalChatID string
	MemberVerified bool
}

// SharedGroupProof 证明来源是平台已准入的 GroupChat 快照，而非假造的 IM 渠道路由。
// 此内部结构仅由 RootAuthority 生成，正文不进入证明或 PG。
type SharedGroupProof struct {
	Verified       bool
	MemberVerified bool
	GroupChatID    string
	TopicID        string
	SnapshotID     string
	SnapshotDigest string
	CutoffSeq      int64
}

// RootProof is the authority's verdict. HumanRequest must be true only after
// the authority verified a current user-authored request whose caller, owner,
// conversation and source message are consistent.
type RootProof struct {
	Source         SourceKind
	HumanRequest   bool
	RootRequestKey string
	OwnerUserID    string
	OrganizationID string
	WorkspaceID    string
	ConversationID string
	TurnID         string
	MessageID      string
	CoordinatorID  string
	// FusionBotID 与 MainSessionID 只在受证会话就是本人固定 Fusion Bot 时填写。
	// 它们在 ProofDigest 之后写入，不改变旧证明摘要；contract=2 必须同时核对二者。
	FusionBotID      string
	MainSessionID    string
	Project          ProjectRef
	Audience         Audience
	ProofDigest      string
	ObservedAt       time.Time
	IM               *IMEvidence
	Group            *GroupProof
	SharedGroup      *SharedGroupProof `json:",omitempty"`
	FromContinuation bool
}

// RootAuthority proves a current human root request.
type RootAuthority interface {
	ProveRoot(ctx context.Context, principal identity.Principal, request RootProofRequest) (RootProof, error)
}

func (p RootProof) validate(principal identity.Principal, request RootProofRequest, now time.Time, maxAge time.Duration) error {
	if p.FromContinuation {
		return ErrRootFromContinuation
	}
	if !p.HumanRequest || principal.SubjectID == "" || p.OwnerUserID != principal.SubjectID {
		return ErrRootAuthorityRejected
	}
	if p.Source != request.Source || p.WorkspaceID != request.WorkspaceID || p.ConversationID != request.ConversationID || p.TurnID != request.TurnID {
		return ErrRootAuthorityRejected
	}
	for _, value := range []string{p.RootRequestKey, p.OrganizationID, p.WorkspaceID, p.ConversationID, p.TurnID, p.MessageID, p.CoordinatorID, p.ProofDigest, p.Project.ID, p.Audience.ID} {
		if !validID(value) {
			return ErrRootAuthorityRejected
		}
	}
	if p.Project.Authority != ProjectConversationWorkspace && p.Project.Authority != ProjectExecution {
		return ErrRootAuthorityRejected
	}
	if p.ObservedAt.IsZero() || p.ObservedAt.After(now.Add(time.Second)) || now.Sub(p.ObservedAt) > maxAge {
		return ErrRootAuthorityRejected
	}
	switch p.Audience.Kind {
	case AudienceDirect:
		if p.SharedGroup != nil {
			return ErrRootAuthorityRejected
		}
	case AudienceGroup:
		if shared := p.SharedGroup; shared != nil {
			if !shared.Verified || !shared.MemberVerified || p.Group != nil || p.IM != nil || (p.Source != SourceWebTurn && p.Source != SourceGroupInvocation) || shared.GroupChatID != p.Audience.ID || !validID(shared.GroupChatID) || !validID(shared.TopicID) || shared.SnapshotID != shared.SnapshotDigest || len(shared.SnapshotDigest) != 64 || shared.CutoffSeq < 1 {
				return ErrGroupProofRequired
			}
			if _, err := hex.DecodeString(shared.SnapshotDigest); err != nil {
				return ErrGroupProofRequired
			}
		} else if p.Group == nil || !p.Group.Verified || !p.Group.MemberVerified || !validID(p.Group.ExternalChatID) {
			return ErrGroupProofRequired
		}
	default:
		return ErrRootAuthorityRejected
	}
	switch p.Source {
	case SourceGroupInvocation:
		if p.SharedGroup == nil || p.IM != nil || p.Audience.Kind != AudienceGroup {
			return ErrGroupProofRequired
		}
	case SourceWebTurn:
		// 没有 IM 证据的 Web 回合仍只能是本人直达。已绑定会话的续聊可以带上
		// 服务器解析出的路由，但外部消息号必须为空，避免把 Web 回合伪装成 IM 消息。
		if p.IM == nil {
			if p.Audience.Kind != AudienceDirect && p.SharedGroup == nil {
				return ErrRootAuthorityRejected
			}
			break
		}
		im := p.IM
		if !im.SenderVerified || im.SenderHumanID != p.OwnerUserID || !validID(im.ConnectionID) || !validID(im.ExternalChatID) || im.ExternalMessageID != "" || im.PrimaryBotSelected || im.CrossAppMessageIdentity {
			return ErrRootAuthorityRejected
		}
		switch p.Audience.Kind {
		case AudienceDirect:
			if p.Audience.ID != p.OwnerUserID || p.Group != nil {
				return ErrRootAuthorityRejected
			}
		case AudienceGroup:
			if p.Group == nil || p.Group.ExternalChatID != im.ExternalChatID || p.Audience.ID == p.OwnerUserID || p.Audience.ID == p.ConversationID {
				return ErrRootAuthorityRejected
			}
		default:
			return ErrRootAuthorityRejected
		}
	case SourceIMMessage:
		im := p.IM
		if im == nil || !im.SenderVerified || im.SenderHumanID != p.OwnerUserID || !validID(im.ConnectionID) || !validID(im.ExternalChatID) || !validID(im.ExternalMessageID) {
			return ErrRootAuthorityRejected
		}
		if !im.CrossAppMessageIdentity && !im.PrimaryBotSelected {
			return ErrRootAuthorityUnavailable
		}
	default:
		return ErrRootAuthorityRejected
	}
	if strings.ContainsAny(p.RootRequestKey, "\n\r") {
		return ErrRootAuthorityRejected
	}
	return nil
}

// TargetVerifier returns the live facts of one candidate participant. It
// must read the real Release, Session, ownership, Project and execution
// machine authorities; it must not borrow shared knowledge Project grants.
type TargetVerifier interface {
	CurrentTarget(ctx context.Context, principal identity.Principal, scope TargetScope, sessionID string) (Participant, error)
}

type TargetScope struct {
	OrganizationID string
	WorkspaceID    string
	ConversationID string
	OwnerUserID    string
	Audience       Audience
}

func (p Participant) validate() error {
	for _, value := range []string{p.SessionID, p.AgentID, p.ReleaseID, p.ReleaseVersion, p.ReleaseDigest, p.OwnerUserID, p.OrganizationID, p.WorkspaceID, p.Project.ID, p.Execution.ID, p.AudienceDigest} {
		if !validID(value) {
			return ErrInvalid
		}
	}
	if p.Project.Authority != ProjectConversationWorkspace && p.Project.Authority != ProjectExecution {
		return ErrInvalid
	}
	if p.Execution.Generation < 1 {
		return ErrInvalid
	}
	if p.Execution.Kind != TargetDevelopmentEnvironment && p.Execution.Kind != TargetPersonalMachine {
		return ErrInvalid
	}
	return nil
}

// EnforcementProof states that the execution capability enforces the stated
// deadline, token and cost caps for one target. Reservation is not enforcement:
// only a proof covering the admitted limits lets automatic delegation proceed.
type EnforcementProof struct {
	Contract         string
	Target           ExecutionTarget
	DeadlineEnforced bool
	TokenCapEnforced bool
	CostCapEnforced  bool
	MaxTokens        int64
	MaxCostMicros    int64
	Currency         string
	ExpiresAt        time.Time
}

// covers is the only place the proof is interpreted. A zero value never covers.
func (p EnforcementProof) covers(target ExecutionTarget, limits ExecutionLimits, now time.Time) error {
	if p.Contract == "" || !p.DeadlineEnforced || !p.TokenCapEnforced || !p.CostCapEnforced {
		return ErrEnforcementUnavailable
	}
	if p.Target != target || p.Currency != limits.Currency || p.ExpiresAt.IsZero() || !p.ExpiresAt.After(now) {
		return ErrEnforcementUnavailable
	}
	if p.MaxTokens < 1 || p.MaxTokens > limits.MaxTokens || p.MaxCostMicros < 1 || p.MaxCostMicros > limits.MaxCostMicros {
		return ErrEnforcementUnavailable
	}
	return nil
}

// EnforcementProver asks the real execution capability to prove enforcement of
// the limits for a target. Production adapters must return
// ErrEnforcementUnavailable until a runtime contract with real caps exists.
type EnforcementProver interface {
	ProveEnforcement(ctx context.Context, target Participant, limits ExecutionLimits) (EnforcementProof, error)
}

// AuthorityVerdict is a positive statement about the root's authority. Revoked
// must carry evidence; a dependency failure is an error, not a verdict.
type AuthorityVerdict struct {
	Valid    bool
	Revoked  bool
	Evidence string
}

// AuthorityChecker re-checks that the human owner still holds authority. Any
// non-verdict outcome must be returned as an error and never ends a root.
type AuthorityChecker interface {
	CheckAuthority(ctx context.Context, root Root) (AuthorityVerdict, error)
}

// ExecutionRef identifies the original execution: the original invocation ID
// and original frozen target are always used, never a re-resolved target.
type ExecutionRef struct {
	InvocationID string
	ExecutionID  string
	SessionID    string
	AgentID      string
	Target       ExecutionTarget
}

type ExecutionPhase string

const (
	PhaseAbsent       ExecutionPhase = "absent"
	PhaseRunning      ExecutionPhase = "running"
	PhaseWaitingInput ExecutionPhase = "waiting_input"
	PhaseTerminal     ExecutionPhase = "terminal"
)

type ExecutionObservation struct {
	Phase       ExecutionPhase
	ExecutionID string
	Terminal    *TerminalEvidence
	Absence     *AbsenceEvidence
}

// AbsenceEvidence 必须来自原执行端持久封禁该 invocation 的结果。
// 普通 404、幂等 Start 或暂时未收到请求，不能证明迟到 Start 永远不会被接受。
type AbsenceEvidence struct {
	InvocationID   string
	Target         ExecutionTarget
	TombstoneID    string
	NoFutureAccept bool
}

func (e *AbsenceEvidence) covers(ref ExecutionRef) bool {
	return e != nil && e.NoFutureAccept && validID(e.TombstoneID) && e.InvocationID == ref.InvocationID && e.Target == ref.Target
}

// ExecutionCapabilities states what the control adapter can honestly do.
// AbsenceIsFinal must be true only when Lookup absence proves that Start was
// never received and cannot ever be accepted later. Each lookup must also return
// matching persistent AbsenceEvidence; idempotency or a plain 404 is insufficient.
type ExecutionCapabilities struct {
	CanLookup      bool
	CanCancel      bool
	AbsenceIsFinal bool
}

// ExecutionControl is the mandatory narrow port used to reconcile uncertain
// remote executions and to cancel running ones.
type ExecutionControl interface {
	Capabilities() ExecutionCapabilities
	Lookup(ctx context.Context, ref ExecutionRef) (ExecutionObservation, error)
	Cancel(ctx context.Context, ref ExecutionRef) error
}

// ContinuationIntent is one durable, recoverable request to wake the
// coordinator with collected results.
type ContinuationIntent struct {
	Permit         ContinuationPermit
	ID             string
	RootID         string
	OrganizationID string
	WorkspaceID    string
	ConversationID string
	OwnerUserID    string
	DelegationIDs  []string
	IdempotencyKey string
}

// ContinuationPermit 固定一次发送的根版本、租约 fence 和截止时间。
// Submitter 必须在实际接受/创建模型 turn 的事务中重新调用许可权威核对；
// 不能把此前领取的 claim 或随后 Confirm 的成功当成执行许可。
type ContinuationPermit struct {
	ID           string
	RootID       string
	RootRevision int64
	Fence        int64
	ExpiresAt    time.Time
}

// ContinuationSubmitter submits the continuation. It must be idempotent on
// IdempotencyKey: the protocol is at-least-once with a confirming write.
type ContinuationSubmitter interface {
	SubmitContinuation(ctx context.Context, intent ContinuationIntent) (string, error)
}

// Event is one outbox event. Delivery is at-least-once; consumers dedupe on Key.
type Event struct {
	ID           int64
	RootID       string
	DelegationID string
	Key          string
	Type         string
	Payload      []byte
	Fence        int64
	CreatedAt    time.Time
}

// EventPublisher publishes outbox events; it must be idempotent on Event.Key.
type EventPublisher interface {
	Publish(ctx context.Context, event Event) error
}
