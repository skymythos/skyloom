package collaborationrun

import (
	"context"
	"fmt"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// BeginEnrollment 记录 preparing 意图。外部 A2A 写成 blocked，不进入执行。
func (s *Service) BeginEnrollment(ctx context.Context, principal identity.Principal, in EnrollmentInput) (Enrollment, error) {
	root, err := s.ownedActiveFusion(ctx, principal, in.RootID)
	if err != nil {
		return Enrollment{}, err
	}
	if !validID(in.CommandID) || !validID(in.AgentID) || !validID(in.ReleaseID) || !validID(in.ReleaseDigest) {
		return Enrollment{}, ErrInvalid
	}
	if s.managed == nil {
		return Enrollment{}, fmt.Errorf("%w: managed role checker is required", ErrInvalid)
	}
	digest := digestOf("enroll", in.AgentID, in.ReleaseID, in.ReleaseDigest, in.ProfileDigest, assignLabel(in.Assign))
	if in.ReplacementOf != "" {
		if !validID(in.ReplacementOf) {
			return Enrollment{}, ErrInvalid
		}
		digest = digestOf("replacement", digest, in.ReplacementOf)
	}
	managed, err := s.managed.IsFusionManagedRole(ctx, principal, root.WorkspaceID, in.AgentID, in.ReleaseID)
	if err != nil {
		return Enrollment{}, err
	}
	in.RootID = root.ID
	in.ContentDigest = digest
	if !managed {
		in.Blocked = true
		in.Assign = false
		in.Reason = "external_a2a_excluded"
		saved, saveErr := s.repo.BeginEnrollment(ctx, in)
		if saveErr != nil {
			return Enrollment{}, saveErr
		}
		return saved, ErrExternalRoleExcluded
	}
	return s.repo.BeginEnrollment(ctx, in)
}

// PrepareEnrollment 回写原准备键上的成员会话。取消后的根不再恢复派发。
func (s *Service) PrepareEnrollment(ctx context.Context, principal identity.Principal, in PrepareEnrollmentInput) (Enrollment, error) {
	if _, err := s.ownedActiveFusion(ctx, principal, in.RootID); err != nil {
		return Enrollment{}, err
	}
	if !validID(in.CommandID) || !validID(in.SessionID) {
		return Enrollment{}, ErrInvalid
	}
	return s.repo.PrepareEnrollment(ctx, in)
}

// JoinEnrollment 在同一把 Root 锁里追加绑定。调用方必须带上读取到的集合版本。
func (s *Service) JoinEnrollment(ctx context.Context, principal identity.Principal, in JoinEnrollmentInput) (Enrollment, error) {
	root, err := s.ownedActiveFusion(ctx, principal, in.RootID)
	if err != nil {
		return Enrollment{}, err
	}
	if !validID(in.CommandID) || in.ExpectedSetRevision < 1 {
		return Enrollment{}, ErrInvalid
	}
	if err := in.Participant.validate(); err != nil {
		return Enrollment{}, err
	}
	if in.Participant.OwnerUserID != root.OwnerUserID || in.Participant.AgentID == root.CoordinatorID {
		return Enrollment{}, ErrTargetMismatch
	}
	in.RootID = root.ID
	return s.repo.JoinEnrollment(ctx, in)
}

// ApplyWorkChange 提交新的需求版本，并使当前审查失去有效性。普通侧聊不走这里。
func (s *Service) ApplyWorkChange(ctx context.Context, principal identity.Principal, in WorkChangeInput) (WorkChange, error) {
	root, err := s.ownedActiveFusion(ctx, principal, in.RootID)
	if err != nil {
		return WorkChange{}, err
	}
	if !validID(in.CommandID) || in.ActorUserID != principal.SubjectID || in.ExpectedRequirementRevision < 1 || in.ContentDigest == "" {
		return WorkChange{}, ErrInvalid
	}
	switch in.SourceKind {
	case WorkChangeHuman, WorkChangeMember, WorkChangeMain:
	default:
		return WorkChange{}, ErrInvalid
	}
	in.RootID = root.ID
	in.ContentDigest = digestOf("work-change", in.SourceKind, in.ActorUserID, in.TargetSessionID, in.ContentDigest)
	return s.repo.ApplyWorkChange(ctx, in)
}

// HandleWorkNotices 表示 Main 已接收待处理通知。未处理的通知阻止收尾。
func (s *Service) HandleWorkNotices(ctx context.Context, principal identity.Principal, rootID string) error {
	if _, err := s.ownedFusion(ctx, principal, rootID); err != nil {
		return err
	}
	return s.repo.HandleWorkNotices(ctx, rootID)
}

// RecordReview 保存审查证据。测试事实只来自 Tested，结论文本不能代替它。
func (s *Service) RecordReview(ctx context.Context, principal identity.Principal, in ReviewInput) (ReviewReceipt, error) {
	if _, err := s.ownedFusion(ctx, principal, in.RootID); err != nil {
		return ReviewReceipt{}, err
	}
	if !validID(in.DelegationID) || in.ArtifactDigest == "" || in.Conclusion == "" || in.RequirementRevision < 1 {
		return ReviewReceipt{}, ErrInvalid
	}
	return s.repo.RecordReview(ctx, in)
}

// RecordDelivery 写入当前交付判定。它不把未测试标成已测试。
func (s *Service) RecordDelivery(ctx context.Context, principal identity.Principal, in DeliveryInput) (DeliveryJudgment, error) {
	root, err := s.ownedActiveFusion(ctx, principal, in.RootID)
	if err != nil {
		return DeliveryJudgment{}, err
	}
	if in.ArtifactDigest == "" {
		return DeliveryJudgment{}, ErrInvalid
	}
	in.RootID = root.ID
	return s.repo.RecordDelivery(ctx, in)
}

// RetireMember 禁止该绑定再接新委派，并保留在途执行的鉴权。
func (s *Service) RetireMember(ctx context.Context, principal identity.Principal, rootID, sessionID string, expectedSetRevision int64) (Participant, error) {
	if _, err := s.ownedActiveFusion(ctx, principal, rootID); err != nil {
		return Participant{}, err
	}
	if !validID(sessionID) || expectedSetRevision < 1 {
		return Participant{}, ErrInvalid
	}
	return s.repo.RetireMember(ctx, rootID, sessionID, expectedSetRevision)
}

// CompleteReplacement 只在旧委派不再占槽后激活替换成员。
func (s *Service) CompleteReplacement(ctx context.Context, principal identity.Principal, in ReplacementInput) (Participant, error) {
	root, err := s.ownedActiveFusion(ctx, principal, in.RootID)
	if err != nil {
		return Participant{}, err
	}
	if !validID(in.OldSessionID) || in.ExpectedSetRevision < 1 {
		return Participant{}, ErrInvalid
	}
	if err := in.Replacement.validate(); err != nil || in.Replacement.OwnerUserID != root.OwnerUserID {
		return Participant{}, ErrTargetMismatch
	}
	in.RootID = root.ID
	return s.repo.CompleteReplacement(ctx, in)
}

// SaveRoleProfile 追加本人的不可变配置版本。能力摘要只由引用计算；ExpectedRevision 必须等于当前最大版本，旧行不更新。
func (s *Service) SaveRoleProfile(ctx context.Context, principal identity.Principal, in RoleUseProfile) (RoleUseProfile, error) {
	if in.OwnerUserID == "" {
		in.OwnerUserID = principal.SubjectID
	}
	if principal.SubjectID == "" || in.OwnerUserID != principal.SubjectID {
		return RoleUseProfile{}, ErrForbidden
	}
	if in.ExpectedRevision < 0 {
		return RoleUseProfile{}, ErrInvalid
	}
	if err := validateCapabilityRefs(in.CapabilityRefs); err != nil {
		return RoleUseProfile{}, err
	}
	digest := digestProfileCapabilityRefs(in.CapabilityRefs)
	if digest == "" || in.CapabilityDigest != "" && in.CapabilityDigest != digest {
		return RoleUseProfile{}, ErrInvalid
	}
	in.CapabilityDigest = digest
	in.ProfileDigest = DigestRoleProfile(in)
	if !validID(in.WorkspaceID) || !validID(in.AgentID) || !validID(in.ReleaseID) || !validID(in.OrganizationID) {
		return RoleUseProfile{}, ErrInvalid
	}
	if in.ConnectionRef != "" && !validID(in.ConnectionRef) {
		return RoleUseProfile{}, ErrInvalid
	}
	return s.repo.SaveRoleProfile(ctx, in)
}

// ResolveRoleProfile 只解析当前使用者的配置，找不到发布默认时返回 blocked。
func (s *Service) ResolveRoleProfile(ctx context.Context, principal identity.Principal, q ProfileQuery) (ProfileResolution, error) {
	if principal.SubjectID == "" || q.OwnerUserID != principal.SubjectID {
		return ProfileResolution{}, ErrForbidden
	}
	if !validID(q.WorkspaceID) || !validID(q.AgentID) {
		return ProfileResolution{}, ErrInvalid
	}
	return s.repo.ResolveRoleProfile(ctx, q)
}

// ResolveOwnerWork 恢复本人会话中的 Work。多个活跃 Root 时要求显式选择。
func (s *Service) ResolveOwnerWork(ctx context.Context, principal identity.Principal, q WorkRouteQuery) (Root, error) {
	if principal.SubjectID == "" || q.OwnerUserID != principal.SubjectID {
		return Root{}, ErrForbidden
	}
	if !validID(q.WorkspaceID) || !validID(q.ConversationID) {
		return Root{}, ErrInvalid
	}
	return s.repo.ResolveOwnerWork(ctx, q)
}

// ClaimBusinessReceipt 对同一连接事件只受理一次。Bot 发送者应先被 RejectNonHumanSender 拒绝。
func (s *Service) ClaimBusinessReceipt(ctx context.Context, principal identity.Principal, in BusinessReceiptInput) (BusinessReceipt, bool, error) {
	if principal.SubjectID == "" || in.OwnerUserID != principal.SubjectID {
		return BusinessReceipt{}, false, ErrForbidden
	}
	if !validID(in.ConnectionID) || !validID(in.ExternalEventID) || !validID(in.RootID) || in.CommandDigest == "" {
		return BusinessReceipt{}, false, ErrInvalid
	}
	if _, err := s.ownedFusion(ctx, principal, in.RootID); err != nil {
		return BusinessReceipt{}, false, err
	}
	return s.repo.ClaimBusinessReceipt(ctx, in)
}

// SaveParticipation 记录渠道参与事实。它不注册应用，也不扩大第三方权限。
func (s *Service) SaveParticipation(ctx context.Context, principal identity.Principal, in ChannelParticipation) (ChannelParticipation, error) {
	root, err := s.ownedFusion(ctx, principal, in.RootID)
	if err != nil {
		return ChannelParticipation{}, err
	}
	in.OwnerUserID = root.OwnerUserID
	in.RootID = root.ID
	if !validID(in.Provider) || !validID(in.InstallationKey) || !validID(in.ConnectionID) || !validID(in.ExternalBotID) || !validID(in.ExternalChatID) || in.BindingGeneration < 1 {
		return ChannelParticipation{}, ErrInvalid
	}
	switch in.State {
	case "joining", "joined", "internal", "action_required", "unavailable":
	default:
		return ChannelParticipation{}, ErrInvalid
	}
	return s.repo.SaveParticipation(ctx, in)
}

// ResolveChannelWork 用受信参与绑定找回原 Work，连接不同则不能命中。
func (s *Service) ResolveChannelWork(ctx context.Context, principal identity.Principal, q ChannelRouteQuery) (Root, error) {
	if principal.SubjectID == "" || q.OwnerUserID != principal.SubjectID {
		return Root{}, ErrForbidden
	}
	if !validID(q.Provider) || !validID(q.InstallationKey) || !validID(q.ConnectionID) || !validID(q.ExternalChatID) {
		return Root{}, ErrInvalid
	}
	return s.repo.ResolveChannelWork(ctx, q)
}

// RejectNonHumanSender 阻止 Bot、自身和未知发送者变成真人任务。
func RejectNonHumanSender(kind string) error {
	switch kind {
	case "human":
		return nil
	case "bot", "self", "unknown", "":
		return ErrForbidden
	default:
		return ErrInvalid
	}
}

// ParticipationState 把已核对的成员事实映射为参与状态。未知保持 joining。
func ParticipationState(obs PresenceObservation) (string, error) {
	if !obs.HasBot {
		return "internal", nil
	}
	if obs.Unknown {
		return "joining", nil
	}
	if obs.InChat {
		return "joined", nil
	}
	if obs.Forbidden {
		return "action_required", nil
	}
	if obs.CanJoin {
		return "joining", nil
	}
	return "action_required", nil
}

func (s *Service) ownedFusion(ctx context.Context, principal identity.Principal, rootID string) (Root, error) {
	if principal.SubjectID == "" || !validID(rootID) {
		return Root{}, ErrInvalid
	}
	root, err := s.repo.GetRoot(ctx, rootID)
	if err != nil {
		return Root{}, err
	}
	if root.OwnerUserID != principal.SubjectID {
		return Root{}, ErrForbidden
	}
	if root.ContractVersion != ContractFusionBot {
		return Root{}, fmt.Errorf("%w: root keeps the legacy collaboration contract", ErrConflict)
	}
	return root, nil
}

func (s *Service) ownedActiveFusion(ctx context.Context, principal identity.Principal, rootID string) (Root, error) {
	root, err := s.ownedFusion(ctx, principal, rootID)
	if err != nil {
		return Root{}, err
	}
	if root.State != RootActive {
		return Root{}, ErrRootNotActive
	}
	return root, nil
}

func assignLabel(assign bool) string {
	if assign {
		return "assign"
	}
	return "member-only"
}
