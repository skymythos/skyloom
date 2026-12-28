package skybotcapabilities

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/mcpgateway"
	environmentconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	mcpgatewayapi "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	skillbundle "github.com/SkyMythos-ai/fusion-harness/libraries/platform/capabilitybundle"
)

// SkillFileBundle 表示供隔离本地会话按需物化或读取的已安装 Skill 包。
type SkillFileBundle struct {
	ID          string
	Name        string
	Description string
	Version     string
	Digest      string
	Files       []skillbundle.File
}

// SkippedCapability 记录本轮因缺凭据或无权限被软跳过的能力提示。
type SkippedCapability struct {
	Kind   string
	ID     string
	Name   string
	Status string
	Reason string
}

// RuntimeResolution 包含一次会话或云电脑调谐所需的完整已安装能力快照。
type RuntimeResolution struct {
	Revision      uint64
	DesiredDigest string
	Items         []InstalledCapability
	Reconcile     artifactruntime.ReconcileRequest
	MCPServers    []native.MCPServer
	MCPBindings   []artifactruntime.Binding
	SkillBundles  []SkillFileBundle
	SkippedMCPs   []SkippedCapability
}

type resolvedSource struct {
	id                string
	kind              string
	sourceType        string
	name              string
	displayName       string
	description       string
	scope             string
	originWorkspaceID string
	version           string
	skillBundle       *capabilityregistry.InstallableSkillBundle
}

// ResolveActiveForRuntime 解析用户当前所有已安装并启用的能力，对未授权或不可用条目实行单点软跳过。
func (s *Service) ResolveActiveForRuntime(ctx context.Context, principal identity.Principal, workspaceID, useID string) (RuntimeResolution, error) {
	if err := validPrincipal(principal); err != nil {
		return RuntimeResolution{}, err
	}
	records, revision, err := s.repo.List(ctx, principal.SubjectID)
	if err != nil {
		return RuntimeResolution{}, err
	}
	return s.resolveRecords(ctx, principal, workspaceID, useID, records, revision)
}

// EnsureSandboxReconciled 在云电脑已在线时幂等核对并补齐最新能力快照，绝不主动唤醒已停止的云电脑。
func (s *Service) EnsureSandboxReconciled(ctx context.Context, principal identity.Principal, workspaceID, useID string) (RuntimeResolution, error) {
	resolution, err := s.ResolveActiveForRuntime(ctx, principal, workspaceID, useID)
	if err != nil || s.sandbox == nil || (resolution.Revision == 0 && len(resolution.Items) == 0) {
		return resolution, err
	}
	status, state, statusErr := s.sandbox.ReconcileStatus(ctx, principal)
	if isSandboxSynchronized(status, state, statusErr, resolution) || state == SyncNoSandbox {
		return resolution, nil
	}
	_, _, _ = s.sandbox.ReconcileArtifacts(ctx, principal, resolution.Reconcile)
	return resolution, nil
}

func isSandboxSynchronized(status artifactruntime.ReconcileStatus, state string, err error, resolution RuntimeResolution) bool {
	return err == nil &&
		state == "" &&
		status.Revision == resolution.Revision &&
		status.AppliedDigest == resolution.DesiredDigest &&
		status.Status == artifactruntime.InstallationInstalled
}

func (s *Service) resolveRecords(ctx context.Context, principal identity.Principal, workspaceID, useID string, records []InstalledCapabilityRecord, revision uint64) (RuntimeResolution, error) {
	out := RuntimeResolution{
		Revision: revision,
		Items:    make([]InstalledCapability, 0, len(records)),
		Reconcile: artifactruntime.ReconcileRequest{
			Revision: revision,
			Payload:  artifactruntime.Payload{EnvironmentID: artifactruntime.DefaultEnvironmentID},
		},
	}
	for _, record := range records {
		item, config, server, bundle, skipped := s.resolveOne(ctx, principal, workspaceID, useID, record)
		out.Items = append(out.Items, item)
		if !record.Enabled {
			continue
		}
		if skipped != nil {
			if record.Kind == KindMCP {
				out.SkippedMCPs = append(out.SkippedMCPs, *skipped)
			}
			continue
		}
		if config != nil {
			out.Reconcile.Payload.Configurations = append(out.Reconcile.Payload.Configurations, *config)
		}
		if server != nil {
			out.MCPServers = append(out.MCPServers, *server)
			out.MCPBindings = append(out.MCPBindings, artifactruntime.Binding{
				Kind: KindMCP, ID: record.CapabilityID, Version: config.Binding.Version, TemplateVersion: config.Binding.TemplateVersion,
			})
		}
		if bundle != nil {
			out.SkillBundles = append(out.SkillBundles, *bundle)
		}
	}
	out.DesiredDigest = computePayloadDigest(out.Reconcile.Payload)
	out.Reconcile.DesiredDigest = out.DesiredDigest
	if out.Reconcile.Revision == 0 {
		out.Reconcile.Revision = 1
	}
	return out, nil
}

