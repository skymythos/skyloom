package agentshttp

import (
	"errors"
	"net/http"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

// lifecycle 处理编排的暂停、恢复和删除。三个操作都要求 Idempotency-Key。
// 操作本身是幂等的，所以重复请求得到同一结果，不需要保存键。
func (h Handler) lifecycle(w http.ResponseWriter, r *http.Request, p iam.Principal, operation string, request command) {
	if key := r.Header.Get("Idempotency-Key"); key == "" || len(key) > 200 {
		failure(w, r, agentsservice.ErrInvalid)
		return
	}
	var value any = map[string]bool{"deleted": true}
	var err error
	if operation == "definition-delete" {
		err = h.Service.DeleteFlow(r.Context(), p, request.WorkspaceID, request.DefinitionID)
	} else {
		value, err = h.Service.SetPaused(r.Context(), p, request.WorkspaceID, request.DefinitionID, operation == "definition-pause")
	}
	if err != nil {
		lifecycleFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

// lifecycleFailure 在 409 响应中返回删除冲突的代码。
func lifecycleFailure(w http.ResponseWriter, r *http.Request, err error) {
	if conflict, ok := errors.AsType[*agentsservice.FlowConflictError](err); ok {
		response.Failure(w, r, response.Fault{Status: http.StatusConflict, Code: "cowork." + conflict.Code, Info: "Cowork flow cannot be deleted.", Data: conflict})
		return
	}
	failure(w, r, err)
}
