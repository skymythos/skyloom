package cowork

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/jackc/pgx/v5/pgxpool"
)

// admitModel 检查工作区模型授权及平台 Key，所有 Automation 入口使用同一准入规则。
// Worker 使用运行准入时冻结的平台凭据版本。
func admitModel(ctx context.Context, models *llmgateway.Registry, workspaceID string, reference llmgateway.ModelRef) error {
	if _, err := models.ResolveWorkspaceModel(ctx, workspaceID, reference); err != nil {
		if errors.Is(err, llmgateway.ErrSecretUnavailable) {
			return agentsservice.ErrModelCredential
		}
		return agentsservice.ErrForbidden
	}
	return nil
}

// Configure 构造编排服务，步骤能力从 Marketplace 锁定。
func Configure(ctx context.Context, pool *pgxpool.Pool, models *llmgateway.Registry) (*agentsservice.Service, error) {
	store := agentsservice.PostgresStore{Pool: pool}
	if err := store.Migrate(ctx); err != nil {
		return nil, err
	}
	settings, err := EnvironmentSettings(os.LookupEnv)
	if err != nil {
		return nil, err
	}
	service := &agentsservice.Service{Store: store, Lifecycle: store, Journals: store, Artifacts: settings.Artifacts, MCPPolicy: settings.MCPPolicy}
	service.Events = &agentsservice.EventQueue{Store: store, Service: service}
	service.Resolve = ModelResolver(models)
	if models != nil {
		service.Credentials = Models{Registry: models}
		service.ModelCatalog = Models{Registry: models}
	}
	if service.Downloads, err = DownloadSigner(os.LookupEnv); err != nil {
		return nil, err
	}
	return service, nil
}

// ModelResolver 返回发布和运行时的外部引用检查：每个步骤的模型（模型池还包括备用模型）
// 必须能由流程所在的工作区使用。能力由独立的 Marketplace 解析器锁定。
func ModelResolver(models *llmgateway.Registry) agentsservice.Resolver {
	return func(ctx context.Context, _ iam.Principal, def automation.Definition) ([]automation.Capability, error) {
		for _, node := range def.Graph.WorkNodes {
			for _, ref := range automation.NodeModels(node) {
				if err := admitModelRef(ctx, models, def.WorkspaceID, ref); err != nil {
					return nil, err
				}
			}
		}
		return nil, nil
	}
}

// admitModelRef 解析 <网关>::<模型> 并检查流程所在的工作区能否使用这个模型。
func admitModelRef(ctx context.Context, models *llmgateway.Registry, workspaceID, ref string) error {
	gateway, model, err := automation.ParseModelKey(ref)
	if err != nil {
		return agentsservice.ErrInvalid
	}
	return admitModel(ctx, models, workspaceID, llmgateway.ModelRef{GatewayID: gateway, Model: model})
}

// EventSources parses and validates deployment-configured automation event sources.
func EventSources() (map[string]agentsservice.IngressSource, error) {
	sources := map[string]agentsservice.IngressSource{}
	if raw := strings.TrimSpace(os.Getenv("FUSION_AUTOMATION_EVENT_SOURCES_JSON")); raw != "" {
		if json.Unmarshal([]byte(raw), &sources) != nil {
			return nil, fmt.Errorf("invalid Cowork event source configuration")
		}
	}
	for id, s := range sources {
		if !validEventSource(id, s) {
			return nil, fmt.Errorf("invalid Cowork event source configuration")
		}
	}
	return sources, nil
}

func validEventSource(id string, s agentsservice.IngressSource) bool {
	if id == "" || strings.Contains(id, "/") || len(s.Secret) < 32 {
		return false
	}
	return s.WorkspaceID != "" && s.Source != "" && s.Type != "" && s.Source != "cowork" && !reservedEventSource(s.Source)
}

// reservedEventSource 报告来源前缀是否由 Control Plane 保留：手动运行、编排 Webhook、
// 编排定时、API 请求和 Connector 事件。部署配置的来源使用这些前缀时，可以冒充对应的触发。
func reservedEventSource(source string) bool {
	for _, prefix := range []string{"manual:", agentsservice.FlowAPISourcePrefix, agentsservice.FlowWebhookSourcePrefix, agentsservice.FlowScheduleSourcePrefix, agentsservice.ConnectorEventSourcePrefix} {
		if strings.HasPrefix(source, prefix) {
			return true
		}
	}
	return false
}

// EventIngress 返回共享的 Webhook 入口，并配置编排 Webhook。解析顺序是部署配置的
// 来源、编排。部署配置的来源总是优先。编排 Webhook 与定时编排共用根密钥；
// 公网地址由平台持久化设置实时提供。根密钥在启动时统一解析和校验。
func EventIngress(q *agentsservice.EventQueue, sources map[string]agentsservice.IngressSource, rootSecret string) http.Handler {
	q.Service.Webhooks.RootSecret = rootSecret
	return agentsservice.EventIngress{Queue: q, Sources: sources, Derived: []agentsservice.DerivedSources{agentsservice.FlowSources{Service: q.Service}}}
}
