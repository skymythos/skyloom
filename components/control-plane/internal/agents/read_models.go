package agentsservice

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

// 本文件是 Console 列表页的读取模型：流程摘要和分页的运行列表。
// 它们用固定数量的查询读取，不返回提示词等定义正文。

// MaxRunPage 是一页运行列表的最大条数，也是默认条数。
const MaxRunPage = 200

// runStatuses 是运行列表可以按状态过滤的值。
var runStatuses = []string{"queued", "running", automation.StatusWaiting, "canceling", "succeeded", "failed", "canceled"}

// FlowOverview 是流程列表的一行：草稿的名称、状态和触发方式，最新发布的版本和最近一次正式运行。
// 没有发布或没有正式运行时，对应字段为 null。试运行不算正式运行。
// 草稿没有触发方式时 Trigger 为 null；旧草稿没有保存时间时省略 UpdatedAt。
type FlowOverview struct {
	ID                string              `json:"id"`
	Name              string              `json:"name"`
	Description       string              `json:"description"`
	Paused            bool                `json:"paused"`
	DraftRevision     uint64              `json:"draftRevision"`
	CreatedBy         string              `json:"createdBy,omitempty"`
	UpdatedAt         *time.Time          `json:"updatedAt,omitempty"`
	Trigger           *automation.Trigger `json:"trigger"`
	PublishedRevision *uint64             `json:"publishedRevision"`
	PublishedAt       *time.Time          `json:"publishedAt"`
	LastRun           *FlowLastRun        `json:"lastRun"`
	Statistics        FlowStatistics      `json:"statistics"`
}

// FlowStatistics 统计全部正式运行；成功率由 succeededRuns / completedRuns 计算。
// CostKnown=false 时 CostMicros 只是保留期内已确认的费用小计。
type FlowStatistics struct {
	TotalRuns     int64 `json:"totalRuns"`
	CompletedRuns int64 `json:"completedRuns"`
	SucceededRuns int64 `json:"succeededRuns"`
	CostMicros    int64 `json:"costMicros"`
	CostKnown     bool  `json:"costKnown"`
}

// FlowLastRun 是一个流程最近一次正式运行。
type FlowLastRun struct {
	ID        string    `json:"id"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"createdAt"`
}

// RunCursor 是运行列表的位置：上一页最后一项的 createdAt 原文和 ID。
type RunCursor struct {
	CreatedAt string `json:"c"`
	ID        string `json:"i"`
}

// RunQuery 选择运行列表的一页。零值的 DefinitionID 和 Statuses 不过滤；
// Limit 为 0 时取 MaxRunPage，小于 0 或大于 MaxRunPage 时返回 ErrInvalid；Before 为 nil 时从最新的运行开始。
type RunQuery struct {
	WorkspaceID          string
	DefinitionID         string
	AllowedDefinitionIDs []string
	Statuses             []string
	Limit                int
	Before               *RunCursor
}

// RunPage 是运行列表的一页，新的在前。NextCursor 为空表示没有更多运行。
type RunPage struct {
	Runs       []RunListItem
	NextCursor string
}

// RunListItem 是运行列表的一项：不带节点和输入的 Run，加上结论。
type RunListItem struct {
	automation.Run
	// ConclusionText 是列表结论文本。失败或取消时为 nil，页面改用失败原因。
	// 其他状态与 Console 的 conclusionText 相同：成功节点中
	// output.result 是字符串、finishedAt（按毫秒）最晚的节点，时间相同时取 id 较大者。
	// 没有这样的节点时为 nil。
	ConclusionText *string `json:"conclusion"`
}

// EncodeRunCursor 把位置编码为不透明的游标。
func EncodeRunCursor(cursor RunCursor) string {
	raw, _ := json.Marshal(cursor)
	return base64.RawURLEncoding.EncodeToString(raw)
}

// ParseRunCursor 解码 EncodeRunCursor 的结果。空字符串返回 nil；格式错误返回 ErrInvalid。
func ParseRunCursor(value string) (*RunCursor, error) {
	if value == "" {
		return nil, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid cursor", ErrInvalid)
	}
	var cursor RunCursor
	if json.Unmarshal(raw, &cursor) != nil || cursor.CreatedAt == "" || cursor.ID == "" {
		return nil, fmt.Errorf("%w: invalid cursor", ErrInvalid)
	}
	return &cursor, nil
}

// normalize 检查过滤条件并补上默认条数。
func (q RunQuery) normalize() (RunQuery, error) {
	q.DefinitionID = strings.TrimSpace(q.DefinitionID)
	if len(q.DefinitionID) > 100 {
		return q, fmt.Errorf("%w: invalid definitionId", ErrInvalid)
	}
	for _, status := range q.Statuses {
		if !slices.Contains(runStatuses, status) {
			return q, fmt.Errorf("%w: invalid status", ErrInvalid)
		}
	}
	if q.Limit < 0 || q.Limit > MaxRunPage {
		return q, fmt.Errorf("%w: invalid limit", ErrInvalid)
	}
	if q.Limit == 0 {
		q.Limit = MaxRunPage
	}
	return q, nil
}

// QueryRuns 返回 Workspace 运行列表的一页。列表项不带节点和输入，带流程名称。
func (s *Service) QueryRuns(ctx context.Context, p iam.Principal, query RunQuery) (RunPage, error) {
	if !allowed(p, query.WorkspaceID, false) {
		return RunPage{}, ErrForbidden
	}
	if s.Store == nil {
		return RunPage{}, ErrUnavailable
	}
	query, err := query.normalize()
	if err != nil {
		return RunPage{}, err
	}
	page, err := s.Store.ListRuns(ctx, query)
	if err != nil {
		return page, err
	}
	err = s.hydrateRunFacts(ctx, query.WorkspaceID, &page)
	return page, err
}

// ListFlowOverviews 列出未删除的流程摘要。权限与 ListFlows 相同。
func (s *Service) ListFlowOverviews(ctx context.Context, p iam.Principal, workspace string) ([]FlowOverview, error) {
	store, err := s.lifecycleStore(p, workspace, false)
	if err != nil {
		return nil, err
	}
	rows, err := store.ListFlowOverviews(ctx, workspace)
	if err != nil {
		return nil, err
	}
	err = s.hydrateFlowCosts(ctx, workspace, rows)
	return rows, err
}

// SaveFlow 保存草稿，并带上暂停状态和最新发布的版本号返回。
// 保存不改变这两个状态，所以保存后读取它们的当前值。读到更新的草稿版本时，
// 仍然返回本次保存的草稿和这两个状态的当前值。
func (s *Service) SaveFlow(ctx context.Context, p iam.Principal, def automation.Definition, expected uint64, conversionSource ...string) (FlowRecord, error) {
	saved, err := s.saveDefinition(ctx, p, def, expected, conversionDigest(conversionSource), validateEditingDefinition)
	if err != nil {
		return FlowRecord{}, err
	}
	record := FlowRecord{Definition: saved}
	if s.Lifecycle == nil {
		return record, nil
	}
	current, err := s.Lifecycle.GetFlow(ctx, saved.WorkspaceID, saved.ID)
	if err != nil {
		return FlowRecord{}, err
	}
	record.Paused, record.PublishedRevision = current.Paused, current.PublishedRevision
	return record, nil
}
