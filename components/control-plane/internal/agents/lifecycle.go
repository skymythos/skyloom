package agentsservice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/jackc/pgx/v5"
)

// 编排的暂停状态和删除时间是定义行的两个独立列。它们不进入合同，也不进入摘要，
// 所以 Save、Freeze 和已发布的 revision 都不读写它们。

// 编排不能删除的原因。它们是稳定的机器码。
const (
	CodeFlowActive = "flow_active"
)

// FlowRecord 是编排列表和读取接口返回的定义草稿，带有暂停状态。
type FlowRecord struct {
	ConversionPreview *FlowConversionPreview `json:"conversionPreview,omitempty"`
	automation.Definition
	Paused bool `json:"paused"`
	// PublishedRevision 是最新发布的版本号；从未发布时为 null。
	PublishedRevision *uint64 `json:"publishedRevision"`
}

func (r FlowRecord) MarshalJSON() ([]byte, error) {
	definition, err := json.Marshal(r.Definition)
	if err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(definition, &fields); err != nil {
		return nil, err
	}
	fields["paused"], err = json.Marshal(r.Paused)
	if err != nil {
		return nil, err
	}
	fields["publishedRevision"], err = json.Marshal(r.PublishedRevision)
	if err != nil {
		return nil, err
	}
	if r.ConversionPreview != nil {
		raw, err := json.Marshal(r.ConversionPreview)
		if err != nil {
			return nil, err
		}
		fields["conversionPreview"] = raw
	}
	return json.Marshal(fields)
}

// FlowConflictError 说明编排为什么不能删除。它包装 ErrConflict。
type FlowConflictError struct {
	Code string `json:"code"`
}

func (e *FlowConflictError) Error() string { return "Cowork flow cannot be deleted: " + e.Code }
func (e *FlowConflictError) Unwrap() error { return ErrConflict }

// LifecycleStore 读写编排的暂停状态和删除墓碑。PostgresStore 实现它。
type LifecycleStore interface {
	ListFlows(ctx context.Context, workspace string) ([]FlowRecord, error)
	// ListFlowOverviews 用一条查询返回未删除流程的摘要，按 ID 排序。
	ListFlowOverviews(ctx context.Context, workspace string) ([]FlowOverview, error)
	GetFlow(ctx context.Context, workspace, id string) (FlowRecord, error)
	SetPaused(ctx context.Context, workspace, id string, paused bool) error
	DeleteFlow(ctx context.Context, workspace, id string) error
}

func (s *Service) lifecycleStore(p iam.Principal, workspace string, write bool) (LifecycleStore, error) {
	if !allowed(p, workspace, write) {
		return nil, ErrForbidden
	}
	if s.Lifecycle == nil {
		return nil, ErrUnavailable
	}
	return s.Lifecycle, nil
}

// ListFlows 列出未删除的编排和它们的暂停状态。
func (s *Service) ListFlows(ctx context.Context, p iam.Principal, workspace string) ([]FlowRecord, error) {
	store, err := s.lifecycleStore(p, workspace, false)
	if err != nil {
		return nil, err
	}
	return store.ListFlows(ctx, workspace)
}

// GetFlow 读取一个未删除的编排和它的暂停状态。
func (s *Service) GetFlow(ctx context.Context, p iam.Principal, workspace, id string) (FlowRecord, error) {
	store, err := s.lifecycleStore(p, workspace, false)
	if err != nil {
		return FlowRecord{}, err
	}
	return store.GetFlow(ctx, workspace, id)
}

// SetPaused 暂停或恢复编排的全部触发器。手动运行不受暂停影响。
// 恢复已发布的 event 编排前重新检查触发入口：暂停期间 Connector 可能已禁用或配置
// 验证已因根密钥轮换失效。从未发布的草稿没有可运行快照，恢复只改暂停标记。
func (s *Service) SetPaused(ctx context.Context, p iam.Principal, workspace, id string, paused bool) (FlowRecord, error) {
	store, err := s.lifecycleStore(p, workspace, true)
	if err != nil {
		return FlowRecord{}, err
	}
	if !paused {
		if err = s.checkFlowResume(ctx, workspace, id); err != nil {
			return FlowRecord{}, err
		}
	}
	if err = store.SetPaused(ctx, workspace, id, paused); err != nil {
		return FlowRecord{}, err
	}
	return store.GetFlow(ctx, workspace, id)
}

