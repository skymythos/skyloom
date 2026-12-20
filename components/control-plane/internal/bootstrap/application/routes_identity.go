package application

import (
	"net/http"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/integrations"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/enterprisebridge"
)

// authRoutes 是登录、企业身份和邀请相关的 handler。值为 nil 的可选 handler 不注册路由。
type authRoutes struct {
	enterprise              enterprisebridge.Handler
	customConnectorCallback http.HandlerFunc
	login                   http.Handler
	logout                  http.Handler
	password                http.Handler
	invitations             http.Handler // 可选：没有身份服务时为 nil
}

// registerAuthRoutes 注册 /auth 下的公开路由。这些路由自己处理认证，不挂认证中间件。
func registerAuthRoutes(mux *http.ServeMux, routes authRoutes) {
	enterprise := routes.enterprise
	mux.HandleFunc("GET /auth/enterprise/organizations", enterprise.Organizations)
	mux.HandleFunc("GET /auth/enterprise/providers", enterprise.Providers)
	mux.HandleFunc("GET /auth/enterprise/{provider}", enterprise.BeginLogin)
	mux.HandleFunc("GET /auth/enterprise/{provider}/callback", enterprise.FinishAuthorization)
	mux.HandleFunc("POST /auth/enterprise/login-challenges", enterprise.CreateLoginChallenge)
	mux.HandleFunc("POST /auth/enterprise/login-challenges/{challengeId}/status", enterprise.LoginChallengeStatus)
	mux.HandleFunc("POST /auth/enterprise/login-challenges/{challengeId}/complete", enterprise.CompleteLoginChallenge)
	mux.HandleFunc("POST /auth/enterprise/login-challenges/{challengeId}/cancel", enterprise.CancelLoginChallenge)
	mux.HandleFunc("GET /auth/custom-connectors/callback", routes.customConnectorCallback)
	mux.Handle("POST /auth/login", routes.login)
	mux.Handle("POST /auth/logout", routes.logout)
	if routes.password != nil {
		mux.Handle("GET /auth/password", routes.password)
		mux.Handle("POST /auth/password", routes.password)
	}
	if enterprise.Identity != nil {
		mux.HandleFunc("GET /auth/identity-link", enterprise.IdentityLinkStatus)
		mux.HandleFunc("POST /auth/identity-link/begin", enterprise.BeginIdentityLink)
		mux.HandleFunc("POST /auth/identity-link/unbind", enterprise.UnbindIdentityLink)
	}
	if routes.invitations != nil {
		mux.Handle("GET /auth/invitations/{token}", routes.invitations)
		mux.Handle("POST /auth/invitations/{token}/accept", routes.invitations)
	}
}

// registerSetupRoutes 注册首次安装路由。setup 为 nil 时不注册。
func registerSetupRoutes(mux *http.ServeMux, setup http.Handler) {
	if setup == nil {
		return
	}
	mux.Handle("GET /auth/setup", setup)
	mux.Handle("POST /auth/setup", setup)
}

// registerSystemSkillRoutes 注册系统 Skill 设置路由。handler 已经挂好认证和幂等中间件。
func registerSystemSkillRoutes(mux *http.ServeMux, handler http.Handler) {
	mux.Handle("GET /api/v1/skill/system-settings-get", handler)
	mux.Handle("POST /api/v1/skill/system-settings-save", handler)
}

