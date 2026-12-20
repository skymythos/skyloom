package flowdesign

import (
	"context"
	"encoding/hex"
	"regexp"
	"strings"

	flowregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow"
	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type PromoteRequest struct {
	WorkspaceID      string `json:"workspaceId"`
	TaskID           string `json:"taskId"`
	Revision         uint64 `json:"revision"`
	ExpectedSHA256   string `json:"expectedSha256"`
	Name             string `json:"name"`
	Title            string `json:"title"`
	Description      string `json:"description,omitempty"`
	ExpectedRevision uint64 `json:"expectedRevision"`
	BaseVersion      string `json:"baseVersion,omitempty"`
}

// GeneratedPromoter 只将已审批任务快照晋升成资产草稿，不赋予发布 Release 的权限。
type GeneratedPromoter interface {
	PromoteGenerated(context.Context, PromoteRequest) (flowregistry.Definition, error)
}

// GeneratedSource 是资产编写所需的最小来源端口；审批、摘要及任务快照状态由规划权威校验。
type GeneratedSource interface {
	ApprovedWorkNodes(context.Context, string, string, uint64, string) ([]flowspec.WorkNode, error)
}

// TransactionalGeneratedSource 在同一数据库事务中锁定并验证晋升来源。
type TransactionalGeneratedSource interface {
	ApprovedWorkNodesTx(context.Context, pgx.Tx, string, string, uint64, string) ([]flowspec.WorkNode, error)
}

type Promotion struct {
	flows     flowregistry.Service
	snapshots GeneratedSource
}

func NewPromotion(flows flowregistry.Service, snapshots GeneratedSource) *Promotion {
	return &Promotion{flows: flows, snapshots: snapshots}
}

// PromoteGenerated 校验不可变来源后保存草稿；相同目标 revision CAS 仍由资产权威仲裁。
func (p *Promotion) PromoteGenerated(ctx context.Context, request PromoteRequest) (flowregistry.Definition, error) {
	if p == nil || p.flows == nil || p.snapshots == nil || !validPromotion(request) {
		return flowregistry.Definition{}, flowregistry.ErrInvalid
	}
	nodes, err := p.snapshots.ApprovedWorkNodes(ctx, request.WorkspaceID, request.TaskID, request.Revision, request.ExpectedSHA256)
	if err != nil {
		return flowregistry.Definition{}, err
	}
	return p.flows.SaveDraft(ctx, flowregistry.SaveDraftRequest{SaveCurrent: true, WorkspaceID: request.WorkspaceID, Name: request.Name, ExpectedRevision: request.ExpectedRevision, BaseVersion: request.BaseVersion, Spec: flowregistry.Spec{Title: strings.TrimSpace(request.Title), Description: strings.TrimSpace(request.Description), WorkNodes: nodes}})
}

// PostgresPromotion 拥有跨快照与草稿的本地事务，不让 HTTP 拼装提交步骤。
type PostgresPromotion struct {
	pool      *pgxpool.Pool
	flows     *flowregistry.PostgresRepository
	snapshots TransactionalGeneratedSource
}

func NewPostgresPromotion(pool *pgxpool.Pool, flows *flowregistry.PostgresRepository, snapshots TransactionalGeneratedSource) *PostgresPromotion {
	return &PostgresPromotion{pool: pool, flows: flows, snapshots: snapshots}
}

// PromoteGenerated 保留原有单事务：锁定快照并验证审批、CAS 写草稿、一起提交。
// 未审批或目标修订冲突时回滚；完整内容在同一事务中保存可供引用的不可变快照。
func (p *PostgresPromotion) PromoteGenerated(ctx context.Context, request PromoteRequest) (flowregistry.Definition, error) {
	if p == nil || p.pool == nil || p.flows == nil || p.snapshots == nil || !validPromotion(request) {
		return flowregistry.Definition{}, flowregistry.ErrInvalid
	}
	tx, err := p.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return flowregistry.Definition{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	nodes, err := p.snapshots.ApprovedWorkNodesTx(ctx, tx, request.WorkspaceID, request.TaskID, request.Revision, request.ExpectedSHA256)
	if err != nil {
		return flowregistry.Definition{}, err
	}
	definition, err := p.flows.SaveDraftTx(ctx, tx, flowregistry.SaveDraftRequest{SaveCurrent: true, WorkspaceID: request.WorkspaceID, Name: request.Name, ExpectedRevision: request.ExpectedRevision, BaseVersion: request.BaseVersion, Spec: flowregistry.Spec{Title: strings.TrimSpace(request.Title), Description: strings.TrimSpace(request.Description), WorkNodes: nodes}})
	if err != nil {
		return flowregistry.Definition{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return flowregistry.Definition{}, err
	}
	return definition, nil
}

var promotionNamePattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)

func validPromotion(request PromoteRequest) bool {
	if request.WorkspaceID == "" || request.TaskID == "" || request.Revision == 0 || !promotionNamePattern.MatchString(request.Name) || strings.TrimSpace(request.Title) == "" || len(request.ExpectedSHA256) != 64 {
		return false
	}
	_, err := hex.DecodeString(request.ExpectedSHA256)
	return err == nil
}