// checkFlowResume 读取最新发布版本并复用发布前检查。LatestRevision 返回
// ErrNotFound 表示从未发布，恢复空白草稿是允许的；其它错误原样返回。
func (s *Service) checkFlowResume(ctx context.Context, workspace, id string) error {
	if s.Store == nil {
		return ErrUnavailable
	}
	revision, err := s.Store.LatestRevision(ctx, workspace, id)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	return s.checkFlowTrigger(ctx, revision.Definition)
}

// DeleteFlow 删除编排并停用它的触发器。已发布的 revision 和历史 Run 保留。
func (s *Service) DeleteFlow(ctx context.Context, p iam.Principal, workspace, id string) error {
	scope := iam.DeleteScopeFor(ctx, workspace)
	if p.SubjectID == "" || !p.CanAccessWorkspace(workspace) || (!p.CanWriteWorkspace(workspace) && scope == iam.DeleteScopeNone) {
		return ErrForbidden
	}
	if s.Lifecycle == nil {
		return ErrUnavailable
	}
	if scope == iam.DeleteScopeOwn {
		current, err := s.Lifecycle.GetFlow(ctx, workspace, id)
		if err != nil {
			return err
		}
		if current.CreatedBy == "" || current.CreatedBy != p.SubjectID {
			return ErrForbidden
		}
	}
	return s.Lifecycle.DeleteFlow(ctx, workspace, id)
}

// flowRecordColumn 把暂停状态和最新发布的版本号并入定义正文。
const flowRecordColumn = `d.body || jsonb_build_object('paused',d.paused,'publishedRevision',(SELECT max(v.revision) FROM cowork_dag_revisions v WHERE v.workspace_id=d.workspace_id AND v.definition_id=d.id))`

// ListFlows 只返回未删除的定义行。
func (s PostgresStore) ListFlows(ctx context.Context, workspace string) ([]FlowRecord, error) {
	rows, err := s.Pool.Query(ctx, `SELECT `+flowRecordColumn+` FROM cowork_dag_definitions d WHERE d.workspace_id=$1 AND d.deleted_at IS NULL ORDER BY d.id`, workspace)
	if err != nil {
		return nil, err
	}
	return listJSON[FlowRecord](rows)
}

// GetFlow 对已删除的定义返回 ErrNotFound。
func (s PostgresStore) GetFlow(ctx context.Context, workspace, id string) (FlowRecord, error) {
	return readJSON[FlowRecord](s.Pool.QueryRow(ctx, `SELECT `+flowRecordColumn+` FROM cowork_dag_definitions d WHERE d.workspace_id=$1 AND d.id=$2 AND d.deleted_at IS NULL`, workspace, id))
}

// SetPaused 只改 paused 列。只有已发布的定义可以暂停；恢复没有这个限制。
func (s PostgresStore) SetPaused(ctx context.Context, workspace, id string, paused bool) error {
	tag, err := s.Pool.Exec(ctx, `UPDATE cowork_dag_definitions d SET paused=$3 WHERE workspace_id=$1 AND id=$2 AND deleted_at IS NULL
 AND (NOT $3 OR EXISTS(SELECT 1 FROM cowork_dag_revisions r WHERE r.workspace_id=d.workspace_id AND r.definition_id=d.id))`, workspace, id, paused)
	if err != nil || tag.RowsAffected() == 1 {
		return err
	}
	if _, err = s.GetFlow(ctx, workspace, id); err != nil {
		return err
	}
	return fmt.Errorf("%w: flow_not_published", ErrInvalid)
}

