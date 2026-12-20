package development

import (
	"net/http"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentconversation"
	projectworkdir "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/workdir/project"
)

// configureProjectWorkspaceFiles 把 HTTP 文件请求与 Store 删除共享同一项目准入，返回目录生命周期与删除预约。
func configureProjectWorkspaceFiles(mux *http.ServeMux, store *agentconversation.Store, root, owner string, editor *projectworkdir.WorkspaceEditor, activity interface{ Begin() func() }) (*projectworkdir.ThreadWorkspace, *projectworkdir.ProjectPurgeGate) {
	threads := projectworkdir.NewThreadWorkspace(root)
	store.SetThreadWorkspace(threads)
	gate := &projectworkdir.ProjectPurgeGate{}
	files := projectworkdir.NewControlledProjectSessionWorkspaceHandler(root, owner, projectworkdir.ProjectDirectoryResolverForStore(store, root), editor, activity)
	mux.Handle("/internal/v1/session-workspaces/", gate.Handler(projectworkdir.WithThreadWorkspaces(files, store, threads), store))
	return threads, gate
}
