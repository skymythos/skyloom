package botchannel

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migration.sql
var migration string

const maxAttempts = 5

// PostgresStore 将 Bot 的可恢复队列和会话状态保存在同一个数据库事务边界内。
// 租约 token 是完成和重试的 fencing 条件，过期工作者不能覆盖后来重新领取的任务。
type PostgresStore struct{ pool *pgxpool.Pool }

var _ Store = (*PostgresStore)(nil)
var _ imgateway.ReplyDeliveryStore = (*PostgresStore)(nil)

// NewPostgresStore 创建使用 pool 的 Bot 持久化存储。
func NewPostgresStore(pool *pgxpool.Pool) *PostgresStore { return &PostgresStore{pool: pool} }

// Migrate 创建 lark_bot 专用表；不会读取或修改会话模块的 lark_channel_* 表。
func (s *PostgresStore) Migrate(ctx context.Context) error {
	if s == nil || s.pool == nil {
		return errors.New("lark bot postgres pool is nil")
	}
	if _, err := s.pool.Exec(ctx, migration); err != nil {
		return err
	}
	_, err := s.pool.Exec(ctx, groupPurgeMigration)
	return err
}

// Enqueue 在同一事务内记录事件收据和首个命令任务。相同 EventID 只能重放完全相同的事件。
func (s *PostgresStore) Enqueue(ctx context.Context, event Event) error {
	raw, err := json.Marshal(event)
	if err != nil {
		return fmt.Errorf("encode bot event: %w", err)
	}
	digest := digest(raw)
	now := time.Now().UTC()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin bot enqueue: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err = lockBotChatWrite(ctx, tx, event.Provider, event.TenantID, event.ChatID); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO lark_bot_events(event_id,payload,payload_digest,accepted_at)
VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`, event.EventID, raw, digest, now)
	if err != nil {
		return fmt.Errorf("insert bot event receipt: %w", err)
	}
	var storedDigest string
	if err = tx.QueryRow(ctx, `SELECT payload_digest FROM lark_bot_events WHERE event_id=$1 FOR UPDATE`, event.EventID).Scan(&storedDigest); err != nil {
		return fmt.Errorf("read bot event receipt: %w", err)
	}
	if storedDigest != digest {
		return ErrConflict
	}
	var exists bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM lark_bot_jobs WHERE event_id=$1)`, event.EventID).Scan(&exists); err != nil {
		return fmt.Errorf("read bot event job: %w", err)
	}
	if exists {
		return tx.Commit(ctx)
	}
	policy, err := loadPolicyTx(ctx, tx, event.Provider, event.TenantID)
	if err != nil {
		return err
	}
	route, err := resolveRouteTx(ctx, tx, event, policy, now)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO lark_bot_jobs(id,event_id,provider,tenant_id,chat_id,sender_id,event,reply_to,threaded,state,available_at,created_at,updated_at)
