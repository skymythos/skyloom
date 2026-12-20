package skybot

import (
	"net/http"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/localconnector"
	httpskybotlocalconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/skybotlocalconnector"
)

// RegisterLocalConnectorRoutes mounts SkyBot local connector browser and device endpoints on mux.
func RegisterLocalConnectorRoutes(mux *http.ServeMux, service *localconnector.Service, browserSession func(http.Handler) http.Handler, internalToken string) {
	if service == nil {
		return
	}
	handler := httpskybotlocalconnector.New(service, service, internalToken)
	mux.Handle("GET /api/v1/skybot/local-connector/status", browserSession(http.HandlerFunc(handler.Status)))
	mux.Handle("POST /api/v1/skybot/local-connector/pair", browserSession(http.HandlerFunc(handler.Pair)))
	mux.Handle("POST /api/v1/skybot/local-connector/unpair", browserSession(http.HandlerFunc(handler.Unpair)))
	mux.Handle("POST /api/v1/skybot/local-connector/directories/pick", browserSession(http.HandlerFunc(handler.PickDirectory)))
	mux.Handle("GET /api/v1/skybot/local-connector/directories/browse", browserSession(http.HandlerFunc(handler.BrowseDirectories)))
	mux.Handle("POST /api/v1/skybot/local-connector/workspaces", browserSession(http.HandlerFunc(handler.SaveWorkspaces)))
	mux.HandleFunc("POST /api/v1/skybot/local-connector/device/exchange", handler.DeviceExchange)
	mux.HandleFunc("POST /api/v1/skybot/local-connector/device/import-staging", handler.StageDeviceImport)
	mux.Handle("GET /api/v1/skybot/local-connector/import-staging", browserSession(http.HandlerFunc(handler.GetImportStaging)))
	mux.Handle("POST /api/v1/skybot/local-connector/import-staging/clear", browserSession(http.HandlerFunc(handler.ClearImportStaging)))
	mux.Handle("GET /api/v1/skybot/local-connector/workspace/files", browserSession(http.HandlerFunc(handler.ListWorkspaceFiles)))
	mux.Handle("GET /api/v1/skybot/local-connector/workspace/file", browserSession(http.HandlerFunc(handler.ReadWorkspaceFile)))
	mux.Handle("POST /api/v1/skybot/local-connector/workspace/file", browserSession(http.HandlerFunc(handler.MutateWorkspaceFile)))
	mux.Handle("GET /api/v1/skybot/local-connector/workspace/git-changes", browserSession(http.HandlerFunc(handler.WorkspaceGitChanges)))
	mux.Handle("GET /api/v1/skybot/local-connector/workspace/git-diff", browserSession(http.HandlerFunc(handler.WorkspaceGitDiff)))
	mux.Handle("GET /api/v1/skybot/local-connector/workspace/jobs", browserSession(http.HandlerFunc(handler.ListWorkspaceJobs)))
	mux.Handle("POST /api/v1/skybot/local-connector/ide/open", browserSession(http.HandlerFunc(handler.OpenWorkspaceIDE)))
	mux.Handle("POST /api/v1/skybot/local-connector/browser/open", browserSession(http.HandlerFunc(handler.OpenBrowserURL)))
	mux.Handle("POST /api/v1/skybot/local-connector/browser/config", browserSession(http.HandlerFunc(handler.ConfigureBrowser)))
	mux.HandleFunc("GET /connector/v1/tunnel", handler.ServeTunnel)
	mux.HandleFunc("POST /internal/v1/local-connector/rpc", handler.InternalRelayRPC)
}
