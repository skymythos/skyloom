package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	groups "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupmaterials"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/nativereport"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	"github.com/jackc/pgx/v5"
)

func (r *workReports) bindMaterials(ctx context.Context, p iam.Principal, root collaborationrun.Root, turn string) error {
	if !r.usesGroupMaterials(root) {
		return nil
	}
	var execution, group string
	err := r.store.Pool.QueryRow(ctx, `SELECT id,group_id FROM fusion_group_executions WHERE owner_id=$1 AND workspace_id=$2 AND conversation_id=$3 AND turn_id=$4 AND state IN ('accepted','replied')`, p.SubjectID, root.WorkspaceID, root.ConversationID, turn).Scan(&execution, &group)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if group != root.Audience.ID {
		return nativereport.ErrForbidden
	}
	summary, err := r.materials.Summary(ctx, execution)
	if err != nil {
		return err
	}
	scope, err := r.scope(ctx, p, root)
	if err != nil {
		return err
	}
	summary, err = r.preserveMaterialDecision(ctx, root.ID, summary)
	if err != nil {
		return err
	}
	if summary != nil {
		scope.MaterialInputID, scope.MaterialDigest, scope.MaterialRevision = summary.InputID, summary.Digest, summary.Revision
	}
	if err = r.authorizeSource(ctx, scope); err != nil {
		return err
	}
	return r.store.BindMaterials(ctx, scope, summary)
}

// 后续材料可能来自新的群执行；其原安装也需复验，不能仅凭最初 Work 的授权读取缓存。
func (r *workReports) authorizeMaterialSource(ctx context.Context, s nativereport.Scope) error {
	if s.MaterialInputID == "" {
		return nil
	}
	if found, err := r.authorizeIntakeMaterial(ctx, s); found || err != nil {
		return err
	}
	root, err := r.auto.repo.GetRoot(ctx, s.RootID)
	if err != nil {
		return err
	}
	var execution, digest string
	current := s
	err = r.store.Pool.QueryRow(ctx, `SELECT e.id,e.topic_id,e.snapshot_id,e.cutoff_seq,m.summary->>'digest' FROM fusion_group_material_inputs m JOIN fusion_group_executions e ON e.id=m.execution_id WHERE m.id=$1 AND m.owner_id=$2 AND m.workspace_id=$3 AND m.conversation_id=$4 AND e.group_id=$5 AND e.employee_id=$6 AND m.state='ready' AND e.state IN ('accepted','replied')`, s.MaterialInputID, s.OwnerID, s.WorkspaceID, root.ConversationID, s.GroupID, s.EmployeeID).Scan(&execution, &current.TopicID, &current.SnapshotID, &current.CutoffSeq, &digest)
	if err != nil {
		return err
	}
	if digest != s.MaterialDigest {
		return nativereport.ErrConflict
	}
	_, current.InvocationID, err = r.source(ctx, execution)
	if err != nil {
		return err
	}
	current.MaterialInputID, current.MaterialDigest = "", ""
	return r.authorizeSource(ctx, current)
}

func (r *workReports) scopeMaterials(ctx context.Context, s *nativereport.Scope) error {
	materials, err := r.store.Materials(ctx, s.RootID, s.RequirementRevision)
	if err != nil {
		return err
	}
	s.MaterialInputID, s.MaterialDigest = "", ""
	s.MaterialRevision = 0
	if materials != nil {
		s.MaterialInputID, s.MaterialDigest = materials.InputID, materials.Digest
		s.MaterialRevision = materials.Revision
	}
	return nil
}

func workMaterialText(v *gc.MaterialSummary) string {
	if v == nil {
		return ""
	}
	text := fmt.Sprintf("材料 v%d · 材料 %d 份：可用 %d，部分解析 %d，失败 %d\n", v.Revision, v.Total, v.Ready, v.Partial, v.Failed)
	var details strings.Builder
	for _, s := range v.Sources {
		if s.FailureCode != "" {
			fmt.Fprintf(&details, "材料 %s：%s\n", publicWorkLabel(s.ID), groupmaterials.FailureLabel(s.FailureCode))
		}
	}
	return text + details.String()
}

func (r *workReports) scopeForRequirement(ctx context.Context, p iam.Principal, root collaborationrun.Root, revision int64) (nativereport.Scope, error) {
	current, err := r.scope(ctx, p, root)
	if err != nil {
		return current, err
	}
	current.RequirementRevision = revision
	err = r.scopeMaterials(ctx, &current)
	return current, err
}

func (r *workReports) preserveMaterialDecision(ctx context.Context, root string, summary *gc.MaterialSummary) (*gc.MaterialSummary, error) {
	if summary == nil {
		return nil, nil
	}
	current, err := r.store.MaterialByInput(ctx, root, summary.InputID)
	if err != nil {
		return nil, err
	}
	if current != nil {
		return current, nil
	}
	return summary, nil
}

func (r *workReports) usesGroupMaterials(root collaborationrun.Root) bool {
	return root.Audience.Kind == "group" && r.materials != nil
}

