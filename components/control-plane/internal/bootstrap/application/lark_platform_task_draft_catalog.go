package application

import (
	"context"
	"sort"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"

	flowregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow"
	appknowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/knowledgesync"
	botchannel "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
)

type larkDraftModelAuthorizer interface {
	AuthorizeTaskModel(context.Context, iam.Principal, string, string, string) error
}

type larkDraftFlowLister interface {
	List(context.Context, string) ([]flowregistry.Definition, error)
}

// larkTaskDraftSources 以 Console 新建 Task 表单相同的规则读取候选：
// Git 服务取已启用项并标注本人是否已授权；模型取通过 Workspace 策略的发布模型并标注本人凭据；
// Flow 取已发布 Release，模型协议约束来自 WorkNode 的 agentRuntime。
// 每次调用都以当前 Principal 读取，ModelPolicy 缺失时不返回任何模型（fail closed）。
type larkTaskDraftSources struct {
	Knowledge    *knowledge.Service
	Git          *gitconnector.Registry
	Gateways     *llmgateway.Registry
	ModelPolicy  larkDraftModelAuthorizer
	FlowRegistry larkDraftFlowLister
}

func (sources larkTaskDraftSources) KnowledgeBases(ctx context.Context, principal iam.Principal) ([]larkDraftOption, error) {
	if sources.Knowledge == nil {
		return nil, nil
	}
	bases, err := sources.Knowledge.ListAccessible(ctx, appknowledge.TaskPrincipal(principal))
	if err != nil {
		return nil, err
	}
	options := make([]larkDraftOption, 0, len(bases))
	for _, base := range bases {
		options = append(options, larkDraftOption{Value: base.ID, Label: emptyAs(base.Name, base.ID), Aliases: []string{base.Name}})
	}
	sort.SliceStable(options, func(i, j int) bool { return options[i].Label < options[j].Label })
	return options, nil
}

func (sources larkTaskDraftSources) GitConnectors(ctx context.Context, principal iam.Principal) ([]larkDraftGitConnector, error) {
	if sources.Git == nil {
		return nil, nil
	}
	ctx = iam.WithPrincipal(ctx, principal)
	connectors, err := sources.Git.ListAvailable(ctx)
	if err != nil {
		return nil, err
	}
	statuses, err := sources.Git.StatusCurrent(ctx, "")
	if err != nil {
		return nil, err
	}
	configured := map[string]bool{}
	for _, status := range statuses {
		configured[status.ConnectorID] = status.Configured
	}
	result := make([]larkDraftGitConnector, 0, len(connectors))
	for _, connector := range connectors {
		if connector.Enabled {
			result = append(result, larkDraftGitConnector{ID: connector.ID, Name: connector.Name, Authorized: configured[connector.ID]})
		}
	}
	return result, nil
}

func (sources larkTaskDraftSources) Repositories(ctx context.Context, principal iam.Principal, connectorID string) ([]larkDraftRepository, error) {
	if sources.Git == nil {
		return nil, gitconnector.ErrNotFound
	}
	repositories, err := sources.Git.ListRemoteRepositories(iam.WithPrincipal(ctx, principal), connectorID)
	if err != nil {
		return nil, err
	}
	result := make([]larkDraftRepository, 0, len(repositories))
	for _, repository := range repositories {
		result = append(result, larkDraftRepository{FullName: repository.FullName, CloneURL: repository.CloneURL, DefaultBranch: repository.DefaultBranch, Private: repository.Private})
	}
	return result, nil
}

func (sources larkTaskDraftSources) Branches(ctx context.Context, principal iam.Principal, connectorID, repository string) ([]string, error) {
	if sources.Git == nil {
		return nil, gitconnector.ErrNotFound
	}
	branches, err := sources.Git.ListRemoteBranches(iam.WithPrincipal(ctx, principal), connectorID, repository)
	if err != nil {
		return nil, err
	}
	result := make([]string, 0, len(branches))
	for _, branch := range branches {
		result = append(result, branch.Name)
	}
	return result, nil
}