VALUES($1,$1,$2,$3,$4,$5,$6,$7,$8,'queued',$9,$9,$9)`, event.EventID, event.Provider, event.TenantID, event.ChatID, event.SenderID, raw, route.RootID, route.Threaded, now)
	if err != nil {
		return fmt.Errorf("insert bot job: %w", err)
	}
	return tx.Commit(ctx)
}

// ClaimJob 领取一个可执行任务。普通命令按聊天和发送者的受理顺序串行；Poll 任务不占用该顺序门。
func (s *PostgresStore) ClaimJob(ctx context.Context, provider, tenantID, worker string, now time.Time, lease time.Duration) (*Job, error) {
	if worker == "" || lease <= 0 {
		return nil, ErrConflict
	}
	token := uuid.NewString()
	row := s.pool.QueryRow(ctx, `WITH candidate AS (
 SELECT job.id FROM lark_bot_jobs job
 WHERE job.provider=$4 AND job.tenant_id=$5
   AND ((job.state='queued' AND job.available_at <= $1) OR (job.state='leased' AND job.lease_until <= $1))
   AND NOT EXISTS (
     SELECT 1 FROM lark_bot_jobs prior
     WHERE prior.provider=job.provider AND prior.tenant_id=job.tenant_id AND prior.chat_id=job.chat_id AND prior.sender_id=job.sender_id
       AND prior.execution IS NULL AND COALESCE(prior.event #>> '{controlAction,action}', '') NOT IN ('question_answer','question_decline') AND prior.accepted_sequence < job.accepted_sequence
       AND prior.state NOT IN ('completed','failed')
   )
 ORDER BY (job.execution IS NOT NULL), job.accepted_sequence
 FOR UPDATE SKIP LOCKED LIMIT 1
)
UPDATE lark_bot_jobs job SET state='leased',attempts=job.attempts+1,lease_owner=$2,lease_token=$3,
 lease_until=$1+($6::bigint * interval '1 microsecond'),updated_at=$1
FROM candidate WHERE job.id=candidate.id
RETURNING job.id,job.event,job.snapshot,job.execution,job.reply_to,job.threaded,job.attempts,job.lease_token`, now.UTC(), worker, token, provider, tenantID, lease.Microseconds())
	job, err := scanJob(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("claim bot job: %w", err)
	}
	return &job, nil
}

// LoadSession 按完整会话键读取持久快照，不把缺失会话伪装成空会话。
func (s *PostgresStore) LoadSession(ctx context.Context, key Session) (Session, error) {
	var raw []byte
	var revision uint64
	err := s.pool.QueryRow(ctx, `SELECT body,revision FROM lark_bot_sessions WHERE provider=$1 AND tenant_id=$2 AND chat_id=$3 AND scope_id=$4 AND user_id=$5`, key.Provider, key.TenantID, key.ChatID, key.ScopeID, key.UserID).Scan(&raw, &revision)
	if errors.Is(err, pgx.ErrNoRows) {
		return Session{}, ErrNotFound
	}
	if err != nil {
		return Session{}, fmt.Errorf("load bot session: %w", err)
	}
	var value Session
	if err = json.Unmarshal(raw, &value); err != nil {
		return Session{}, fmt.Errorf("decode bot session: %w", err)
	}
	value.Revision = revision
	return value, nil
}

// ListSessions 按非空键字段筛选会话快照，返回的 Revision 是后续 CAS 的期望版本。
func (s *PostgresStore) ListSessions(ctx context.Context, key Session) ([]Session, error) {
	rows, err := s.pool.Query(ctx, `SELECT body,revision FROM lark_bot_sessions
WHERE ($1='' OR provider=$1) AND ($2='' OR tenant_id=$2) AND ($3='' OR chat_id=$3) AND ($4='' OR scope_id=$4) AND ($5='' OR user_id=$5)
ORDER BY provider,tenant_id,chat_id,scope_id,user_id`, key.Provider, key.TenantID, key.ChatID, key.ScopeID, key.UserID)
	if err != nil {
		return nil, fmt.Errorf("list bot sessions: %w", err)
	}
	defer rows.Close()
	values := make([]Session, 0)
	for rows.Next() {
		var raw []byte
		var revision uint64
		if err = rows.Scan(&raw, &revision); err != nil {
			return nil, err
		}
		var value Session
		if err = json.Unmarshal(raw, &value); err != nil {
			return nil, fmt.Errorf("decode bot session: %w", err)
		}
		value.Revision = revision
		values = append(values, value)
	}
	return values, rows.Err()
}

// LoadPolicy 读取当前全局策略；尚未配置时返回 revision=0 的关闭默认值。
func (s *PostgresStore) LoadPolicy(ctx context.Context, provider, tenantID string) (Policy, error) {
	var raw []byte
	var revision uint64
	err := s.pool.QueryRow(ctx, `SELECT body,revision FROM lark_bot_policies WHERE provider=$1 AND tenant_id=$2`, provider, tenantID).Scan(&raw, &revision)
	if errors.Is(err, pgx.ErrNoRows) {
		return Policy{Provider: provider, TenantID: tenantID}, nil
	}
	if err != nil {
		return Policy{}, fmt.Errorf("load bot policy: %w", err)
	}
	var value Policy
	if err = json.Unmarshal(raw, &value); err != nil {
		return Policy{}, fmt.Errorf("decode bot policy: %w", err)
	}
	value.Revision = revision
	return value, nil
}

func loadPolicyTx(ctx context.Context, tx pgx.Tx, provider, tenantID string) (Policy, error) {
	var raw []byte
	var revision uint64
	err := tx.QueryRow(ctx, `SELECT body,revision FROM lark_bot_policies WHERE provider=$1 AND tenant_id=$2`, provider, tenantID).Scan(&raw, &revision)
	if errors.Is(err, pgx.ErrNoRows) {
		return Policy{Provider: provider, TenantID: tenantID}, nil
	}
	if err != nil {
		return Policy{}, fmt.Errorf("load bot policy for enqueue: %w", err)
	}
	var value Policy
	if err = json.Unmarshal(raw, &value); err != nil {
		return Policy{}, fmt.Errorf("decode bot policy for enqueue: %w", err)
	}
	value.Revision = revision
	return value, nil
}

// resolveRouteTx freezes the first job's reply target beside its event receipt.
// The event row lock held by Enqueue makes replay observe that same immutable target.
func resolveRouteTx(ctx context.Context, tx pgx.Tx, event Event, policy Policy, now time.Time) (Route, error) {
	if err := lockBotChatWrite(ctx, tx, event.Provider, event.TenantID, event.ChatID); err != nil {
		return Route{}, err
	}
	if parsed, _ := Parse(event.Text); parsed.Command == "automation" {
		return automationRouteTx(ctx, tx, event, policy, now)
	}
	if event.ThreadID != "" {
		return existingThreadRouteTx(ctx, tx, event, policy, now)
	}
	if event.MessageID == "" {
		return Route{}, ErrConflict
	}
	ownerID := event.SenderID
	if event.Group {
		ownerID = ""
	}
	rootID := event.MessageID
	if policy.Threaded {
		_, err := tx.Exec(ctx, `INSERT INTO lark_bot_routes(provider,tenant_id,chat_id,root_id,owner_id,policy_revision,threaded,primary_route,created_at,updated_at)
VALUES($1,$2,$3,$4,$5,$6,true,false,$7,$7) ON CONFLICT DO NOTHING`, event.Provider, event.TenantID, event.ChatID, rootID, ownerID, policy.Revision, now)
		if err != nil {
			return Route{}, fmt.Errorf("create bot threaded route for enqueue: %w", err)
		}
		var route Route
		err = tx.QueryRow(ctx, `SELECT root_id,threaded FROM lark_bot_routes WHERE provider=$1 AND tenant_id=$2 AND chat_id=$3 AND root_id=$4`, event.Provider, event.TenantID, event.ChatID, rootID).Scan(&route.RootID, &route.Threaded)
		if err != nil {
			return Route{}, fmt.Errorf("load bot threaded route for enqueue: %w", err)
		}
		route.ScopeID = route.RootID
		return route, nil
	}
	_, err := tx.Exec(ctx, `INSERT INTO lark_bot_routes(provider,tenant_id,chat_id,root_id,owner_id,policy_revision,threaded,primary_route,created_at,updated_at)
VALUES($1,$2,$3,$4,$5,$6,false,true,$7,$7) ON CONFLICT DO NOTHING`, event.Provider, event.TenantID, event.ChatID, rootID, ownerID, policy.Revision, now)
	if err != nil {
		return Route{}, fmt.Errorf("create bot primary route for enqueue: %w", err)
	}
	var route Route
	err = tx.QueryRow(ctx, `SELECT root_id,threaded FROM lark_bot_routes WHERE provider=$1 AND tenant_id=$2 AND chat_id=$3 AND owner_id=$4 AND policy_revision=$5 AND primary_route`, event.Provider, event.TenantID, event.ChatID, ownerID, policy.Revision).Scan(&route.RootID, &route.Threaded)
	if err != nil {
		return Route{}, fmt.Errorf("load bot primary route for enqueue: %w", err)
	}
	route.ScopeID = route.RootID
	return route, nil
}

// ResolveRoute 冻结一个消息根的线程策略。未知的既有根保守地按线程投递，避免错误写入主聊天。
func (s *PostgresStore) ResolveRoute(ctx context.Context, event Event, policy Policy) (Route, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Route{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	route, err := resolveRouteTx(ctx, tx, event, policy, time.Now().UTC())
	if err != nil {
		return route, err
	}
	return route, tx.Commit(ctx)
}

// LookupRoute 返回已经冻结的消息根路由，供异步回复在策略修改后仍投递到原目标。
func (s *PostgresStore) LookupRoute(ctx context.Context, provider, tenantID, chatID, rootID string) (Route, error) {
	var route Route
	err := s.pool.QueryRow(ctx, `SELECT root_id,threaded,kind FROM lark_bot_routes WHERE provider=$1 AND tenant_id=$2 AND chat_id=$3 AND root_id=$4`, provider, tenantID, chatID, rootID).Scan(&route.RootID, &route.Threaded, &route.Kind)
	if errors.Is(err, pgx.ErrNoRows) {
		return Route{}, ErrNotFound
	}
	if err != nil {
		return Route{}, fmt.Errorf("lookup bot route: %w", err)
	}
	route.ScopeID = route.RootID
	return route, nil
}

// FinishJob 用同一事务围住租约 fencing、会话和策略 CAS、回复/轮询入队及任务完成。
// session 和 policy 的 Revision 是调用方读取的版本，保存成功后数据库版本递增一。
func (s *PostgresStore) FinishJob(ctx context.Context, job Job, session *Session, policy *Policy, reply *Reply, followup *Job) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin bot job finish: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err = lockBotChatWrite(ctx, tx, job.Event.Provider, job.Event.TenantID, job.Event.ChatID); err != nil {
		return err
	}
	finishAt := time.Now().UTC()
	var active bool
	err = tx.QueryRow(ctx, `SELECT state='leased' AND lease_token=$2 AND lease_until>$3 FROM lark_bot_jobs WHERE id=$1 FOR UPDATE`, job.ID, job.LeaseToken, finishAt).Scan(&active)
	if errors.Is(err, pgx.ErrNoRows) || !active {
		return ErrLeaseLost
	}
	if err != nil {
		return fmt.Errorf("fence bot job: %w", err)
	}
	if session != nil {
		if err = saveSession(ctx, tx, *session); err != nil {
			return err
		}
	}
	if policy != nil {
		if err = savePolicy(ctx, tx, *policy); err != nil {
			return err
		}
	}
	now := time.Now().UTC()
	if reply != nil {
		if err = insertReply(ctx, tx, *reply, now); err != nil {
			return err
		}
	}
	if followup != nil {
		if err = insertFollowup(ctx, tx, *followup, now); err != nil {
			return err
		}
	}
	tag, err := tx.Exec(ctx, `UPDATE lark_bot_jobs SET state='completed',lease_owner='',lease_token='',lease_until=NULL,updated_at=$2,completed_at=$2 WHERE id=$1 AND state='leased' AND lease_token=$3 AND lease_until>$2`, job.ID, now, job.LeaseToken)
	if err != nil {
		return fmt.Errorf("complete bot job: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return ErrLeaseLost
	}
	return tx.Commit(ctx)
}

// PublishProgress records the latest visible reply snapshot while the command
// lease is still valid. Input → output: a leased job plus a new cumulative
// delta writes or advances its reply revision; a lost or expired job lease
// returns ErrLeaseLost and writes nothing. The job lock and reply upsert share
// one transaction so an expired worker cannot publish after a replacement.
func (s *PostgresStore) PublishProgress(ctx context.Context, job Job, reply Reply) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin bot progress publish: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err = lockBotChatWrite(ctx, tx, job.Event.Provider, job.Event.TenantID, job.Event.ChatID); err != nil {
		return err
	}
	now := time.Now().UTC()
	var active bool
	err = tx.QueryRow(ctx, `SELECT state='leased' AND lease_token=$2 AND lease_until>$3 FROM lark_bot_jobs WHERE id=$1 FOR UPDATE`, job.ID, job.LeaseToken, now).Scan(&active)
	if errors.Is(err, pgx.ErrNoRows) || !active {
		return ErrLeaseLost
	}
	if err != nil {
		return fmt.Errorf("fence bot progress job: %w", err)
	}
	if err = insertReply(ctx, tx, reply, now); err != nil {
		return err
	}
	if err = tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit bot progress publish: %w", err)
	}
	return nil
}

// RetryJob 释放当前租约并在 availableAt 后重试。普通任务达到上限转 failed，Poll 始终可恢复。
func (s *PostgresStore) RetryJob(ctx context.Context, job Job, availableAt time.Time, reason string) error {
	state := "queued"
	if job.Execution == nil && !durableControlJob(job) && job.Attempts >= maxAttempts {
		state = "failed"
	}
	tag, err := s.pool.Exec(ctx, `UPDATE lark_bot_jobs SET state=$3,available_at=$4,last_error=$5,lease_owner='',lease_token='',lease_until=NULL,updated_at=$6,completed_at=CASE WHEN $3='failed' THEN $6 ELSE NULL END
WHERE id=$1 AND state='leased' AND lease_token=$2 AND lease_until>$6`, job.ID, job.LeaseToken, state, availableAt.UTC(), bounded(reason), time.Now().UTC())
	if err != nil {
		return fmt.Errorf("retry bot job: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return ErrLeaseLost
	}
	return nil
}

// ClaimReply 领取一条待投递回复；过期租约可由其他工作者恢复领取。
func (s *PostgresStore) ClaimReply(ctx context.Context, provider, tenantID, worker string, now time.Time, lease time.Duration) (*Reply, error) {
	if worker == "" || lease <= 0 {
		return nil, ErrConflict
	}
	token := uuid.NewString()
	row := s.pool.QueryRow(ctx, `WITH candidate AS (
 SELECT id FROM lark_bot_replies WHERE provider=$4 AND tenant_id=$5
 AND ((state='queued' AND available_at<=$1) OR (state='leased' AND lease_until<=$1))
 ORDER BY available_at,id FOR UPDATE SKIP LOCKED LIMIT 1
) UPDATE lark_bot_replies reply SET state='leased',attempts=reply.attempts+1,lease_owner=$2,lease_token=$3,
lease_until=$1+($6::bigint * interval '1 microsecond'),updated_at=$1 FROM candidate WHERE reply.id=candidate.id
RETURNING reply.id,reply.event,reply.session,reply.text,reply.reply_to,reply.threaded,reply.attempts,reply.lease_token,reply.streaming,reply.revision,reply.delivery,reply.external_message_id,reply.view,reply.plain_text`, now.UTC(), worker, token, provider, tenantID, lease.Microseconds())
	reply, err := scanReply(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("claim bot reply: %w", err)
	}
	return &reply, nil
}

// FindReply 按平台回复 ID 返回已保存的完整快照；不存在时返回 ErrNotFound。
// 供服务端在核验外部消息、事件和会话归属时读取，不领取或变更投递租约。
func (s *PostgresStore) FindReply(ctx context.Context, id string) (Reply, error) {
	row := s.pool.QueryRow(ctx, `SELECT id,event,session,text,reply_to,threaded,attempts,lease_token,streaming,revision,delivery,external_message_id,view,plain_text FROM lark_bot_replies WHERE id=$1`, id)
	reply, err := scanReply(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return Reply{}, ErrNotFound
	}
	if err != nil {
		return Reply{}, fmt.Errorf("find bot reply: %w", err)
	}
	return reply, nil
}

// FinishReply 确认领取时的 revision。若租约期间已有新快照，旧投递只释放
// 租约并把回复重新排队，不能将新版本误标记为已投递。
func (s *PostgresStore) FinishReply(ctx context.Context, reply Reply) error {
	now := time.Now().UTC()
	tag, err := s.pool.Exec(ctx, `UPDATE lark_bot_replies SET
state=CASE WHEN revision=$3 THEN 'completed' ELSE 'queued' END,
attempts=CASE WHEN revision=$3 THEN attempts ELSE 0 END,
available_at=CASE WHEN revision=$3 THEN available_at ELSE $4 END,
lease_owner='',lease_token='',lease_until=NULL,updated_at=$4,
completed_at=CASE WHEN revision=$3 THEN $4 ELSE NULL END
WHERE id=$1 AND state='leased' AND lease_token=$2 AND lease_until>$4`, reply.ID, reply.LeaseToken, reply.Revision, now)
	if err != nil {
		return fmt.Errorf("finish bot reply: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return ErrLeaseLost
	}
	return nil
}

// RetryReply 保留中间快照的原有退避和预算；只有新到达的终态才获得一次
// 独立恢复机会，避免高频 delta 取消退避而形成投递风暴。
func (s *PostgresStore) RetryReply(ctx context.Context, reply Reply, availableAt time.Time, reason string) error {
	now := time.Now().UTC()
	tag, err := s.pool.Exec(ctx, `UPDATE lark_bot_replies SET
state=CASE WHEN revision<>$3 AND NOT streaming THEN 'queued' WHEN attempts>=$4 THEN 'failed' ELSE 'queued' END,
attempts=CASE WHEN revision<>$3 AND NOT streaming THEN 0 ELSE attempts END,
available_at=CASE WHEN revision<>$3 AND NOT streaming THEN $5 ELSE $6 END,
last_error=CASE WHEN revision<>$3 AND NOT streaming THEN '' ELSE $7 END,
lease_owner='',lease_token='',lease_until=NULL,updated_at=$5,
completed_at=CASE WHEN revision=$3 AND attempts>=$4 THEN $5 ELSE NULL END
WHERE id=$1 AND state='leased' AND lease_token=$2 AND lease_until>$5`, reply.ID, reply.LeaseToken, reply.Revision, maxAttempts, now, availableAt.UTC(), bounded(reason))
	if err != nil {
		return fmt.Errorf("retry bot reply: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return ErrLeaseLost
	}
	return nil
}

// SaveReplyDelivery 在回复租约后保存渠道自有的 JSON 检查点，不理解其字段或状态机。
// 原因：CardKit 等渠道协议会独立演进；存储层只负责 fencing，使超时恢复可读取
// 完整旧 JSON，而不会把新文本快照当作旧外部操作已完成。
// 输入 → 输出：有效租约写入原样 delivery 和非空外部消息定位；首次非空定位
// 之后不可更改，空定位保留原值。失效租约返回 ErrLeaseLost，非法 JSON 或
// 更改已有定位返回 ErrConflict；这些失败都不改变已保存的检查点。
func (s *PostgresStore) SaveReplyDelivery(ctx context.Context, reply imgateway.Reply, delivery json.RawMessage) error {
	if !json.Valid(delivery) {
		return ErrConflict
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin bot reply delivery save: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err = lockReplyChatWrite(ctx, tx, reply.ID); err != nil {
		return err
	}
	now := time.Now().UTC()
	var active bool
	err = tx.QueryRow(ctx, `SELECT state='leased' AND lease_token=$2 AND lease_until>$3 FROM lark_bot_replies WHERE id=$1 FOR UPDATE`, reply.ID, reply.LeaseToken, now).Scan(&active)
	if errors.Is(err, pgx.ErrNoRows) || !active {
		return ErrLeaseLost
	}
	if err != nil {
		return fmt.Errorf("fence bot reply delivery: %w", err)
	}
	tag, err := tx.Exec(ctx, `UPDATE lark_bot_replies SET delivery=$2,
external_message_id=CASE WHEN external_message_id='' THEN $5 ELSE external_message_id END,
updated_at=$3 WHERE id=$1 AND state='leased' AND lease_token=$4 AND lease_until>$3
AND (external_message_id='' OR $5='' OR external_message_id=$5)`, reply.ID, []byte(delivery), now, reply.LeaseToken, reply.ExternalMessageID)
	if err != nil {
		return fmt.Errorf("save bot reply delivery: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return ErrConflict
	}
	if err = tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit bot reply delivery save: %w", err)
	}
	return nil
}

func saveSession(ctx context.Context, tx pgx.Tx, value Session) error {
	if err := lockBotChatWrite(ctx, tx, value.Provider, value.TenantID, value.ChatID); err != nil {
		return err
	}
	next := value
	next.Revision++
	raw, err := json.Marshal(next)
	if err != nil {
		return fmt.Errorf("encode bot session: %w", err)
	}
	var tag pgconnTag
	if value.Revision == 0 {
		tag, err = tx.Exec(ctx, `INSERT INTO lark_bot_sessions(provider,tenant_id,chat_id,scope_id,user_id,revision,body,updated_at) VALUES($1,$2,$3,$4,$5,1,$6,$7) ON CONFLICT DO NOTHING`, value.Provider, value.TenantID, value.ChatID, value.ScopeID, value.UserID, raw, time.Now().UTC())
	} else {
		tag, err = tx.Exec(ctx, `UPDATE lark_bot_sessions SET revision=$6,body=$7,updated_at=$8 WHERE provider=$1 AND tenant_id=$2 AND chat_id=$3 AND scope_id=$4 AND user_id=$5 AND revision=$9`, value.Provider, value.TenantID, value.ChatID, value.ScopeID, value.UserID, next.Revision, raw, time.Now().UTC(), value.Revision)
	}
	if err != nil {
		return fmt.Errorf("save bot session: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return ErrConflict
	}
	return nil
}

type pgconnTag interface{ RowsAffected() int64 }

func savePolicy(ctx context.Context, tx pgx.Tx, value Policy) error {
	next := value
	next.Revision++
	raw, err := json.Marshal(next)
	if err != nil {
		return fmt.Errorf("encode bot policy: %w", err)
	}
	var tag pgconnTag
	if value.Revision == 0 {
		tag, err = tx.Exec(ctx, `INSERT INTO lark_bot_policies(provider,tenant_id,revision,body,updated_at) VALUES($1,$2,1,$3,$4) ON CONFLICT DO NOTHING`, value.Provider, value.TenantID, raw, time.Now().UTC())
	} else {
		tag, err = tx.Exec(ctx, `UPDATE lark_bot_policies SET revision=$3,body=$4,updated_at=$5 WHERE provider=$1 AND tenant_id=$2 AND revision=$6`, value.Provider, value.TenantID, next.Revision, raw, time.Now().UTC(), value.Revision)
	}
	if err != nil {
		return fmt.Errorf("save bot policy: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return ErrConflict
	}
	return nil
}

func insertReply(ctx context.Context, tx pgx.Tx, value Reply, now time.Time) error {
	for _, related := range value.Related {
		if len(related.Related) != 0 {
			return ErrConflict
		}
		if err := insertReply(ctx, tx, related, now); err != nil {
			return err
		}
	}
	if value.Text == "" {
		return nil
	}
	if err := lockBotChatWrite(ctx, tx, value.Event.Provider, value.Event.TenantID, value.Event.ChatID); err != nil {
		return err
	}

	event, err := json.Marshal(value.Event)
	if err != nil {
		return fmt.Errorf("encode reply event: %w", err)
	}
	var session []byte
	if value.Session != nil {
		session, err = json.Marshal(value.Session)
		if err != nil {
			return fmt.Errorf("encode reply session: %w", err)
		}
	}
	var view []byte
	if value.View != nil {
		view, err = json.Marshal(value.View)
		if err != nil {
			return err
		}
	}
	var existingView []byte
	var existingText, state string
	var existingStreaming bool
	var revision int64
	err = tx.QueryRow(ctx, `SELECT text,streaming,revision,state,view FROM lark_bot_replies WHERE id=$1 FOR UPDATE`, value.ID).Scan(&existingText, &existingStreaming, &revision, &state, &existingView)
	if errors.Is(err, pgx.ErrNoRows) {
		_, err = tx.Exec(ctx, `INSERT INTO lark_bot_replies(id,provider,tenant_id,event,session,text,streaming,revision,delivery,reply_to,threaded,state,available_at,created_at,updated_at,view,plain_text)
VALUES($1,$2,$3,$4,$5,$6,$7,1,'{}'::jsonb,$8,$9,'queued',$10,$10,$10,$11,$12)`, value.ID, value.Event.Provider, value.Event.TenantID, event, session, value.Text, value.Streaming, value.ReplyTo, value.Threaded, now, view, value.PlainText)
		if err != nil {
			return fmt.Errorf("enqueue bot reply: %w", err)
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("lock bot reply snapshot: %w", err)
	}
	// 终态是不可变边界：同文终态可重放，迟到 delta 可忽略，但不同终态
	// 必须显式冲突，不能在 CardKit 已关闭后悄悄丢失最终结果。
	mutable := mutableConversationView(value.View)
	if mutable {
		var previous imgateway.ConversationView
		if len(existingView) == 0 || json.Unmarshal(existingView, &previous) != nil || !mutableConversationView(&previous) {
			return ErrConflict
		}
		if !sameConversationCard(previous, *value.View) {
			return ErrConflict
		}
		if conversationViewVersion(value.View) < conversationViewVersion(&previous) {
			return nil
		}
	}
	if !existingStreaming && !mutable {
		if value.Streaming || existingText == value.Text {
			return nil
		}
		return ErrConflict
	}
	if existingText == value.Text && existingStreaming == value.Streaming && jsonEquivalent(existingView, view) {
		return nil
	}
	tag, err := tx.Exec(ctx, `UPDATE lark_bot_replies SET event=$6,session=$7,text=$2,streaming=$3,revision=$4,view=$8,
state=CASE WHEN state='leased' THEN 'leased' WHEN streaming AND NOT $3 THEN 'queued' WHEN state IN ('queued','failed') THEN state ELSE 'queued' END,
attempts=CASE WHEN state='leased' OR (NOT (streaming AND NOT $3) AND state IN ('queued','failed')) THEN attempts ELSE 0 END,
available_at=CASE WHEN state='leased' OR (NOT (streaming AND NOT $3) AND state IN ('queued','failed')) THEN available_at ELSE $5 END,
last_error=CASE WHEN state='leased' OR (NOT (streaming AND NOT $3) AND state IN ('queued','failed')) THEN last_error ELSE '' END,
completed_at=CASE WHEN state='leased' OR (NOT (streaming AND NOT $3) AND state IN ('queued','failed')) THEN completed_at ELSE NULL END,
updated_at=$5 WHERE id=$1`, value.ID, value.Text, value.Streaming, revision+1, now, event, session, view)
	if err != nil {
		return fmt.Errorf("update bot reply snapshot: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return ErrConflict
	}
	return nil
}

func insertFollowup(ctx context.Context, tx pgx.Tx, value Job, now time.Time) error {
	if err := lockBotChatWrite(ctx, tx, value.Event.Provider, value.Event.TenantID, value.Event.ChatID); err != nil {
		return err
	}
	if value.Execution == nil {
		return ErrConflict
	}
	event, err := json.Marshal(value.Event)
	if err != nil {
		return fmt.Errorf("encode poll event: %w", err)
	}
	var snapshot, execution []byte
	if value.Snapshot != nil {
		snapshot, err = json.Marshal(value.Snapshot)
		if err != nil {
			return fmt.Errorf("encode poll snapshot: %w", err)
		}
	}
	execution, err = json.Marshal(value.Execution)
	if err != nil {
		return fmt.Errorf("encode poll execution: %w", err)
	}
	_, err = tx.Exec(ctx, `INSERT INTO lark_bot_jobs(id,provider,tenant_id,chat_id,sender_id,event,snapshot,execution,reply_to,threaded,state,available_at,created_at,updated_at)
VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,'queued',$11,$12,$12) ON CONFLICT(id) DO NOTHING`, value.ID, value.Event.Provider, value.Event.TenantID, value.Event.ChatID, value.Event.SenderID, event, snapshot, execution, value.ReplyTo, value.Threaded, now, now)
	if err != nil {
		return fmt.Errorf("enqueue poll job: %w", err)
	}
	return nil
}

func scanJob(row pgx.Row) (Job, error) {
	var value Job
	var event, snapshot, execution []byte
	if err := row.Scan(&value.ID, &event, &snapshot, &execution, &value.ReplyTo, &value.Threaded, &value.Attempts, &value.LeaseToken); err != nil {
		return Job{}, err
	}
	if err := json.Unmarshal(event, &value.Event); err != nil {
		return Job{}, err
	}
	if len(snapshot) > 0 {
		value.Snapshot = &Session{}
		if err := json.Unmarshal(snapshot, value.Snapshot); err != nil {
			return Job{}, err
		}
	}
	if len(execution) > 0 {
		value.Execution = &Execution{}
		if err := json.Unmarshal(execution, value.Execution); err != nil {
			return Job{}, err
		}
	}
	return value, nil
}

func scanReply(row pgx.Row) (Reply, error) {
	var value Reply
	var event, session, delivery, view []byte
	if err := row.Scan(&value.ID, &event, &session, &value.Text, &value.ReplyTo, &value.Threaded, &value.Attempts, &value.LeaseToken, &value.Streaming, &value.Revision, &delivery, &value.ExternalMessageID, &view, &value.PlainText); err != nil {
		return Reply{}, err
	}
	if err := json.Unmarshal(event, &value.Event); err != nil {
		return Reply{}, err
	}
	if len(session) > 0 {
		value.Session = &Session{}
		if err := json.Unmarshal(session, value.Session); err != nil {
			return Reply{}, err
		}
	}
	if len(view) > 0 {
		if err := json.Unmarshal(view, &value.View); err != nil {
			return Reply{}, err
		}
	}
	value.Delivery = append(json.RawMessage(nil), delivery...)
	return value, nil
}

func digest(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func bounded(value string) string {
	if len(value) <= 2000 {
		return value
	}
	return value[:2000]
}

func jsonEquivalent(a, b []byte) bool {
	var left, right any
	if len(a) == 0 || len(b) == 0 {
		return len(a) == len(b)
	}
	if json.Unmarshal(a, &left) != nil || json.Unmarshal(b, &right) != nil {
		return false
	}
	x, _ := json.Marshal(left)
	y, _ := json.Marshal(right)
	return string(x) == string(y)
}

// HasControlReceipt 只检查已原子入队的回调收据；调用方必须先重新核验身份与原消息。
func (s *PostgresStore) HasControlReceipt(ctx context.Context, eventID string) (bool, error) {
	var exists bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM lark_bot_events e JOIN lark_bot_jobs j ON j.event_id=e.event_id WHERE e.event_id=$1)`, eventID).Scan(&exists)
	return exists, err
}
