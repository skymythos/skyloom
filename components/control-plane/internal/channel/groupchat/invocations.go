package groupchat

import (
	"context"
	"encoding/json"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// InvocationSource 仅保存可信入口的身份引用，正文始终从原共享事件读取。
// 字段由平台/角色 adapter 装配，不接受浏览器自报身份或任意 JSON。
type InvocationSource struct {
	Provider, InstallationID, TenantID, OrganizationID, AppID, Issuer                          string
	ConnectionID, ManagedAgentID, ExternalBotID, AgentAssetID                                  string
	ExternalGroupID, ExternalMessageID, ExternalThreadID, SenderID, SenderOpenID, SenderUserID string
	BindingGeneration                                                                          uint64
	// 以下版本仅保留入队审计，不参与持久任务身份或重复入站比较；新worker可在正常轮换后接管。
	ConnectionRevision uint64
	CredentialVersion  uint32
	ReplyInThread      bool `json:"ReplyInThread,omitempty"`
}

type Invocation struct {
	ID, GroupID, TopicID, MessageID, OwnerID, WorkspaceID, EmployeeID, SnapshotID, Token, FailureCode string
	Seq                                                                                               int64
	Attempts                                                                                          int
	Source                                                                                            InvocationSource
}

// FrozenInvocationSource 只向当前群内原发言者恢复该供应商消息的冻结投递策略。
// 重投不能因全局开关切换而换 Topic；身份、正文及目标仍由 Ingress 的幂等检查复核。
func (s *Service) FrozenInvocationSource(ctx context.Context, p iam.Principal, c Channel, messageID string) (InvocationSource, bool, error) {
	groupID, _, err := s.ResolveChannel(ctx, c)
	if err != nil {
		return InvocationSource{}, false, err
	}
	if _, err = s.Get(ctx, p, groupID); err != nil {
		return InvocationSource{}, false, err
	}
	id := "im-group-" + hash([]string{c.Provider, c.InstallationID, c.ExternalGroupID, messageID})
	var owner string
	var raw []byte
	err = s.db.QueryRow(ctx, `SELECT owner_id,source FROM fusion_group_invocations WHERE group_id=$1 AND id=$2`, groupID, id).Scan(&owner, &raw)
	if err == pgx.ErrNoRows {
		return InvocationSource{}, false, nil
	}
	if err != nil {
		return InvocationSource{}, false, err
	}
	if owner != p.SubjectID {
		return InvocationSource{}, false, ErrForbidden
	}
	var source InvocationSource
	if json.Unmarshal(raw, &source) != nil {
		return source, false, ErrInvalid
	}
	return source, true, nil
}

func enqueueInvocation(ctx context.Context, tx pgx.Tx, g Group, event gc.Event, source *InvocationSource) error {
	if source == nil {
		return nil
	}
	if source.Provider == "" || source.InstallationID == "" || source.ExternalGroupID == "" || source.ExternalMessageID == "" || source.SenderID == "" || source.TenantID == "" || event.TargetActorID == "" || event.Source != "im" || event.ActorID != "" || g.Membership.UserID == "" {
		return ErrInvalid
	}
	raw, err := json.Marshal(source)
	if err != nil {
		return err
	}
	id := "im-group-" + hash([]string{source.Provider, source.InstallationID, source.ExternalGroupID, source.ExternalMessageID})
	_, err = tx.Exec(ctx, `INSERT INTO fusion_group_invocations(id,group_id,topic_id,message_id,seq,owner_id,workspace_id,employee_id,provider,installation_id,source) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11) ON CONFLICT(id) DO NOTHING`, id, g.ID, g.TopicID, event.MessageID, event.Seq, g.Membership.UserID, g.Membership.WorkspaceID, event.TargetActorID, source.Provider, source.InstallationID, raw)
	if err != nil {
		return err
	}
	var matches bool
	err = tx.QueryRow(ctx, `SELECT group_id=$2 AND topic_id=$3 AND message_id=$4 AND seq=$5 AND owner_id=$6 AND workspace_id=$7 AND employee_id=$8 AND (source - 'ConnectionRevision' - 'CredentialVersion')=($9::jsonb - 'ConnectionRevision' - 'CredentialVersion') FROM fusion_group_invocations WHERE id=$1`, id, g.ID, g.TopicID, event.MessageID, event.Seq, g.Membership.UserID, g.Membership.WorkspaceID, event.TargetActorID, raw).Scan(&matches)
	if err == nil && !matches {
		return ErrConflict
	}
	return err
}

// ClaimInvocation 在活跃安装内公平取一项；进程消失后租约到期可恢复，未知外送状态不在此队列重试。
func (s *Service) ClaimInvocation(ctx context.Context, provider, installation string, lease time.Duration) (Invocation, bool, error) {
	var out Invocation
	if provider == "" || installation == "" || lease < time.Second {
		return out, false, ErrInvalid
	}
	out.Token = uuid.NewString()
	var raw []byte
	err := s.db.QueryRow(ctx, `WITH candidate AS (SELECT id FROM fusion_group_invocations WHERE provider=$1 AND installation_id=$2 AND ((state='pending' AND available_at<=clock_timestamp()) OR (state='running' AND lease_until<=clock_timestamp())) ORDER BY available_at,id LIMIT 1 FOR UPDATE SKIP LOCKED) UPDATE fusion_group_invocations j SET state='running',claim_token=$3,lease_until=clock_timestamp()+$4*interval '1 millisecond',attempts=j.attempts+1 FROM candidate c WHERE j.id=c.id RETURNING j.id,j.group_id,j.topic_id,j.message_id,j.seq,j.owner_id,j.workspace_id,j.employee_id,j.snapshot_id,j.attempts,j.source,j.failure_code`, provider, installation, out.Token, lease.Milliseconds()).Scan(&out.ID, &out.GroupID, &out.TopicID, &out.MessageID, &out.Seq, &out.OwnerID, &out.WorkspaceID, &out.EmployeeID, &out.SnapshotID, &out.Attempts, &raw, &out.FailureCode)
	if err == pgx.ErrNoRows {
		return Invocation{}, false, nil
	}
	if err != nil {
		return out, false, err
	}
	if json.Unmarshal(raw, &out.Source) != nil {
		return out, false, ErrInvalid
	}
	return out, true, nil
}
func (s *Service) ValidateInvocation(ctx context.Context, j Invocation) error {
	var valid bool
	err := s.db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM fusion_group_invocations WHERE id=$1 AND state='running' AND claim_token=$2 AND lease_until>clock_timestamp())`, j.ID, j.Token).Scan(&valid)
	if err == nil && !valid {
		return ErrConflict
	}
	return err
}
func (s *Service) FreezeInvocationSnapshot(ctx context.Context, j Invocation, snapshot string) error {
	if snapshot == "" {
		return ErrInvalid
	}
	tag, err := s.db.Exec(ctx, `UPDATE fusion_group_invocations SET snapshot_id=$3 WHERE id=$1 AND state='running' AND claim_token=$2 AND lease_until>clock_timestamp() AND (snapshot_id='' OR snapshot_id=$3)`, j.ID, j.Token, snapshot)
	if err == nil && tag.RowsAffected() != 1 {
		return ErrConflict
	}
	return err
}

// MarkInvocationCredentialRequired 在有效租约下冻结拒绝原因，恢复时只补发提示。
func (s *Service) MarkInvocationCredentialRequired(ctx context.Context, j Invocation) error {
	tag, err := s.db.Exec(ctx, `UPDATE fusion_group_invocations SET failure_code='personal_credential_required' WHERE id=$1 AND state='running' AND claim_token=$2 AND lease_until>clock_timestamp()`, j.ID, j.Token)
	if err == nil && tag.RowsAffected() != 1 {
		return ErrConflict
	}
	return err
}

// FinishInvocation 只记录有限状态与错误类别；不持久化可能包含用户正文的错误消息。
func (s *Service) FinishInvocation(ctx context.Context, j Invocation, state, code string, delay time.Duration) error {
	if state != "pending" && state != "succeeded" && state != "denied" {
		return ErrInvalid
	}
	if code != "" && code != "waiting" && code != "denied" && code != "context_changed" && code != "personal_credential_required" {
		return ErrInvalid
	}
	tag, err := s.db.Exec(ctx, `UPDATE fusion_group_invocations SET state=$3,failure_code=$4,available_at=clock_timestamp()+$5*interval '1 millisecond',claim_token='',lease_until=NULL WHERE id=$1 AND state='running' AND claim_token=$2 AND lease_until>clock_timestamp()`, j.ID, j.Token, state, code, delay.Milliseconds())
	if err == nil && tag.RowsAffected() != 1 {
		return ErrConflict
	}
	return err
}
