package application

import (
	"context"
	"errors"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/chatbridge"
	appenv "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/envbinding"
	"net/http"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	customconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/custom"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	roleimhttp "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/roleim"
	rolememoryhttp "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/rolememory"
)

// configureRoleRuntimes 创建角色自动协作运行时并写入 c.late。
// 前面创建的闭包通过 c.late 读取它，所以必须在任何 Worker 启动之前调用。
func configureRoleRuntimes(f foundation, s services, x *execution, c collabLayer) error {
	late := c.late
	authority := roleAutoAuthority{
		groups:     s.knowledge.groupChat,
		principals: f.identity.service,
		users:      f.stores.identityRepository,
		chat:       c.workspace.application,
		roles:      c.roles.agents.service,
		scopes:     roleConversationScopes{chat: learningConversationHistory{c.workspace.application}, groups: s.knowledge.groupChat},
	}
	automatic, err := configureRoleAutoRuntime(f.stores.postgresPool, c.roles.agents.service, authority, c.roles.managedTargets, cloudCapabilityBridge{registry: c.roles.sessions.cloud}, c.lark.Hostname, false, c.workspace.conversations.local)
	late.automatic = automatic
	if err != nil {
		return failStartup(2, "configure role automatic collaboration", nil, "reason", "runtime_setup_failed")
	}
	automatic.mainTargets = managedExecutionTargets{environments: c.roles.agents.managedEnvironments, bindings: c.roles.agents.environmentRouter}
	if err = attachExecutionReclamation(automatic, x.developmentEnvironmentService); err != nil {
		return err
	}
	automatic.control.connectors = newCapabilityConnectors(s.connectors.custom, s.marketplace.CapabilityRegistry, f.stores.marketplaceAssetService)
	shared := newGroupChatIM(s.knowledge.groupChat, f.identity.service, chatbridge.LarkChatAllowlist(c.roles.governance))
	return configureWorkReports(f.life.Context(), f, s, automatic, reportSourceAuthority(s.connectors.enterprise, automatic, shared))
}

// newCapabilityConnectors 让角色自动协作按自定义连接器的选择授权判断能力是否可用。
// 未找到、未授权和禁止访问都表示不可用，不是错误。
func newCapabilityConnectors(custom customconnector.Service, registry *capabilityregistry.Registry, catalogs ...appenv.CapabilityCatalog) *capabilityConnectors {
	var catalog appenv.CapabilityCatalog
	if len(catalogs) > 0 {
		catalog = catalogs[0]
	}
	return &capabilityConnectors{
		allow: func(ctx context.Context, p identity.Principal, ws, ref string) (bool, error) {
			_, err := custom.SelectedAuthorization(ctx, p, ws, ref)
			if errors.Is(err, customconnector.ErrNotFound) || errors.Is(err, customconnector.ErrAuthorization) || errors.Is(err, customconnector.ErrForbidden) {
				return false, nil
			}
			return err == nil, err
		},
		selected: custom.SelectedAuthorization,
		requires: (managedRoleCapabilities{registry: registry, assets: catalog}).RequiresConnector,
	}
}

type enterpriseIdentityStatusReader struct {
	users *identity.PostgresRepository
}

func (r enterpriseIdentityStatusReader) IdentityBound(ctx context.Context, organizationID, userID string) (bool, error) {
	if r.users == nil {
		return false, identity.ErrAuthenticationFailed
	}
	_, err := r.users.FindActiveUserIdentityLink(ctx, organizationID, userID)
	if errors.Is(err, identity.ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

// attachRoleAutomatic 把角色自动协作接到工作区 Agent、角色工具和角色服务，并注册协作、身份状态与角色记忆路由。
func attachRoleAutomatic(mux *http.ServeMux, f foundation, s services, c collabLayer) error {
	automatic, auth := c.late.automatic, f.identity.authenticator.Middleware
	c.workspace.application.HandleCollaborationBatch = automatic.HandleBatch
	c.workspace.application.DispatchRootAdmission = func(ctx context.Context, p identity.Principal, source workspaceagent.Turn, _ string) error {
		_, err := (webLedBridge{auto: automatic}).fusionRoot(ctx, p, source.WorkspaceID, source.ConversationID, source.ID, true)
		return err
	}
	c.roles.tools.AttachLed(webLedBridge{auto: automatic})
	c.roles.agents.service.AttachDirectWork(automatic)
	automatic.questions = c.workspace.application
	automatic.conversations = c.workspace.application
	if err := c.workspace.conversations.local.SetThreadWorkAdmission(automatic); err != nil {
		return err
	}
	registerRoleIMRoutes(mux, roleimhttp.NewLedCommands(automatic), roleimhttp.NewRuns(automatic), auth)
	if f.stores.identityRepository != nil {
		mux.Handle("GET /api/v1/role-im/identity/status", auth(roleimhttp.NewIdentityStatus(enterpriseIdentityStatusReader{users: f.stores.identityRepository})))
	}
	memory := c.roles.agents.memory
	roleMemoryHandler, err := rolememoryhttp.New(memory.store, memory.contributions, roleConversationScopes{chat: learningConversationHistory{c.workspace.application}, groups: s.knowledge.groupChat})
	if err != nil {
		return failStartup(2, "configure role memory HTTP", nil, "reason", "invalid_dependencies")
	}
	handleEachWrapped(mux, roleMemoryHandler.Paths(), auth, roleMemoryHandler)
	return nil
}