func (r *workReports) reconcileCardsBounded(ctx context.Context) {
	call, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := r.reconcileCards(call); err != nil && ctx.Err() == nil {
		slog.Debug("Lark work cards remain pending")
	}
}

func (r *workReports) scopeFixedMaterials(ctx context.Context, current *nativereport.Scope, frozen nativereport.Scope) error {
	current.MaterialInputID, current.MaterialDigest, current.MaterialRevision = "", "", 0
	if frozen.MaterialInputID == "" {
		return nil
	}
	v, err := r.store.MaterialByInput(ctx, frozen.RootID, frozen.MaterialInputID)
	if err != nil {
		return err
	}
	if v == nil || v.Digest != frozen.MaterialDigest {
		return nativereport.ErrConflict
	}
	if v.State != "" && v.State != "ready" {
		return nativereport.ErrConflict
	}
	if frozen.MaterialRevision != 0 && frozen.MaterialRevision != v.Revision {
		return nativereport.ErrConflict
	}
	current.MaterialInputID, current.MaterialDigest, current.MaterialRevision = frozen.MaterialInputID, frozen.MaterialDigest, frozen.MaterialRevision
	return nil
}

// 尚未提交时撤回/过期必须等待重新处理；已保存报告仍保持原内容，不能使用旧缓存继续新读取。
func (r *workReports) invalidateIntake(ctx context.Context, execution, input string, cause error) error {
	var failure *groupmaterials.SourceFailure
	if !errors.Is(cause, groupmaterials.ErrSourceUnavailable) && !errors.Is(cause, groupmaterials.ErrExpired) {
		return cause
	}
	_ = errors.As(cause, &failure)
	tx, err := r.store.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var root string
	err = tx.QueryRow(ctx, `UPDATE fusion_work_intakes SET phase='waiting_input',updated_at=now() WHERE execution_id=$1 AND material_input_id=$2 AND phase='ready' RETURNING root_id`, execution, input).Scan(&root)
	if err != nil {
		return cause
	}
	var raw []byte
	err = tx.QueryRow(ctx, `SELECT summary FROM fusion_work_material_versions WHERE root_id=$1 AND input_id=$2 FOR UPDATE`, root, input).Scan(&raw)
	if err != nil {
		return err
	}
	raw, err = invalidMaterialSummary(raw, failure)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE fusion_work_material_versions SET summary=$3 WHERE root_id=$1 AND input_id=$2`, root, input, raw)
	if err != nil {
		return err
	}
	if err = tx.Commit(ctx); err != nil {
		return err
	}
	return cause
}

func invalidMaterialSummary(raw []byte, failure *groupmaterials.SourceFailure) ([]byte, error) {
	var summary gc.MaterialSummary
	if json.Unmarshal(raw, &summary) != nil {
		return nil, nativereport.ErrInvalid
	}
	summary.State = "waiting_input"
	if failure != nil {
		for i := range summary.Sources {
			if summary.Sources[i].ID == failure.ID {
				summary.Sources[i].State = "failed"
				summary.Sources[i].FailureCode = "source_unavailable"
			}
		}
	}
	summary.Ready, summary.Partial, summary.Failed = 0, 0, 0
	for _, s := range summary.Sources {
		switch s.State {
		case "ready":
			summary.Ready++
		case "partial":
			summary.Partial++
		case "failed":
			summary.Failed++
		}
	}
	return json.Marshal(summary)
}

// 旧角色来源没有区域审计字段；从仍匹配原绑定的活跃连接恢复，不能猜成全球区。
func (r *workReports) sourceAPIDomain(_ context.Context, s groups.InvocationSource) (string, error) {
	if s.Issuer != "" {
		return s.Issuer, nil
	}
	if s.ManagedAgentID != "" {
		return "", nativereport.ErrForbidden
	}
	provider := s.Provider
	if provider == "" {
		provider = "lark"
	}
	if !imgateway.IsLarkProvider(provider) {
		return "", nil
	}
	return larkAPIDomain("", provider), nil
}

// 文档区域由原安装冻结，不能让模型或 MCP 地址选择另一企业区域。
func reportRegionalConfiguration(raw json.RawMessage, domain string) (json.RawMessage, error) {
	if domain == "" {
		domain = "https://open.larksuite.com"
	}
	if domain != "https://open.larksuite.com" && domain != "https://open.feishu.cn" {
		return nil, nativereport.ErrInvalid
	}
	var config struct {
		Servers map[string]reportMCPServer `json:"mcpServers"`
	}
	if json.Unmarshal(raw, &config) != nil || len(config.Servers) != 1 {
		return nil, nativereport.ErrInvalid
	}
	for key, server := range config.Servers {
		u, err := url.Parse(server.URL)
		if err != nil {
			return nil, nativereport.ErrInvalid
		}
		q := u.Query()
		q.Set("domain", domain)
		u.RawQuery = q.Encode()
		server.URL = u.String()
		config.Servers[key] = server
	}
	return json.Marshal(config)
}
