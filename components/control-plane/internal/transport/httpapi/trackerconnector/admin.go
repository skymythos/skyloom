package trackerconnectorhttp

import (
	"net/http"

	trackerconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/tracker"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

// adminList 返回全部部署级 tracker connector 定义（含 disabled），只有平台
// 操作员可见；域服务再校验 system admin，双重门槛避免 transport 注册错误时
// 泄露管理员数据。
func (h *Handler) adminList(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.principal(w, r, true); !ok {
		return
	}
	if h.config.Connectors == nil {
		h.unavailable(w, r)
		return
	}
	items, err := h.config.Connectors.ListAdmin(r.Context())
	if err != nil {
		h.failure(w, r, err)
		return
	}
	response.List(w, r, http.StatusOK, items, len(items))
}

// adminSave 创建（expectedRevision=0 → 201）或更新部署级定义（→200）；provider
// 与地址的规范化校验在域服务内完成，Jira 将来复用同一接口。
func (h *Handler) adminSave(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.principal(w, r, true); !ok {
		return
	}
	if h.config.Connectors == nil {
		h.unavailable(w, r)
		return
	}
	var input trackerconnector.SaveRequest
	if !h.json(w, r, &input) {
		return
	}
	item, err := h.config.Connectors.Save(r.Context(), input)
	h.write(w, r, item, err, input.ExpectedRevision == 0)
}
