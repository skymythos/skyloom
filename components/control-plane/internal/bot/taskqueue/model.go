// Package taskqueue 提供正式 Task 的只读队列投影；原对象继续拥有执行、权限和交付状态。
package taskqueue

import (
	"errors"
	"strings"
	"time"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
)

// ErrInvalid 表示缺少 owner、非法分页或不受支持的列表状态。
var ErrInvalid = errors.New("invalid task queue query")

// Query 定义整个授权队列的筛选范围；Page 从 1 开始，Size 为 1–100。
type Query struct {
	WorkspaceID, Query, Status string
	Page, Size                 int
	Summary                    bool
	KnownRevision              string
}

// Valid 检查状态和分页偏移边界；Page=0 或 Status=active 均无效。
func (q Query) Valid() bool {
	if q.Summary && (q.Status != "paused" || q.Query != "") {
		return false
	}
	if strings.TrimSpace(q.WorkspaceID) == "" || q.Page < 1 || q.Size < 1 || q.Size > 100 || q.Page-1 > int(^uint(0)>>1)/q.Size {
		return false
	}
	switch q.Status {
	case "", "creating", "running", "paused", "completed", "failed", "canceled":
		return true
	default:
		return false
	}
}

// Item 保留正式 Task 的原始快照。
type Item struct {
	Source    string                 `json:"source"`
	ID        string                 `json:"id"`
	Title     string                 `json:"title"`
	Status    string                 `json:"status"`
	CreatedAt time.Time              `json:"createdAt"`
	Task      *taskcontract.Snapshot `json:"task"`
}

// Page 的 Items 和 Total 来自同一筛选及数据库快照；有效空页始终返回空数组。
type Page struct {
	SnapshotVersion string `json:"-"`
	NotModified     bool   `json:"-"`
	Items           []Item `json:"items"`
	Total           int    `json:"total"`
}