func (s *Service) resolveOne(ctx context.Context, principal identity.Principal, workspaceID, useID string, record InstalledCapabilityRecord) (InstalledCapability, *artifactruntime.Configuration, *native.MCPServer, *SkillFileBundle, *SkippedCapability) {
	baseItem := InstalledCapability{
		Kind: record.Kind, ID: record.CapabilityID, SourceType: record.SourceType,
		Name: record.CapabilityID, DisplayName: record.CapabilityID,
		Scope: "workspace", OriginWorkspaceID: record.OriginWorkspaceID,
		Enabled: record.Enabled, Status: StatusUnavailable,
		InstalledAt: record.InstalledAt, UpdatedAt: record.UpdatedAt,
	}
	hintWS := effectiveWorkspaceHint(principal, workspaceID, record.OriginWorkspaceID)
	src, err := s.lookupSource(ctx, principal, record.Kind, record.CapabilityID, hintWS)
	if err != nil {
		baseItem.Status = StatusUnavailable
		baseItem.StatusReason = classifySourceError(err)
		return baseItem, nil, nil, nil, &SkippedCapability{Kind: record.Kind, ID: record.CapabilityID, Name: baseItem.DisplayName, Status: baseItem.Status, Reason: baseItem.StatusReason}
	}
	baseItem.SourceType = src.sourceType
	baseItem.Name = src.name
	baseItem.DisplayName = src.displayName
	baseItem.Description = src.description
	baseItem.Scope = src.scope
	baseItem.OriginWorkspaceID = src.originWorkspaceID

	if src.kind == KindSkill {
		return s.resolveSkillRecord(baseItem, src)
	}
	return s.resolveMCPRecord(ctx, principal, hintWS, useID, baseItem, src)
}

func (s *Service) resolveSkillRecord(item InstalledCapability, src resolvedSource) (InstalledCapability, *artifactruntime.Configuration, *native.MCPServer, *SkillFileBundle, *SkippedCapability) {
	if src.skillBundle == nil || len(src.skillBundle.Files) == 0 {
		item.Status = StatusUnavailable
		item.StatusReason = "skill_bundle_unavailable"
		return item, nil, nil, nil, &SkippedCapability{Kind: item.Kind, ID: item.ID, Name: item.DisplayName, Status: item.Status, Reason: item.StatusReason}
	}
	rawContent, err := marshalSkillFiles(src.skillBundle.Files)
	if err != nil {
		item.Status = StatusDegraded
		item.StatusReason = "invalid_skill_bundle"
		return item, nil, nil, nil, &SkippedCapability{Kind: item.Kind, ID: item.ID, Name: item.DisplayName, Status: item.Status, Reason: item.StatusReason}
	}
	digest := sha256Hex(rawContent)
	sourceDigest := src.skillBundle.SHA256
	if sourceDigest == "" {
		sourceDigest = digest
	}
	version := src.version
	if version == "" {
		version = "current"
	}
	item.Status = StatusReady
	cfg := &artifactruntime.Configuration{
		Name:         src.name,
		Binding:      artifactruntime.Binding{Kind: KindSkill, ID: src.id, Version: version},
		Digest:       digest,
		SourceDigest: sourceDigest,
		Content:      rawContent,
	}
	bundle := &SkillFileBundle{ID: src.id, Name: src.name, Description: src.description, Version: version, Digest: sourceDigest, Files: src.skillBundle.Files}
	return item, cfg, nil, bundle, nil
}

