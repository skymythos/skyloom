package agentshttp

import (
	"fmt"
	"net/http"
	"strconv"
	"time"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/flowschedule"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

// defaultPreviewRuns 是 schedule-preview 不带 count 时返回的触发次数。
const defaultPreviewRuns = 5

// schedulePreview 是 schedule-preview 的响应。
type schedulePreview struct {
	NextRuns []string `json:"nextRuns"`
}

// schedulePreview 返回定时触发接下来的触发时间。它用 CronJob 的解析器检查 Cron，
// 所以编辑页的预览与集群的触发时间一致。它不读取工作区数据，但仍然要求工作区读权限。
func (h Handler) schedulePreview(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	if _, err := authz.RequireWorkspace(r.Context(), query.Get("workspaceId")); err != nil {
		failure(w, r, agentsservice.ErrForbidden)
		return
	}
	count, err := previewCount(query.Get("count"))
	if err != nil {
		failure(w, r, err)
		return
	}
	runs, err := flowschedule.NextRuns(query.Get("cron"), query.Get("timezone"), h.now(), count)
	if err != nil {
		failure(w, r, fmt.Errorf("%w: %w", agentsservice.ErrInvalid, err))
		return
	}
	value := schedulePreview{NextRuns: make([]string, len(runs))}
	for i, run := range runs {
		value.NextRuns[i] = run.Format(time.RFC3339)
	}
	response.OK(w, r, value)
}

// previewCount 读取 count；为空时使用 defaultPreviewRuns。范围由 NextRuns 检查。
func previewCount(value string) (int, error) {
	if value == "" {
		return defaultPreviewRuns, nil
	}
	count, err := strconv.Atoi(value)
	if err != nil {
		return 0, fmt.Errorf("%w: count must be an integer", agentsservice.ErrInvalid)
	}
	return count, nil
}

// now 返回当前时间。测试设置 Now 以得到固定的结果。
func (h Handler) now() time.Time {
	if h.Now != nil {
		return h.Now()
	}
	return time.Now()
}