// registerIdentityRoutes 注册账户、组织、工作区、团队和访问控制路由。handler 已经挂好认证和幂等中间件。
func registerIdentityRoutes(mux *http.ServeMux, handler http.Handler) {
	handleAll(mux, []string{
		"/api/v1/auth/me",
		"/api/v1/account/onboarding-get", "/api/v1/account/onboarding-save",
		"/api/v1/account/onboarding-hidden-connectors", "/api/v1/account/onboarding-requirements",
		"/api/v1/account/profile-get", "/api/v1/account/profile-save",
		"/api/v1/account/ai-instructions-get", "/api/v1/account/ai-instructions-save", "/api/v1/account/ai-instructions-history",
		"/api/v1/organization/list", "/api/v1/organization/create", "/api/v1/organization/archive",
		"/api/v1/workspace/list", "/api/v1/workspace/get", "/api/v1/workspace/update", "/api/v1/workspace/create", "/api/v1/workspace/archive", "/api/v1/workspace/restore",
		"/api/v1/team/list", "/api/v1/team/create-account", "/api/v1/team/set-platform-role", "/api/v1/team/set-user-status", "/api/v1/team/delete-user",
		"/api/v1/workspace-access/get", "/api/v1/workspace-access/invite", "/api/v1/workspace-access/member-create", "/api/v1/workspace-access/candidates", "/api/v1/workspace-access/member-directory", "/api/v1/workspace-access/member-add", "/api/v1/workspace-access/member-update",
		"/api/v1/workspace-access/member-remove", "/api/v1/workspace-access/invitation-revoke",
		"/api/v1/platform-telemetry/get", "/api/v1/requirement-source/list-available",
	}, handler)
}

// registerWorkflowRoutes 注册流程和工作节点的设计、发布路由。handler 已经挂好认证和幂等中间件。
func registerWorkflowRoutes(mux *http.ServeMux, handler http.Handler) {
	handleAll(mux, []string{
		"/api/v1/flow/list", "/api/v1/flow/get",
		"/api/v1/flow/import-draft", "/api/v1/flow/save-draft", "/api/v1/flow/discard-draft", "/api/v1/flow/delete", "/api/v1/flow/publish",
		"/api/v1/flow/generated-get", "/api/v1/flow/generated-approve", "/api/v1/flow/generated-promote",
		"/api/v1/flow/design-apply-changes", "/api/v1/flow/worknode-extract",
		"/api/v1/worknode/list", "/api/v1/worknode/import-draft", "/api/v1/worknode/save-draft", "/api/v1/worknode/discard-draft",
		"/api/v1/worknode/publish", "/api/v1/worknode/delete", "/api/v1/worknode/move-tag",
		"/api/v1/worknode/design-apply-changes",
	}, handler)
}

// registerKnowledgeQualityRoutes 注册知识质量评估路由。handler 已经挂好认证和幂等中间件。
func registerKnowledgeQualityRoutes(mux *http.ServeMux, handler http.Handler) {
	mux.Handle("GET /api/v1/knowledge-quality", handler)
	mux.Handle("GET /api/v1/knowledge-quality/policy", handler)
	mux.Handle("POST /api/v1/knowledge-quality/policy", handler)
	mux.Handle("POST /api/v1/knowledge-quality/evaluate", handler)
}

// registerLarkChatBindingRoutes 注册飞书群绑定路由。没有绑定仓库时不注册。
func registerLarkChatBindingRoutes(mux *http.ServeMux, lark larkChannelHTTP, protect middleware) {
	if lark.repository == nil {
		return
	}
	mux.Handle("POST /api/v1/lark/chat-binding-save", protect(http.HandlerFunc(lark.PutChatBinding)))
	mux.Handle("GET /api/v1/lark/chat-binding-list", protect(http.HandlerFunc(lark.ListChatBindings)))
	mux.Handle("GET /api/v1/lark/delivery-target-list", protect(http.HandlerFunc(lark.ListDeliveryTargets)))
	mux.Handle("POST /api/v1/lark/chat-binding-delete", protect(http.HandlerFunc(lark.DeleteChatBinding)))
}

// registerDocumentSyncRoutes 注册飞书文档同步根目录路由。没有同步仓库时不注册。
func registerDocumentSyncRoutes(mux *http.ServeMux, documents integrations.DocumentSyncHTTP, protect middleware) {
	if documents.Repository == nil {
		return
	}
	mux.Handle("GET /api/v1/lark/document-root-list", protect(http.HandlerFunc(documents.Roots)))
	mux.Handle("POST /api/v1/lark/document-root-create", protect(http.HandlerFunc(documents.Roots)))
	mux.Handle("POST /api/v1/lark/document-root-sync", protect(http.HandlerFunc(documents.SyncNow)))
	mux.Handle("POST /api/v1/lark/document-root-set-paused", protect(http.HandlerFunc(documents.Pause)))
}
