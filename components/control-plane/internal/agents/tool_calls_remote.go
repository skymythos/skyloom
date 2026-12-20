package agentsservice

import (
	"context"
	"net/http"
	"net/url"
	"strconv"

	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

// ToolCalls 读取这个 Run 的 Worker 修订页，认证沿用 Sandbox 的短期 Bearer。
func (r *RemoteWorker) ToolCalls(ctx context.Context, workspace, id string, after uint64) (automation.ToolSyncPage, error) {
	return callJSON[automation.ToolSyncPage](ctx, r, workspace, http.MethodGet, "/automation/runs/"+url.PathEscape(id)+"/tools?workspaceId="+url.QueryEscape(workspace)+"&after="+strconv.FormatUint(after, 10), nil)
}
