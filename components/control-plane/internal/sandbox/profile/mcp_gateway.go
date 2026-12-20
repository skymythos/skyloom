package environmentconfig

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/mcpgateway"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

type MCPAssetPolicyReader interface {
	EffectiveMCPAssetPolicy(context.Context, string) (assetlibrary.MCPAssetPolicy, error)
}

type mcpGatewayOptions struct {
	mcpGateway        *mcpgateway.Client
	requireMCPGateway bool
	mcpAssetPolicy    MCPAssetPolicyReader
}

// SetMCPGateway 在服务启动时安装 Gateway；源快照仍由环境服务加密冻结。
func (s *Service) SetMCPGateway(client *mcpgateway.Client) { s.mcpGateway = client }

// SetRequireMCPGateway 在生产模式强制要求所有远程 MCP 必须经由 Gateway 托管，禁止明文直连回退。
func (s *Service) SetRequireMCPGateway(required bool) { s.requireMCPGateway = required }

// MCPGateway 供已授权的管理 API 与非 Agent 消费者复用管理客户端。
func (s *Service) MCPGateway() *mcpgateway.Client { return s.mcpGateway }

// PrepareMCP 在授权和源快照解析完成后交换短期 Gateway 凭据，不持久化明文源。
func (s *Service) PrepareMCP(ctx context.Context, p iam.Principal, workspaceID, environmentID, assetID, version string, raw json.RawMessage) (json.RawMessage, bool, error) {
	return s.prepareMCP(ctx, p, workspaceID, environmentID, assetID, version, raw, nil, mcpToolScope{})
}

type CredentialsRequiredError struct {
	AuthType string
	Status   string
}

func (e *CredentialsRequiredError) Error() string {
	return fmt.Sprintf("%s: mcp %s %s", artifactruntime.ErrCredentialsRequired.Error(), e.AuthType, e.Status)
}

func (e *CredentialsRequiredError) Unwrap() error {
	return artifactruntime.ErrCredentialsRequired
}

func (s *Service) prepareMCP(ctx context.Context, p iam.Principal, workspaceID, environmentID, assetID, version string, raw json.RawMessage, revisions map[string]uint64, scope mcpToolScope) (json.RawMessage, bool, error) {
	name, source, err := mcpgateway.ParseSource(raw)
	if err != nil {
		return nil, false, ErrInvalid
	}
	if err := scope.checkEnforcement(workspaceID, assetID, name, source.Type == "local_mcp", s.mcpGateway != nil); err != nil {
		return nil, false, err
	}
	if source.Type == "local_mcp" {
		content, err := localMCPRuntime(name, source)
		return content, false, err
	}
	if s.mcpGateway == nil {
		if s.requireMCPGateway || mcpgateway.RequiresGateway(raw) {
			return nil, false, ErrUnavailable
		}
		return raw, false, nil
	}
	prepared, err := s.mcpGateway.Prepare(ctx, api.BindingRequest{
		OwnerUserID: p.SubjectID, WorkspaceID: workspaceID, EnvironmentID: environmentID,
		AssetID: assetID, Version: version, Purpose: mcpgateway.BindingPurpose(ctx),
		Source: source, CredentialRevisions: revisions,
		ScopedAllowedTools: scope.allowed, ScopedDeniedTools: scope.denied, ManagedScope: scope.managed,
	})
	if err != nil {
		return nil, false, err
	}
	authType := strings.ToLower(strings.TrimSpace(source.Auth.Type))
	if scope.managed != nil && (authType == "oauth" || authType == api.AuthTypeEnterpriseConnector) &&
		prepared.AuthStatus != "" && prepared.AuthStatus != "authorized" && prepared.AuthStatus != "connected" {
		return nil, false, &CredentialsRequiredError{AuthType: authType, Status: prepared.AuthStatus}
	}
	content, err := mcpgateway.RuntimeContent(name, prepared)
	return content, true, err
}

