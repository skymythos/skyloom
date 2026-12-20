package agentsservice

import (
	"context"
	"encoding/json"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

// TriggerTrial 是试运行的 Run.Trigger.Kind。
const TriggerTrial = "trial"

// trialSchema 建立试运行 revision 表。试运行不占用已发布的版本号，所以主键用摘要。
const trialSchema = `CREATE TABLE IF NOT EXISTS cowork_dag_trial_revisions(workspace_id text NOT NULL,definition_id text NOT NULL,digest text NOT NULL,body jsonb NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(workspace_id,definition_id,digest));`

// Trial 用当前草稿创建一个试运行 Run，并立即返回。步骤如下：
//  1. 用 Check 冻结当前草稿。
//  2. 环境授权与发布相同：按调用方权限解析环境并检查工作区归属。
//  3. 按摘要保存冻结的 revision，不写已发布的 revision 表。
//  4. 直接创建 Run，不经过事件队列，所以没有忙时检查。
//
// 试运行不冻结 DeliverTo，也不写 cowork.run.completed 事件，所以不发送通知。
func (s *Service) Trial(ctx context.Context, p iam.Principal, workspace, id string, inputs map[string]any, key string) (automation.Run, error) {
	return s.TrialScoped(ctx, p, workspace, id, inputs, nil, key)
}

// TrialScoped 用当前草稿的完整编排或指定作用域（单步/含上游子图）创建试运行 Run。
func (s *Service) TrialScoped(ctx context.Context, p iam.Principal, workspace, id string, inputs map[string]any, scope *TrialScope, key string) (automation.Run, error) {
	if !allowed(p, workspace, true) {
		return automation.Run{}, ErrForbidden
	}
	if key == "" || len(key) > 200 {
		return automation.Run{}, ErrInvalid
	}
	if s.Workers == nil || s.Resolve == nil {
		return automation.Run{}, ErrUnavailable
	}
	revision, scopedInputs, err := s.trialScopedRevision(ctx, p, workspace, id, inputs, scope)
	if err != nil {
		return automation.Run{}, err
	}
	run, err := s.newRun(ctx, p, revision, scopedInputs, nil)
	if err != nil {
		return automation.Run{}, err
	}
	run.Trial = true
	run.Notifications = nil
	run.Trigger = &automation.RunTrigger{Kind: TriggerTrial}
	return s.Store.CreateRun(ctx, run, key, requestDigest(run, revision.Definition))
}

// trialScopedRevision 读取当前草稿，按作用域裁剪并复核环境授权，冻结并保存试运行的 revision。
func (s *Service) trialScopedRevision(ctx context.Context, p iam.Principal, workspace, id string, inputs map[string]any, scope *TrialScope) (automation.Revision, map[string]any, error) {
	def, err := s.Store.GetDefinition(ctx, workspace, id)
	if err != nil {
		return automation.Revision{}, nil, err
	}
	scopedDef, scopedInputs, err := applyTrialScope(def, inputs, scope)
	if err != nil {
		return automation.Revision{}, nil, err
	}
	revision, err := s.compileDefinition(ctx, p, scopedDef)
	if err != nil {
		return automation.Revision{}, nil, err
	}
	return revision, scopedInputs, s.Store.SaveTrialRevision(ctx, revision)
}

// revisionFor 返回 Run 冻结的 revision。试运行从试运行表按摘要读取。
func (s *Service) revisionFor(ctx context.Context, run automation.Run) (automation.Revision, error) {
	if run.Trial {
		return s.Store.GetTrialRevision(ctx, run.WorkspaceID, run.DefinitionID, run.Digest)
	}
	return s.Store.GetRevision(ctx, run.WorkspaceID, run.DefinitionID, run.Revision)
}

// trialEvent 报告事件是否来自试运行。试运行的事件不投递，也不触发订阅。
func trialEvent(e automation.Event) bool {
	trial, _ := e.Data["trial"].(bool)
	return trial
}

// routable 报告事件是否可以触发订阅：事件深度没有达到上限，并且不是试运行的事件。
func routable(e automation.Event) bool {
	return e.Depth < maxEventDepth && !trialEvent(e)
}

// markTrial 在试运行的 Run 事件数据中加入 trial=true。
func markTrial(data map[string]any, run automation.Run) {
	if run.Trial {
		data["trial"] = true
	}
}

// SaveTrialRevision 保存试运行冻结的 revision。相同摘要的内容相同，所以重复保存不报错。
func (s PostgresStore) SaveTrialRevision(ctx context.Context, revision automation.Revision) error {
	raw, err := json.Marshal(revision)
	if err != nil {
		return err
	}
	def := revision.Definition
	_, err = s.Pool.Exec(ctx, `INSERT INTO cowork_dag_trial_revisions(workspace_id,definition_id,digest,body) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`, def.WorkspaceID, def.ID, revision.Digest, raw)
	return err
}

// GetTrialRevision 按摘要读取试运行的 revision。没有行时返回 ErrNotFound。
func (s PostgresStore) GetTrialRevision(ctx context.Context, workspace, id, digest string) (automation.Revision, error) {
	return readJSON[automation.Revision](s.Pool.QueryRow(ctx, trialRevisionQuery, workspace, id, digest))
}

// trialRevisionQuery 按摘要读取试运行的 revision。
const trialRevisionQuery = `SELECT body FROM cowork_dag_trial_revisions WHERE workspace_id=$1 AND definition_id=$2 AND digest=$3`