// DeleteFlow 在一个事务中写入墓碑、停用订阅并取消待准入的路由。
// 它持有准入使用的同一个 advisory lock，所以不会与正在创建的 Run 交错。
// 重复删除是幂等的。
func (s PostgresStore) DeleteFlow(ctx context.Context, workspace, id string) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var deleted bool
	err = tx.QueryRow(ctx, `SELECT deleted_at IS NOT NULL FROM cowork_dag_definitions WHERE workspace_id=$1 AND id=$2 FOR UPDATE`, workspace, id).Scan(&deleted)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil || deleted {
		return err
	}
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, workspace+":"+id); err != nil {
		return err
	}
	if err = flowDeletable(ctx, tx, workspace, id); err != nil {
		return err
	}
	if err = tombstoneFlow(ctx, tx, workspace, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// flowDeletable 拒绝删除有未结束 Run 的编排。waiting 的 Run 也算未结束，
// 因为批准后它会继续执行。
func flowDeletable(ctx context.Context, tx pgx.Tx, workspace, id string) error {
	var active bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM cowork_dag_runs WHERE workspace_id=$1 AND body->>'definitionId'=$2 AND status IN ('queued','running','canceling','waiting'))`, workspace, id).Scan(&active); err != nil {
		return err
	}
	if active {
		return &FlowConflictError{Code: CodeFlowActive}
	}
	return nil
}

// tombstoneFlow 写入删除时间，停用该定义的全部订阅并递增代次，
// 再把待准入的路由记为 canceled/definition_deleted。
func tombstoneFlow(ctx context.Context, tx pgx.Tx, workspace, id string) error {
	if _, err := tx.Exec(ctx, `UPDATE cowork_dag_definitions SET deleted_at=now() WHERE workspace_id=$1 AND id=$2`, workspace, id); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE cowork_event_subscriptions SET generation=generation+1,body=body || jsonb_build_object('enabled',false,'generation',generation+1) WHERE workspace_id=$1 AND body->>'definitionId'=$2`, workspace, id); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `UPDATE cowork_event_routes SET status='canceled',failure='definition_deleted' WHERE workspace_id=$1 AND status='pending' AND target->>'definitionId'=$2`, workspace, id)
	return err
}

type flowRestoreRequest struct {
	workspace, definition, actor, key, kind string
	expected, source                        uint64
}

func (r flowRestoreRequest) digest() string {
	return hashValue([]uint64{r.expected, r.source})
}

type flowRestoreStore interface {
	restoreFlowRevision(context.Context, flowRestoreRequest, automation.Revision) (automation.Revision, error)
}

func (s *Service) RestoreFlowRevision(ctx context.Context, p iam.Principal, workspace, id string, expected, source uint64, key string) (automation.Revision, error) {
	if !allowed(p, workspace, true) {
		return automation.Revision{}, ErrForbidden
	}
	q := flowRestoreRequest{workspace: workspace, definition: id, actor: p.SubjectID, key: key, kind: "published", expected: expected, source: source}
	if !q.valid() {
		return automation.Revision{}, ErrInvalid
	}
	store, ok := s.Store.(flowRestoreStore)
	if !ok {
		return automation.Revision{}, ErrUnavailable
	}
	target, err := s.rollbackRevision(ctx, p, q)
	if err != nil {
		return automation.Revision{}, err
	}
	restored, err := store.restoreFlowRevision(ctx, q, target)
	return restored.AuthorView(), err
}

func (r flowRestoreRequest) valid() bool {
	return r.definition != "" && strings.TrimSpace(r.key) == r.key && r.key != "" && len(r.key) <= 200 &&
		r.expected != 0 && r.source != 0 && r.source <= r.expected
}

func (s *Service) rollbackRevision(ctx context.Context, p iam.Principal, q flowRestoreRequest) (automation.Revision, error) {
	if err := s.checkRollbackTarget(ctx, p, q); err != nil {
		return automation.Revision{}, err
	}
	target, err := s.Store.GetRevision(ctx, q.workspace, q.definition, q.source)
	if err != nil {
		return automation.Revision{}, err
	}
	if target.Definition.RunAs != p.SubjectID {
		return automation.Revision{}, managedRefusal("managed_agent_restore_requires_executor", "", ErrForbidden)
	}
	if err = s.checkConversionRoutes(ctx, target.Definition); err != nil {
		return automation.Revision{}, err
	}
	if err = s.verifyHubPlan(ctx, p, target); err != nil {
		return automation.Revision{}, err
	}
	return reissueFrozenRevision(target, q.expected+1, p.SubjectID)
}

func (s *Service) checkRollbackTarget(ctx context.Context, p iam.Principal, q flowRestoreRequest) error {
	current, err := s.Store.LatestRevision(ctx, q.workspace, q.definition)
	if err != nil {
		return err
	}
	if current.Definition.RunAs != p.SubjectID {
		return managedRefusal("managed_agent_restore_requires_executor", "", ErrForbidden)
	}
	return s.checkConversionRoutes(ctx, current.Definition)
}

func reissueFrozenRevision(revision automation.Revision, version uint64, actor string) (automation.Revision, error) {
	now := time.Now().UTC()
	execution := revision.Definition
	execution.Revision, execution.UpdatedBy, execution.UpdatedAt = version, actor, now
	var frozen automation.Revision
	var err error
	if revision.AuthorDefinition == nil {
		frozen, err = automation.Freeze(execution, revision.Capabilities)
	} else {
		author := *revision.AuthorDefinition
		author.Revision, author.UpdatedBy, author.UpdatedAt = version, actor, now
		frozen, err = automation.FreezeManaged(execution, author, revision.Capabilities)
	}
	frozen.PublishedAt = now
	return frozen, err
}

