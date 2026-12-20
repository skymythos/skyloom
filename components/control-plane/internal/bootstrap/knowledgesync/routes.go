package knowledgesync

import "net/http"

// registerKnowledgeSyncRoutes 统一注册受保护的知识同步查询与命令；缺少服务时不暴露入口。
func RegisterSyncRoutes(mux *http.ServeMux, handler SyncHTTP, protect func(http.Handler) http.Handler, importProtect ...func(http.Handler) http.Handler) {
	if handler.Service == nil {
		return
	}
	for _, route := range []struct {
		pattern string
		handle  http.HandlerFunc
	}{
		{"GET /api/v1/knowledge-sync/catalog", handler.Catalog},
		{"GET /api/v1/knowledge-sync/list", handler.List},
		{"GET /api/v1/knowledge-sync/get", handler.Get},
		{"GET /api/v1/knowledge-sync/runs", handler.Runs},
		{"GET /api/v1/knowledge-sync/sources", handler.Sources},
		{"POST /api/v1/knowledge-sync/resolve", handler.Resolve},
		{"POST /api/v1/knowledge-sync/save", handler.Save},
		{"POST /api/v1/knowledge-sync/control", handler.Control},
		{"POST /api/v1/knowledge-sync/delete", handler.Delete},
		{"POST /api/v1/knowledge-sync/run", handler.Run},
		{"POST /api/v1/knowledge-sync/capability-save", handler.SetCapability},
	} {
		mux.Handle(route.pattern, protect(route.handle))
	}
	importWrapper := protect
	if len(importProtect) > 0 {
		importWrapper = importProtect[0]
	}
	mux.Handle("POST /api/v1/knowledge-sync/import", importWrapper(http.HandlerFunc(handler.Import)))
}