func (sources larkTaskDraftSources) Flows(ctx context.Context, principal iam.Principal, workspaceID string) ([]larkDraftFlow, error) {
	if !principal.CanAccessWorkspace(workspaceID) {
		return nil, iam.ErrForbidden
	}
	if sources.FlowRegistry == nil {
		return nil, nil
	}
	definitions, err := sources.FlowRegistry.List(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	result := make([]larkDraftFlow, 0, len(definitions))
	for _, definition := range definitions {
		if len(definition.Releases) == 0 {
			continue
		}
		latest := definition.Releases[0]
		for _, release := range definition.Releases {
			if release.Version == definition.Tags["latest"] {
				latest = release
				break
			}
		}
		flow := larkDraftFlow{ID: definition.Name, Title: emptyAs(latest.Spec.Title, definition.Name), LatestVersion: latest.Version}
		for _, release := range definition.Releases {
			flow.Releases = append(flow.Releases, larkDraftRelease(release))
		}
		result = append(result, flow)
	}
	return result, nil
}

func (sources larkTaskDraftSources) Models(ctx context.Context, principal iam.Principal, workspaceID string) ([]larkDraftModel, error) {
	if !principal.CanAccessWorkspace(workspaceID) {
		return nil, iam.ErrForbidden
	}
	if sources.Gateways == nil || sources.ModelPolicy == nil {
		return nil, nil
	}
	ctx = iam.WithPrincipal(ctx, principal)
	gateways, err := sources.Gateways.ListAvailable(ctx)
	if err != nil {
		return nil, err
	}
	statuses, err := sources.Gateways.StatusCurrent(ctx, "")
	if err != nil {
		return nil, err
	}
	configured := map[string]bool{}
	for _, status := range statuses {
		configured[status.GatewayID] = status.Configured
	}
	var result []larkDraftModel
	for _, gateway := range gateways {
		names := make([]string, 0, len(gateway.Models))
		for name := range gateway.Models {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			if sources.ModelPolicy.AuthorizeTaskModel(ctx, principal, workspaceID, gateway.ID, name) != nil {
				continue
			}
			result = append(result, larkDraftModel{GatewayID: gateway.ID, GatewayName: gateway.Name, Model: name, Protocol: string(gateway.Models[name].Protocol), CredentialConfigured: configured[gateway.ID]})
		}
	}
	return result, nil
}

// larkDraftRelease 提取 Release 的参数声明与模型协议约束。
// 未声明 agentRuntime 的 Release 不限制协议；声明了未知运行时的 Release 没有兼容协议。
func larkDraftRelease(release flowregistry.Release) larkDraftFlowRelease {
	result := larkDraftFlowRelease{Version: release.Version}
	names := make([]string, 0, len(release.Spec.Inputs))
	for name := range release.Spec.Inputs {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		definition := release.Spec.Inputs[name]
		result.Inputs = append(result.Inputs, botchannel.TaskDraftInput{Name: name, Type: emptyAs(definition.Type, "string"), Required: definition.Required == nil || *definition.Required})
	}
	var allowed map[string]bool
	for _, worknode := range release.Spec.WorkNodes {
		runtimeID := strings.TrimSpace(worknode.AgentRuntime.Name)
		if runtimeID == "" {
			continue
		}
		result.Constrained = true
		protocols := map[string]bool{}
		if descriptor, ok := agentruntime.Lookup(runtimeID); ok {
			for _, protocol := range descriptor.ModelProtocols {
				if allowed == nil || allowed[string(protocol)] {
					protocols[string(protocol)] = true
				}
			}
		}
		allowed = protocols
	}
	for protocol := range allowed {
		result.ModelProtocols = append(result.ModelProtocols, protocol)
	}
	sort.Strings(result.ModelProtocols)
	return result
}
