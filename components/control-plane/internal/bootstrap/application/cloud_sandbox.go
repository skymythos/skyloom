package application

import "net/http"

// configureCloudSandbox 保留旧 URL 的停用响应，并装配云端资源来源检查。
func configureCloudSandbox(mux *http.ServeMux, c collabLayer) error {
	disabled := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "native_machine_disabled", http.StatusGone)
	})
	for _, path := range []string{"/api/v1/machines-list", "/api/v1/machines-create", "/api/v1/machines-reset", "/api/v1/machines-revoke", "/api/v1/machines-key", "/api/v1/machines/connect", "/api/v1/machines/status", "/api/v1/machines/call", "/downloads/fusion-machine/", "/internal/memory/projects/list", "/internal/memory/projects/apply", "/internal/v1/agent-session-mcp/"} {
		mux.Handle(path, disabled)
	}
	guard := cloudWorkspaceGuard{router: c.roles.agents.environmentRouter}
	if err := c.workspace.conversations.service.SetResourceGuard(guard); err != nil {
		return failStartup(2, "bind cloud workspace source guard", err)
	}
	c.workspace.application.ValidateRuntimeTarget = guard.ValidateTarget
	c.workspace.application.ValidateProjectTarget = guard.ValidateProject
	return nil
}