// CredentialRevisions 返回本次解析的凭据代际；Gateway 据此拒绝迟到的旧投影覆盖新凭据。
// 用户、环境、资产由绑定身份隔离，平台值和个人值使用不同键空间。
func CredentialRevisions(snapshot UseSnapshot) map[string]uint64 {
	revisions := make(map[string]uint64, len(snapshot.FrozenValues))
	for _, value := range snapshot.FrozenValues {
		prefix := "artifact."
		switch value.ArtifactKind {
		case variableKind:
			prefix = "env."
		case "":
			prefix = "platform."
		}
		revisions[prefix+value.Key] = value.Revision
	}
	return revisions
}

// currentMCPSource 保留精确发布定义，但重读当前凭据。历史任务快照仅提供溯源，
// 不能把已旋转或已删除的个人密钥重新写入多个任务共享的 Gateway 绑定。
func (s *Service) currentMCPSource(ctx context.Context, p iam.Principal, workspaceID, environmentID, assetID, version, templateVersion string) (json.RawMessage, map[string]uint64, error) {
	// 调用方已通过 ResolveForUse 验证主体、资产和精确版本。
	artifact := ArtifactRef{Kind: ArtifactMCP, ID: assetID, Version: version}
	environment, err := s.repository.GetEnvironment(ctx, environmentID)
	if err != nil {
		return nil, nil, err
	}
	if !canReadEnvironment(p, environment) {
		return nil, nil, ErrForbidden
	}
	release, personal, err := s.release(ctx, p, artifact, templateVersion)
	if err != nil {
		return nil, nil, err
	}
	owner := ""
	if personal {
		owner = p.SubjectID
	}
	legacy := ""
	if environment.OwnerUserID != "" && len(release.OwnKeys) > 0 {
		legacy = "default"
	}
	values, missing, credentials, err := s.resolveValuesWithLegacy(ctx, owner, bindingPlatformKeys(release.Content, release.PlatformKeys), release.OwnKeys, environmentID, legacy, artifact)
	if err != nil {
		return nil, nil, err
	}
	if len(missing) > 0 {
		return nil, nil, ErrMissingKeys
	}
	raw, err := render(release.Content, values)
	return raw, CredentialRevisions(UseSnapshot{FrozenValues: credentials}), err
}

func (s *Service) prepareRuntimeMCP(ctx context.Context, p iam.Principal, workspaceID, environmentID string, binding artifactruntime.Binding, templateVersion string, frozen json.RawMessage, managedScope *api.ManagedToolScope) (json.RawMessage, bool, error) {
	scope, err := s.runtimeMCPToolScope(ctx, binding)
	if err != nil {
		return nil, false, err
	}
	scope.managed = managedScope
	if s.mcpGateway == nil {
		return s.prepareMCP(ctx, p, workspaceID, environmentID, binding.ID, binding.Version, frozen, nil, scope)
	}
	raw, revisions, err := s.currentMCPSource(ctx, p, workspaceID, environmentID, binding.ID, binding.Version, templateVersion)
	if err != nil {
		return nil, false, err
	}
	return s.prepareMCP(ctx, p, workspaceID, environmentID, binding.ID, binding.Version, raw, revisions, scope)
}

func (s *Service) SetMCPAssetPolicyReader(reader MCPAssetPolicyReader) {
	s.mcpAssetPolicy = reader
}

func (s *Service) runtimeMCPToolScope(ctx context.Context, binding artifactruntime.Binding) (mcpToolScope, error) {
	if !binding.EnforceMCPToolPolicies && len(binding.MCPToolPolicies) == 0 {
		return mcpToolScope{allowed: binding.AllowedTools, restricted: binding.AllowedTools != nil}, nil
	}
	if s.mcpAssetPolicy == nil {
		return mcpToolScope{}, fmt.Errorf("%w: Marketplace MCP policy reader unavailable", ErrUnavailable)
	}
	baseline, err := s.mcpAssetPolicy.EffectiveMCPAssetPolicy(ctx, binding.ID)
	if err != nil {
		return mcpToolScope{}, err
	}

	return automaticMCPToolScope(binding.AllowedTools, binding.MCPToolPolicies, baseline), nil
}
