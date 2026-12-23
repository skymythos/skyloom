package application

import (
	"context"
	"net/http"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	trackerconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/tracker"
	httconnectorevents "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/connectorevents"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

// connectorEventProviderLookup 是 provider 目录的统一只读端口。适配器把各
// Connector registry 的 DescribeEnabled 转成 string provider，避免 agents 与
// transport 直接依赖具体 connector 包。
type connectorEventProviderLookup interface {
	DescribeEnabled(context.Context, string) (provider string, enabled bool, err error)
}

// gitConnectorEventLookup 把部署级 Git Connector 目录适配成事件端口。
type gitConnectorEventLookup struct{ registry *gitconnector.Registry }

func (lookup gitConnectorEventLookup) DescribeEnabled(ctx context.Context, connectorID string) (string, bool, error) {
	if lookup.registry == nil {
		return "", false, nil
	}
	provider, enabled, err := lookup.registry.DescribeEnabled(ctx, connectorID)
	if err != nil {
		return "", false, err
	}
	return string(provider), enabled, nil
}

// trackerConnectorEventLookup 把部署级 tracker Connector 目录（Linear/Jira）
// 适配成事件端口；只暴露 provider 与启用状态，凭据与地址留在 tracker 包内。
type trackerConnectorEventLookup struct{ registry *trackerconnector.Registry }

func (lookup trackerConnectorEventLookup) DescribeEnabled(ctx context.Context, connectorID string) (string, bool, error) {
	if lookup.registry == nil {
		return "", false, nil
	}
	provider, enabled, err := lookup.registry.DescribeEnabled(ctx, connectorID)
	if err != nil {
		return "", false, err
	}
	return string(provider), enabled, nil
}

// connectorEventLookup 组合 Git 与 tracker 两类部署级 Connector 目录。
//
// 原因：同一个 /hooks/connectors/<ws>/<connectorId> 入口要同时服务 GitHub 与
// Linear/Jira，而 provider 由 connectorID 对应的定义决定；组合查找把顺序固定在
// 装配层，agents 仍只看到 (provider, enabled) 两个值。
// 输入：connectorID。输出：首个命中目录的 provider/enabled；未知返回
// ("", false, nil)；任一目录的仓储错误原样返回（入口按不可用处理）。
type connectorEventLookup struct {
	sources  []connectorEventProviderLookup
	platform platformBotEventLookup
}

// newConnectorEventLookup 按 Git → tracker 的顺序组合只读目录；nil registry
// 视为该目录为空，未知 Connector 由下一个目录继续解析。
func newConnectorEventLookup(git *gitconnector.Registry, tracker *trackerconnector.Registry, enterprise enterpriseconnector.Service) connectorEventLookup {
	return connectorEventLookup{platform: platformBotEventLookup{service: enterprise}, sources: []connectorEventProviderLookup{
		gitConnectorEventLookup{registry: git},
		trackerConnectorEventLookup{registry: tracker},
	}}
}

func (lookup connectorEventLookup) ResolveEventConnector(ctx context.Context, connectorID string) (string, bool, error) {
	if automation.IsPlatformBotConnector(connectorID) {
		return lookup.platform.DescribeEnabled(ctx, connectorID)
	}
	for _, source := range lookup.sources {
		provider, enabled, err := source.DescribeEnabled(ctx, connectorID)
		switch {
		case err != nil:
			return "", false, err
		case provider != "":
			return provider, enabled, nil
		}
	}
	return "", false, nil
}

// connectorEventEvidence 同时读写 Connector 配置验证标记：入口在成功验签后写入，
// 只读 API 与发布校验读取。*agentsservice.EventQueue 满足它；测试可注入只读假实现。
type connectorEventEvidence interface {
	agentsservice.ConnectorEventEvidence
	ConnectorEventVerification(context.Context, string, string) (agentsservice.ConnectorEventVerification, bool, error)
}

// connectorEventSources 合并 Git 与 tracker 两类部署级 Connector 目录的安全投影，
// 供事件触发器选择器（含 disabled 项）使用。nil registry 视为该目录为空。
type connectorEventSources struct {
	git     *gitconnector.Registry
	tracker *trackerconnector.Registry
}

func (sources connectorEventSources) ListEventSources(ctx context.Context) ([]httconnectorevents.ConnectorSource, error) {
	out := []httconnectorevents.ConnectorSource{}
	seen := map[string]bool{}
	if sources.git != nil {
		items, err := sources.git.ListEventSources(ctx)
		if err != nil {
			return nil, err
		}
		for _, item := range items {
			seen[item.ID] = true
			out = append(out, httconnectorevents.ConnectorSource{ID: item.ID, Name: item.Name, Provider: string(item.Provider), Enabled: item.Enabled})
		}
	}
	if sources.tracker != nil {
		items, err := sources.tracker.ListEventSources(ctx)
		if err != nil {
			return nil, err
		}
		for _, item := range items {
			// 入口解析按 Git 优先，同名 tracker 不能成为另一个可选来源。
			if seen[item.ID] {
				continue
			}
			out = append(out, httconnectorevents.ConnectorSource{ID: item.ID, Name: item.Name, Provider: string(item.Provider), Enabled: item.Enabled})
		}
	}
	return out, nil
}

// connectorEventHandlers 构造 Connector 事件入口与管理 API 的 handler。
//
// 两者共用同一个 Connector 目录端口与根密钥：入口用派生的密钥验签，API 用同一套
// 派生规则向平台管理员展示密钥。根密钥缺失不阻断启动。
func connectorEventHandlers(queue agentsservice.EventAcceptor, evidence connectorEventEvidence, git *gitconnector.Registry, tracker *trackerconnector.Registry, enterprise enterpriseconnector.Service, rootSecret string, listenAddress string, serviceSettings httconnectorevents.ServiceSettingsStore) (http.Handler, http.Handler) {
	lookup := newConnectorEventLookup(git, tracker, enterprise)
	settings, _ := queue.(httconnectorevents.SettingsStore)
	ingress := agentsservice.ConnectorEventIngress{Queue: queue, Connectors: lookup, Evidence: evidence, Settings: settings, RootSecret: rootSecret}
	api := httconnectorevents.New(httconnectorevents.Config{
		Settings:        settings,
		ListenAddress:   listenAddress,
		Connectors:      lookup,
		Sources:         connectorEventSources{git: git, tracker: tracker},
		Evidence:        evidence,
		RootSecret:      rootSecret,
		ServiceSettings: serviceSettings,
	})
	return ingress, api
}
