package connectorevents

import (
	"net/http"

	connevent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/event"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

// catalogView 是 catalog 响应的 data：providers 是静态目录，不含工作区数据。
type catalogView struct {
	Providers []connevent.ProviderCatalog `json:"providers"`
}

// catalog 返回 provider、事件类型与扁平字段描述。任何已登录用户可读：
// 目录是公开的 provider 元数据，用作 Console 事件选择器与参数映射的唯一来源。
func (h *Handler) catalog(w http.ResponseWriter, r *http.Request) {
	if _, err := authz.Principal(r.Context()); err != nil {
		authorizationFailure(w, r, err)
		return
	}
	response.OK(w, r, catalogView{Providers: connevent.Catalog()})
}