const flowRestoreReceiptSchema = `CREATE TABLE IF NOT EXISTS cowork_dag_restore_receipts(
	workspace_id text NOT NULL, definition_id text NOT NULL, actor text NOT NULL, kind text NOT NULL, command_key text NOT NULL, request_digest text NOT NULL, revision bigint NOT NULL,
	PRIMARY KEY(workspace_id,definition_id,actor,kind,command_key));`

func (s PostgresStore) restoreFlowRevision(ctx context.Context, q flowRestoreRequest, revision automation.Revision) (automation.Revision, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return automation.Revision{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err = lockManagedAgentReferences(ctx, tx, revision.Definition); err != nil {
		return automation.Revision{}, err
	}
	draft, err := readJSON[automation.Definition](tx.QueryRow(ctx, `SELECT body FROM cowork_dag_definitions
		WHERE workspace_id=$1 AND id=$2 AND deleted_at IS NULL FOR UPDATE`, q.workspace, q.definition))
	if err != nil {
		return automation.Revision{}, err
	}
	prior, found, err := flowRestoreReceipt(ctx, tx, q)
	if err != nil || found {
		return prior, err
	}
	if draft.Revision != q.expected {
		return automation.Revision{}, ErrConflict
	}
	if err := checkLatestManualCutover(ctx, tx, q); err != nil {
		return automation.Revision{}, err
	}
	if err := writeFlowRestore(ctx, tx, q, draft, revision); err != nil {
		return automation.Revision{}, err
	}
	return revision, tx.Commit(ctx)
}

func checkLatestManualCutover(ctx context.Context, tx pgx.Tx, q flowRestoreRequest) error {
	current, err := latestFlowRevisionInTx(ctx, tx, q.workspace, q.definition)
	if err != nil {
		return err
	}
	return checkManualCutoverLocked(ctx, tx, current.Definition, q.actor)
}

func flowRestoreReceipt(ctx context.Context, tx pgx.Tx, q flowRestoreRequest) (automation.Revision, bool, error) {
	revision, found, err := restoreReceiptVersion(ctx, tx, q)
	if err != nil || !found {
		return automation.Revision{}, found, err
	}
	prior, err := readJSON[automation.Revision](tx.QueryRow(ctx, `SELECT body FROM cowork_dag_revisions
		WHERE workspace_id=$1 AND definition_id=$2 AND revision=$3`, q.workspace, q.definition, revision))
	return prior, true, err
}

func restoreReceiptVersion(ctx context.Context, tx pgx.Tx, q flowRestoreRequest) (uint64, bool, error) {
	var digest string
	var revision uint64
	err := tx.QueryRow(ctx, `SELECT request_digest,revision FROM cowork_dag_restore_receipts
		WHERE workspace_id=$1 AND definition_id=$2 AND actor=$3 AND kind=$4 AND command_key=$5`, q.workspace, q.definition, q.actor, q.kind, q.key).Scan(&digest, &revision)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	if digest != q.digest() {
		return 0, true, ErrConflict
	}
	return revision, true, nil
}

func saveRestoreReceipt(ctx context.Context, tx pgx.Tx, q flowRestoreRequest, revision uint64) error {
	_, err := tx.Exec(ctx, `INSERT INTO cowork_dag_restore_receipts(workspace_id,definition_id,actor,kind,command_key,request_digest,revision)
		VALUES($1,$2,$3,$4,$5,$6,$7)`, q.workspace, q.definition, q.actor, q.kind, q.key, q.digest(), revision)
	return err
}

func writeFlowRestore(ctx context.Context, tx pgx.Tx, q flowRestoreRequest, draft automation.Definition, revision automation.Revision) error {
	draft.Revision, draft.UpdatedAt, draft.UpdatedBy = revision.Definition.Revision, revision.PublishedAt, q.actor
	if err := saveCurrentBody(ctx, tx, draft, q.expected); err != nil {
		return err
	}
	if err := insertFrozenRevision(ctx, tx, revision); err != nil {
		return err
	}
	return saveRestoreReceipt(ctx, tx, q, revision.Definition.Revision)
}