func (s *Service) resolveMCPRecord(ctx context.Context, principal identity.Principal, workspaceID, useID string, item InstalledCapability, src resolvedSource) (InstalledCapability, *artifactruntime.Configuration, *native.MCPServer, *SkillFileBundle, *SkippedCapability) {
	if s.mcpRuntime == nil || workspaceID == "" {
		item.Status = StatusDegraded
		item.StatusReason = "mcp_runtime_unavailable"
		return item, nil, nil, nil, &SkippedCapability{Kind: item.Kind, ID: item.ID, Name: item.DisplayName, Status: item.Status, Reason: item.StatusReason}
	}
	version := "current"
	if src.sourceType == SourceCapability && src.version != "" {
		version = src.version
	}
	selection := &artifactruntime.Selection{
		EnvironmentID: artifactruntime.DefaultEnvironmentID,
		Artifacts:     []artifactruntime.Binding{{Kind: KindMCP, ID: src.id, Version: version, TemplateVersion: version}},
	}
	payload, err := s.mcpRuntime.ResolveRuntime(ctx, principal, workspaceID, useID+":"+src.id, selection)
	if err != nil {
		status, reason := classifyMCPError(err)
		item.Status = status
		item.StatusReason = reason
		return item, nil, nil, nil, &SkippedCapability{Kind: item.Kind, ID: item.ID, Name: item.DisplayName, Status: status, Reason: reason}
	}
	if len(payload.Configurations) == 0 {
		item.Status = StatusDegraded
		item.StatusReason = "mcp_empty_configuration"
		return item, nil, nil, nil, &SkippedCapability{Kind: item.Kind, ID: item.ID, Name: item.DisplayName, Status: item.Status, Reason: item.StatusReason}
	}
	if authRequired, reason := s.checkOAuthRequired(ctx, principal, workspaceID, useID, src.id, version); authRequired {
		item.Status = StatusAuthRequired
		item.StatusReason = reason
		return item, nil, nil, nil, &SkippedCapability{Kind: item.Kind, ID: item.ID, Name: item.DisplayName, Status: StatusAuthRequired, Reason: reason}
	}
	cfg := payload.Configurations[0]
	cfg.Name = src.name
	server, err := toNativeMCPServer(src.name, cfg)
	if err != nil {
		item.Status = StatusDegraded
		item.StatusReason = "invalid_mcp_configuration"
		return item, nil, nil, nil, &SkippedCapability{Kind: item.Kind, ID: item.ID, Name: item.DisplayName, Status: item.Status, Reason: item.StatusReason}
	}
	s.applyMarketplacePolicyHints(ctx, src.id, &server)
	item.Status = StatusReady
	return item, &cfg, &server, nil, nil
}

type mcpAssetPolicyReader interface {
	EffectiveMCPAssetPolicy(ctx context.Context, assetID string) (assetlibrary.MCPAssetPolicy, error)
}

func (s *Service) applyMarketplacePolicyHints(ctx context.Context, assetID string, server *native.MCPServer) {
	if s == nil || s.assets == nil || server == nil || assetID == "" {
		return
	}
	reader, ok := s.assets.(mcpAssetPolicyReader)
	if !ok {
		return
	}
	pol, err := reader.EffectiveMCPAssetPolicy(ctx, assetID)
	if err != nil {
		return
	}
	server.DefaultToolPolicy, server.ToolPolicies = assetlibrary.ProjectMCPToolHints(pol)
}

func (s *Service) checkOAuthRequired(ctx context.Context, principal identity.Principal, workspaceID, useID, assetID, version string) (bool, string) {
	gateway := s.mcpRuntime.MCPGateway()
	if gateway == nil {
		return false, ""
	}
	snapshot, err := s.mcpRuntime.ResolvePersonalForUse(ctx, principal, environmentconfig.ResolveRequest{
		ArtifactKind: environmentconfig.ArtifactMCP, ArtifactID: assetID, ArtifactVersion: version,
		WorkspaceID: workspaceID, TemplateVersion: version, EnvironmentID: artifactruntime.DefaultEnvironmentID,
		UseID: useID + ":oauth-check:" + assetID,
	})
	if err != nil {
		return false, ""
	}
	_, source, parseErr := mcpgateway.ParseSource(snapshot.RenderedContent)
	if parseErr != nil || source.Auth.Type != "oauth" {
		return false, ""
	}
	prepared, prepErr := gateway.Prepare(ctx, mcpgatewayBindingRequest(principal.SubjectID, workspaceID, assetID, version, source, snapshot))
	if prepErr != nil {
		return true, "oauth_authorization_required"
	}
	if prepared.AuthStatus != "authorized" && prepared.AuthStatus != "not_required" {
		return true, "oauth_" + prepared.AuthStatus
	}
	return false, ""
}

func mcpgatewayBindingRequest(userID, workspaceID, assetID, version string, source mcpgatewayapi.Source, snapshot environmentconfig.UseSnapshot) mcpgatewayapi.BindingRequest {
	envID := snapshot.EnvironmentID
	if envID == "" {
		envID = artifactruntime.DefaultEnvironmentID
	}
	return mcpgatewayapi.BindingRequest{
		CredentialRevisions: environmentconfig.CredentialRevisions(snapshot),
		OwnerUserID:         userID,
		WorkspaceID:         workspaceID,
		EnvironmentID:       envID,
		AssetID:             assetID,
		Version:             version,
		Source:              source,
	}
}

func computePayloadDigest(payload artifactruntime.Payload) string {
	raw, _ := json.Marshal(payload)
	return sha256Hex(raw)
}

func sha256Hex(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
