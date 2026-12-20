// Package capabilityprovisioner translates the immutable capability registry
// release identities into provider-neutral Sandbox input. It never resolves a
// floating reference from inside a Sandbox.
package capabilityprovisioner

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"time"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	stageregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/worknode"
	flowplanner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
	"gopkg.in/yaml.v3"
)

var (
	ErrInvalidConfig        = errors.New("invalid capability provisioner configuration")
	ErrInvalidMCP           = errors.New("invalid MCP capability manifest")
	ErrCapabilityGap        = errors.New("required capability is not available in the authorized planning snapshot")
	ErrCapabilityDigest     = errors.New("capability release digest changed after planning")
	ErrUnauthorizedDownload = errors.New("unauthorized capability download")
)

const (
	remoteMCPPortBase = 18100
	localMCPPortBase  = 28000
)

var (
	connectorSlotPattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)
	headerNamePattern    = regexp.MustCompile(`^[A-Za-z0-9-]+$`)
	environmentPattern   = regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)
)

type Config struct {
	WorkNodes       stageregistry.Service
	Capabilities    capabilityregistry.Service
	Blobs           capabilityregistry.BlobStore
	TokenKey        []byte
	RegistryBaseURL string
	EgressProxyURL  string
	TokenTTL        time.Duration
	Now             func() time.Time
	// MCPPolicy 是远端 MCP 地址的平台策略。零值只允许 HTTPS 公网地址。
	MCPPolicy mcpendpoint.Policy
}

type Provisioner struct {
	worknodes    stageregistry.Service
	capabilities capabilityregistry.Service
	blobs        capabilityregistry.BlobStore
	tokenKey     []byte
	baseURL      *url.URL
	egressProxy  *url.URL
	tokenTTL     time.Duration
	now          func() time.Time
	mcpPolicy    mcpendpoint.Policy
	marketplace  MarketplaceMCPSource
	gatewayURL   string
}

type Request struct {
	TaskID                string
	WorkspaceID           string
	FlowID                string
	FlowVersion           string
	FrozenFlow            *flowplanner.Snapshot
	ArtifactConfiguration *artifactruntime.Selection
}

type Result struct {
	Lock              sandbox.CapabilityLock
	DownloadToken     string
	DownloadExpiresAt time.Time
	MCPSecrets        map[string]sandbox.SecretMaterial
}

func New(config Config) (*Provisioner, error) {
	if config.WorkNodes == nil || config.Capabilities == nil || config.Blobs == nil || len(config.TokenKey) < 32 || strings.TrimSpace(config.RegistryBaseURL) == "" || strings.TrimSpace(config.EgressProxyURL) == "" {
		return nil, ErrInvalidConfig
	}
	baseURL, err := url.Parse(config.RegistryBaseURL)
	if err != nil || baseURL.Scheme == "" || baseURL.Host == "" {
		return nil, ErrInvalidConfig
	}
	egressProxy, err := url.Parse(config.EgressProxyURL)
	if err != nil || egressProxy.Scheme != "http" || egressProxy.Host == "" || egressProxy.User != nil || egressProxy.Path != "" || egressProxy.RawQuery != "" || egressProxy.Fragment != "" {
		return nil, ErrInvalidConfig
	}
	if config.TokenTTL <= 0 {
		config.TokenTTL = 2 * time.Hour
	}
	if config.Now == nil {
		config.Now = time.Now
	}
	return &Provisioner{worknodes: config.WorkNodes, capabilities: config.Capabilities, blobs: config.Blobs, tokenKey: append([]byte(nil), config.TokenKey...), baseURL: baseURL, egressProxy: egressProxy, tokenTTL: config.TokenTTL, now: config.Now, mcpPolicy: config.MCPPolicy}, nil
}

// Prepare 冻结精确能力与阶段拓扑；市场远程 MCP 的地址由后续环境配置填入，
// 调用方必须应用该配置并通过完整运行锁校验，才能创建 Sandbox。
func (p *Provisioner) Prepare(ctx context.Context, principal identity.Principal, request Request) (Result, error) {
	if p == nil || request.TaskID == "" || request.WorkspaceID == "" || request.FrozenFlow == nil {
		return Result{}, ErrInvalidConfig
	}
	plannedStages, err := p.resolvePlannedStages(request)
	if err != nil {
		return Result{}, err
	}
	marketplace, err := p.resolveMarketplaceMCP(ctx, principal, request, plannedStages)
	if err != nil {
		return Result{}, err
	}
	references := make([]capabilityregistry.CapabilityReference, 0)
	stageReferences := make(map[string][]capabilityregistry.CapabilityReference, len(plannedStages))
	for _, worknode := range plannedStages {
		for _, value := range worknode.Skills {
			reference, err := parseSkillReference(value)
			if err != nil {
				return Result{}, fmt.Errorf("worknode %s skill %q: %w", worknode.WorkNodeID, value, err)
			}
			references = append(references, reference)
			stageReferences[worknode.WorkNodeID] = append(stageReferences[worknode.WorkNodeID], reference)
		}
		for _, value := range worknode.MCP {
			reference, err := parseMCPReference(value)
			if err != nil {
				return Result{}, fmt.Errorf("worknode %s MCP %q: %w", worknode.WorkNodeID, value, err)
			}
			if !isMarketplaceMCP(reference.Name) {
				references = append(references, reference)
			}
			stageReferences[worknode.WorkNodeID] = append(stageReferences[worknode.WorkNodeID], reference)
		}
	}
	if len(references) == 0 && len(marketplace) == 0 {
		return Result{}, nil
	}
	resolved, err := p.resolveRegistryCapabilities(ctx, principal, request.WorkspaceID, references)
	if err != nil {
		return Result{}, fmt.Errorf("resolve task capabilities: %w", err)
	}
	if err := verifyAuthorizedCapabilityAssets(*request.FrozenFlow, references, resolved.Locks); err != nil {
		return Result{}, err
	}
	lock := sandbox.CapabilityLock{Version: sandbox.CapabilityLockVersion, Skills: make([]sandbox.SkillBundleLock, 0, len(resolved.Locks)), StageProfiles: make([]sandbox.StageCapabilityProfile, 0, len(plannedStages))}
	byNameLock := make(map[string]sandbox.SkillBundleLock, len(resolved.Locks))
	byMCPName := make(map[string]string, len(resolved.Locks))
	digests := make([]string, 0, len(resolved.Locks))
	mcpCapabilities, err := p.mcpCapabilities(ctx, principal, request.WorkspaceID, resolved.Locks)
	if err != nil {
		return Result{}, err
	}
	mcpSecrets := make(map[string]sandbox.SecretMaterial)
	for _, resolvedLock := range resolved.Locks {
		id := registryRuntimeID(resolvedLock.Scope, resolvedLock.WorkspaceID, resolvedLock.Name)
		if id == "" {
			return Result{}, capabilityregistry.ErrInvalid
		}
		if resolvedLock.Kind == capabilityregistry.KindMCP {
			if _, exists := byMCPName[resolvedLock.Name]; exists {
				continue
			}
			capability, exists := mcpCapabilities[capabilityIdentity(resolvedLock)]
			if !exists {
				return Result{}, fmt.Errorf("%w: release metadata missing for %s@%s", ErrInvalidMCP, resolvedLock.Name, resolvedLock.Version)
			}
			release, exists := releaseByVersion(capability.Releases, resolvedLock.Version)
			if !exists || release.ManifestSHA != resolvedLock.ManifestSHA256 {
				return Result{}, fmt.Errorf("%w: frozen release missing for %s@%s", ErrInvalidMCP, resolvedLock.Name, resolvedLock.Version)
			}
			definition, parseErr := parseMCPManifest(release.Manifest.Raw, p.mcpPolicy)
			if parseErr != nil {
				return Result{}, fmt.Errorf("%w: %s@%s: %v", ErrInvalidMCP, resolvedLock.Name, resolvedLock.Version, parseErr)
			}
			switch definition.Type {
			case "local":
				lock.LocalMCP = append(lock.LocalMCP, sandbox.LocalMCPLock{ID: id, ServerName: resolvedLock.Name, Version: resolvedLock.Version, Image: definition.Image, Transport: definition.Transport, Port: localMCPPortBase + len(lock.LocalMCP), EndpointPath: definition.EndpointPath, HealthPath: definition.HealthPath, Required: resolvedLock.Reference.Required, ConnectorSlots: append([]string(nil), definition.ConnectorSlots...)})
			case "remote":
				lock.RemoteMCP = append(lock.RemoteMCP, sandbox.RemoteMCPLock{ID: id, ServerName: resolvedLock.Name, Version: resolvedLock.Version, URL: definition.URL, Transport: definition.Transport, ProxyPort: remoteMCPPortBase + len(lock.RemoteMCP), EndpointPath: definition.EndpointPath, HealthPath: definition.HealthPath, Required: resolvedLock.Reference.Required, ConnectorSlots: append([]string(nil), definition.ConnectorSlots...), CredentialHeaders: cloneStringMap(definition.CredentialHeaders), EgressProxyURL: p.egressProxy.String(), EgressProxyTaskID: request.TaskID, EgressProxyTokenEnv: "FUSION_MCP_EGRESS_TOKEN"})
				mcpSecrets[id] = sandbox.SecretMaterial{}
			}
			byMCPName[resolvedLock.Name] = id
			continue
		}
		if resolvedLock.Kind != capabilityregistry.KindSkill {
			return Result{}, fmt.Errorf("unsupported capability kind %q", resolvedLock.Kind)
		}
		if resolvedLock.SHA256 == "" {
			return Result{}, fmt.Errorf("skill %s has no bundle digest", resolvedLock.Name)
		}
		digest := resolvedLock.SHA256
		if _, exists := byNameLock[resolvedLock.Name]; exists {
			continue
		}
		lockSkill := sandbox.SkillBundleLock{ID: id, SkillName: resolvedLock.Name, Version: resolvedLock.Version, Digest: "sha256:" + digest, BlobRef: digest, DownloadURL: p.downloadURL(digest), EntryPoint: "SKILL.md", Required: resolvedLock.Reference.Required}
		byNameLock[resolvedLock.Name] = lockSkill
		digests = append(digests, digest)
	}
	p.appendMarketplaceMCP(&lock, marketplace, byMCPName, mcpSecrets)
	for _, worknode := range plannedStages {
		profile := sandbox.StageCapabilityProfile{WorkNodeID: worknode.WorkNodeID, Skills: []string{}, MCP: []string{}}
		for _, reference := range stageReferences[worknode.WorkNodeID] {
			if reference.Kind == capabilityregistry.KindMCP {
				id, exists := byMCPName[reference.Name]
				if !exists {
					return Result{}, fmt.Errorf("resolved MCP lock missing for %s", reference.Name)
				}
				profile.MCP = append(profile.MCP, id)
				continue
			}
			locked, exists := byNameLock[reference.Name]
			if !exists {
				return Result{}, fmt.Errorf("resolved skill lock missing for %s", reference.Name)
			}
			profile.Skills = append(profile.Skills, locked.ID)
		}
		lock.StageProfiles = append(lock.StageProfiles, profile)
	}
	for _, name := range sortedSkillNames(byNameLock) {
		lock.Skills = append(lock.Skills, byNameLock[name])
	}
	token := ""
	var downloadExpiresAt time.Time
	if len(digests) > 0 {
		token, downloadExpiresAt, err = p.signDownloadToken(request.TaskID, digests)
		if err != nil {
			return Result{}, err
		}
	}
	return Result{Lock: lock, DownloadToken: token, DownloadExpiresAt: downloadExpiresAt, MCPSecrets: mcpSecrets}, nil
}

// PrepareFrozen reauthorizes an existing immutable CapabilityLock and renews
// only its short-lived delivery material. It deliberately reads exact Release
// versions, including historical Yanked releases, and never resolves tags.
func (p *Provisioner) PrepareFrozen(ctx context.Context, principal identity.Principal, workspaceID, taskID string, frozen sandbox.CapabilityLock) (Result, error) {
	if p == nil || strings.TrimSpace(workspaceID) == "" || strings.TrimSpace(taskID) == "" {
		return Result{}, ErrInvalidConfig
	}
	if err := sandbox.ValidateCapabilityLock(frozen); err != nil {
		return Result{}, fmt.Errorf("%w: frozen capability lock: %v", ErrInvalidConfig, err)
	}
	if frozen.Empty() {
		return Result{Lock: frozen}, nil
	}

	capabilities := make(map[string]capabilityregistry.Capability, len(frozen.Skills)+len(frozen.LocalMCP)+len(frozen.RemoteMCP))
	for _, kind := range frozenCapabilityKinds(frozen) {
		visible, err := p.capabilities.List(ctx, principal, capabilityregistry.ListRequest{WorkspaceID: workspaceID, Kind: kind, IncludeDeprecated: true, IncludeInternal: true})
		if err != nil {
			return Result{}, fmt.Errorf("reauthorize frozen capabilities: %w", err)
		}
		for _, capability := range visible {
			capabilities[registryRuntimeID(capability.Scope, capability.WorkspaceID, capability.Name)] = capability
		}
	}

	digests := make([]string, 0, len(frozen.Skills))
	for _, skill := range frozen.Skills {
		capability, release, ok := frozenRelease(capabilities, skill.ID, capabilityregistry.KindSkill, skill.SkillName, skill.Version)
		if !ok {
			return Result{}, frozenCapabilityMismatch(skill.ID, skill.Version)
		}
		expected := sandbox.SkillBundleLock{
			ID: skill.ID, SkillName: capability.Name, Version: release.Version,
			Digest: "sha256:" + release.SHA256, BlobRef: release.SHA256,
			DownloadURL: p.downloadURL(release.SHA256), EntryPoint: "SKILL.md", Required: skill.Required,
		}
		if !reflect.DeepEqual(expected, skill) {
			return Result{}, frozenCapabilityMismatch(skill.ID, skill.Version)
		}
		digests = append(digests, release.SHA256)
	}

	if err := p.verifyFrozenStdioMCP(ctx, principal, workspaceID, frozen.StdioMCP); err != nil {
		return Result{}, err
	}
	mcpSecrets := make(map[string]sandbox.SecretMaterial, len(frozen.RemoteMCP))
	for index, server := range frozen.LocalMCP {
		_, release, definition, err := frozenMCPRelease(p.mcpPolicy, capabilities, server.ID, server.ServerName, server.Version)
		if err != nil {
			return Result{}, err
		}
		expected := sandbox.LocalMCPLock{ID: server.ID, ServerName: server.ServerName, Version: release.Version, Image: definition.Image, Transport: definition.Transport, Port: localMCPPortBase + index, EndpointPath: definition.EndpointPath, HealthPath: definition.HealthPath, Required: server.Required, ConnectorSlots: append([]string(nil), definition.ConnectorSlots...)}
		if !reflect.DeepEqual(expected, server) {
			return Result{}, frozenCapabilityMismatch(server.ID, server.Version)
		}
	}
	for index, server := range frozen.RemoteMCP {
		if isMarketplaceMCP(server.ID) {
			if err := p.verifyFrozenMarketplaceMCP(ctx, principal, workspaceID, index, server); err != nil {
				return Result{}, err
			}
			mcpSecrets[server.ID] = sandbox.SecretMaterial{}
			continue
		}
		_, release, definition, err := frozenMCPRelease(p.mcpPolicy, capabilities, server.ID, server.ServerName, server.Version)
		if err != nil {
			return Result{}, err
		}
		expected := sandbox.RemoteMCPLock{ID: server.ID, ServerName: server.ServerName, Version: release.Version, URL: definition.URL, Transport: definition.Transport, ProxyPort: remoteMCPPortBase + index, EndpointPath: definition.EndpointPath, HealthPath: definition.HealthPath, Required: server.Required, ConnectorSlots: append([]string(nil), definition.ConnectorSlots...), CredentialHeaders: cloneStringMap(definition.CredentialHeaders), EgressProxyURL: p.egressProxy.String(), EgressProxyTaskID: taskID, EgressProxyTokenEnv: "FUSION_MCP_EGRESS_TOKEN"}
		expected, err = p.frozenGatewayLock(expected, server)
		if err != nil {
			return Result{}, err
		}
		if !reflect.DeepEqual(expected, server) {
			return Result{}, frozenCapabilityMismatch(server.ID, server.Version)
		}
		mcpSecrets[server.ID] = sandbox.SecretMaterial{}
	}

	token := ""
	var downloadExpiresAt time.Time
	var err error
	if len(digests) > 0 {
		token, downloadExpiresAt, err = p.signDownloadToken(taskID, digests)
		if err != nil {
			return Result{}, err
		}
	}
	return Result{Lock: frozen, DownloadToken: token, DownloadExpiresAt: downloadExpiresAt, MCPSecrets: mcpSecrets}, nil
}

func frozenCapabilityKinds(lock sandbox.CapabilityLock) []capabilityregistry.Kind {
	result := make([]capabilityregistry.Kind, 0, 2)
	if len(lock.Skills) > 0 {
		result = append(result, capabilityregistry.KindSkill)
	}
	if hasRegistryMCP(lock) {
		result = append(result, capabilityregistry.KindMCP)
	}
	return result
}

func registryRuntimeID(scope capabilityregistry.Scope, workspaceID, name string) string {
	switch scope {
	case capabilityregistry.ScopeWorkspace:
		return "workspace/" + workspaceID + "/" + name
	case capabilityregistry.ScopePublic:
		return "public/" + name
	default:
		return ""
	}
}

func frozenRelease(capabilities map[string]capabilityregistry.Capability, id string, kind capabilityregistry.Kind, name, version string) (capabilityregistry.Capability, capabilityregistry.Release, bool) {
	capability, exists := capabilities[id]
	if !exists || capability.Kind != kind || capability.Name != name {
		return capabilityregistry.Capability{}, capabilityregistry.Release{}, false
	}
	release, exists := releaseByVersion(capability.Releases, version)
	return capability, release, exists
}

func frozenCapabilityMismatch(id, version string) error {
	return fmt.Errorf("%w: frozen release %s@%s no longer matches registry metadata", ErrCapabilityDigest, id, version)
}

func verifyAuthorizedCapabilityAssets(snapshot flowplanner.Snapshot, references []capabilityregistry.CapabilityReference, locks []capabilityregistry.CapabilityLock) error {
	// Snapshots created before the dynamic planning contract did not persist a
	// query ledger. They remain readable for restore, while every newly planned
	// snapshot carries AuthorizedAssets and is checked by exact digest here.
	if len(snapshot.AuthorizedAssets) == 0 {
		return nil
	}
	authorized := make(map[string][]flowplanner.PlanningAssetReference)
	for _, asset := range snapshot.AuthorizedAssets {
		if asset.Kind != flowplanner.PlanningAssetSkill && asset.Kind != flowplanner.PlanningAssetMCP {
			continue
		}
		authorized[string(asset.Kind)+"\x00"+asset.Name] = append(authorized[string(asset.Kind)+"\x00"+asset.Name], asset)
	}
	for _, reference := range references {
		kind := flowplanner.PlanningAssetSkill
		if reference.Kind == capabilityregistry.KindMCP {
			kind = flowplanner.PlanningAssetMCP
		}
		var resolved *capabilityregistry.CapabilityLock
		for index := range locks {
			if locks[index].Kind == reference.Kind && locks[index].Name == reference.Name && (reference.Version == "latest" || locks[index].Version == reference.Version) {
				resolved = &locks[index]
				break
			}
		}
		if resolved == nil {
			return fmt.Errorf("%w: %s/%s", ErrCapabilityGap, kind, reference.Name)
		}
		matched := false
		for _, asset := range authorized[string(kind)+"\x00"+reference.Name] {
			if asset.Version == resolved.Version {
				matched = true
				if asset.Digest != resolved.SHA256 {
					return fmt.Errorf("%w: %s/%s@%s", ErrCapabilityDigest, kind, reference.Name, resolved.Version)
				}
				break
			}
		}
		if !matched {
			return fmt.Errorf("%w: %s/%s@%s", ErrCapabilityGap, kind, reference.Name, resolved.Version)
		}
	}
	return nil
}

type plannedStage struct {
	WorkNodeID string
	Skills     []string
	MCP        []string
}

func (p *Provisioner) resolvePlannedStages(request Request) ([]plannedStage, error) {
	if request.FrozenFlow == nil {
		return nil, ErrInvalidConfig
	}
	if request.FrozenFlow.TaskID != request.TaskID || request.FrozenFlow.WorkspaceID != request.WorkspaceID || flowplanner.VerifySnapshotDigest(*request.FrozenFlow) != nil {
		return nil, ErrInvalidConfig
	}
	result := make([]plannedStage, 0, len(request.FrozenFlow.WorkNodes))
	// 节点执行内容已冻结在可信快照中，目录删除或可见性变化不改写既有运行。
	for _, worknode := range request.FrozenFlow.WorkNodes {
		result = append(result, plannedStage{WorkNodeID: worknode.ID, Skills: append([]string(nil), worknode.Skills...), MCP: append([]string(nil), worknode.MCP...)})
	}
	return result, nil
}

func parseSkillReference(value string) (capabilityregistry.CapabilityReference, error) {
	return parseCapabilityReference(value, capabilityregistry.KindSkill)
}

func parseMCPReference(value string) (capabilityregistry.CapabilityReference, error) {
	return parseCapabilityReference(value, capabilityregistry.KindMCP)
}

func parseCapabilityReference(value string, kind capabilityregistry.Kind) (capabilityregistry.CapabilityReference, error) {
	name, constraint, found := strings.Cut(strings.TrimSpace(value), "@")
	if !found {
		constraint = "latest"
	}
	if name == "" || constraint == "" {
		return capabilityregistry.CapabilityReference{}, capabilityregistry.ErrInvalid
	}
	return capabilityregistry.CapabilityReference{Kind: kind, Name: name, Version: constraint, Required: true}, nil
}

func capabilityIdentity(lock capabilityregistry.CapabilityLock) string {
	return string(lock.Scope) + "\x00" + lock.WorkspaceID + "\x00" + lock.OwnerUserID + "\x00" + lock.Name
}

type mcpManifest struct {
	Spec struct {
		Type              string            `yaml:"type"`
		URL               string            `yaml:"url"`
		Image             string            `yaml:"image"`
		Transport         string            `yaml:"transport"`
		EndpointPath      string            `yaml:"endpointPath"`
		HealthPath        string            `yaml:"healthPath"`
		ConnectorSlots    []string          `yaml:"connectorSlots"`
		CredentialHeaders map[string]string `yaml:"credentialHeaders"`
	} `yaml:"spec"`
}

type mcpDefinition struct {
	Type              string
	URL               string
	Image             string
	Transport         string
	EndpointPath      string
	HealthPath        string
	ConnectorSlots    []string
	CredentialHeaders map[string]string
}

func parseMCPManifest(raw string, policy mcpendpoint.Policy) (mcpDefinition, error) {
	var manifest mcpManifest
	if err := yaml.Unmarshal([]byte(raw), &manifest); err != nil {
		return mcpDefinition{}, err
	}
	definition := mcpDefinition{
		Type:              strings.ToLower(strings.TrimSpace(manifest.Spec.Type)),
		URL:               strings.TrimSpace(manifest.Spec.URL),
		Image:             strings.TrimSpace(manifest.Spec.Image),
		Transport:         strings.TrimSpace(manifest.Spec.Transport),
		EndpointPath:      strings.TrimSpace(manifest.Spec.EndpointPath),
		HealthPath:        strings.TrimSpace(manifest.Spec.HealthPath),
		ConnectorSlots:    append([]string(nil), manifest.Spec.ConnectorSlots...),
		CredentialHeaders: cloneStringMap(manifest.Spec.CredentialHeaders),
	}
	for index := range definition.ConnectorSlots {
		definition.ConnectorSlots[index] = strings.ToLower(strings.TrimSpace(definition.ConnectorSlots[index]))
		if !connectorSlotPattern.MatchString(definition.ConnectorSlots[index]) {
			return mcpDefinition{}, errors.New("invalid MCP connector slot")
		}
	}
	sort.Strings(definition.ConnectorSlots)
	if hasDuplicates(definition.ConnectorSlots) {
		return mcpDefinition{}, errors.New("duplicate MCP connector slot")
	}
	for header, environment := range definition.CredentialHeaders {
		if !headerNamePattern.MatchString(header) || !environmentPattern.MatchString(environment) {
			return mcpDefinition{}, errors.New("invalid MCP credential header binding")
		}
	}
	if definition.Transport == "" {
		definition.Transport = "streamable-http"
	}
	if definition.HealthPath == "" {
		definition.HealthPath = "/healthz"
	}
	switch definition.Type {
	case "local":
		if definition.URL != "" || len(definition.CredentialHeaders) != 0 || !sandbox.DigestPinnedImage(definition.Image) {
			return mcpDefinition{}, errors.New("local MCP requires one digest-pinned image and no URL")
		}
		if definition.EndpointPath == "" {
			definition.EndpointPath = "/mcp"
		}
	case "remote":
		parsed, err := parseRemoteMCPURL(policy, definition.URL)
		if definition.Image != "" || err != nil {
			return mcpDefinition{}, errors.New("remote MCP requires one credential-free URL allowed by the MCP endpoint policy and no image")
		}
		if definition.EndpointPath == "" {
			definition.EndpointPath = parsed.EscapedPath()
			if definition.EndpointPath == "" || definition.EndpointPath == "/" {
				definition.EndpointPath = "/mcp"
			}
		} else if parsed.Path != "" && parsed.Path != "/" && parsed.EscapedPath() != definition.EndpointPath {
			return mcpDefinition{}, errors.New("remote MCP URL path conflicts with spec.endpointPath")
		}
		definition.URL = parsed.Scheme + "://" + parsed.Host
	default:
		return mcpDefinition{}, errors.New("spec.type must be local or remote")
	}
	return definition, nil
}

func frozenMCPRelease(policy mcpendpoint.Policy, capabilities map[string]capabilityregistry.Capability, id, name, version string) (capabilityregistry.Capability, capabilityregistry.Release, mcpDefinition, error) {
	capability, release, ok := frozenRelease(capabilities, id, capabilityregistry.KindMCP, name, version)
	if !ok {
		return capabilityregistry.Capability{}, capabilityregistry.Release{}, mcpDefinition{}, frozenCapabilityMismatch(id, version)
	}
	definition, err := parseMCPManifest(release.Manifest.Raw, policy)
	if err != nil {
		return capabilityregistry.Capability{}, capabilityregistry.Release{}, mcpDefinition{}, fmt.Errorf("%w: %s@%s: %w", ErrInvalidMCP, name, version, err)
	}
	return capability, release, definition, nil
}

func (p *Provisioner) mcpCapabilities(ctx context.Context, principal identity.Principal, workspaceID string, locks []capabilityregistry.CapabilityLock) (map[string]capabilityregistry.Capability, error) {
	hasMCP := false
	for _, lock := range locks {
		if lock.Kind == capabilityregistry.KindMCP {
			hasMCP = true
			break
		}
	}
	if !hasMCP {
		return map[string]capabilityregistry.Capability{}, nil
	}
	capabilities, err := p.capabilities.List(ctx, principal, capabilityregistry.ListRequest{WorkspaceID: workspaceID, Kind: capabilityregistry.KindMCP, IncludeDeprecated: true})
	if err != nil {
		return nil, fmt.Errorf("list resolved MCP releases: %w", err)
	}
	result := make(map[string]capabilityregistry.Capability, len(capabilities))
	for _, capability := range capabilities {
		key := string(capability.Scope) + "\x00" + capability.WorkspaceID + "\x00" + capability.OwnerUserID + "\x00" + capability.Name
		result[key] = capability
	}
	return result, nil
}

func releaseByVersion(releases []capabilityregistry.Release, version string) (capabilityregistry.Release, bool) {
	for _, release := range releases {
		if release.Version == version {
			return release, true
		}
	}
	return capabilityregistry.Release{}, false
}

func sortedSkillNames(locks map[string]sandbox.SkillBundleLock) []string {
	names := make([]string, 0, len(locks))
	for name := range locks {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
func (p *Provisioner) downloadURL(digest string) string {
	resolved := *p.baseURL
	resolved.Path = path.Join(strings.TrimSuffix(resolved.Path, "/"), "/internal/capabilities/", digest)
	return resolved.String()
}

func (p *Provisioner) DownloadHandler() http.Handler { return http.HandlerFunc(p.download) }

func (p *Provisioner) download(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writer.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if !strings.HasPrefix(request.URL.Path, "/internal/capabilities/") {
		http.NotFound(writer, request)
		return
	}
	digest := path.Base(request.URL.Path)
	if digest == "." || digest == "/" || !validDigest(digest) {
		http.NotFound(writer, request)
		return
	}
	token, ok := bearer(request.Header.Get("Authorization"))
	if !ok {
		http.Error(writer, "unauthorized", http.StatusUnauthorized)
		return
	}
	payload, err := p.verifyDownloadToken(token)
	if err != nil {
		http.Error(writer, "unauthorized", http.StatusUnauthorized)
		return
	}
	if !contains(payload.Digests, digest) {
		http.Error(writer, "forbidden", http.StatusForbidden)
		return
	}
	content, blob, err := p.blobs.Open(request.Context(), digest)
	if errors.Is(err, capabilityregistry.ErrBlobNotFound) {
		http.NotFound(writer, request)
		return
	}
	if err != nil {
		http.Error(writer, "capability blob unavailable", http.StatusInternalServerError)
		return
	}
	defer content.Close()
	writer.Header().Set("Content-Type", "application/zip")
	writer.Header().Set("Content-Length", fmt.Sprintf("%d", blob.Size))
	writer.Header().Set("ETag", `"sha256:`+digest+`"`)
	_, _ = io.Copy(writer, content)
}

func (p *Provisioner) verifyDownloadToken(value string) (downloadToken, error) {
	parts := strings.Split(value, ".")
	if len(parts) != 2 {
		return downloadToken{}, ErrUnauthorizedDownload
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return downloadToken{}, ErrUnauthorizedDownload
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return downloadToken{}, ErrUnauthorizedDownload
	}
	mac := hmac.New(sha256.New, p.tokenKey)
	_, _ = mac.Write(payload)
	if subtle.ConstantTimeCompare(signature, mac.Sum(nil)) != 1 {
		return downloadToken{}, ErrUnauthorizedDownload
	}
	var token downloadToken
	if err := json.Unmarshal(payload, &token); err != nil || token.TaskID == "" || token.ExpiresAt < p.now().UTC().Unix() {
		return downloadToken{}, ErrUnauthorizedDownload
	}
	for _, digest := range token.Digests {
		if !validDigest(digest) {
			return downloadToken{}, ErrUnauthorizedDownload
		}
	}
	return token, nil
}
func bearer(value string) (string, bool) {
	scheme, token, found := strings.Cut(value, " ")
	return token, found && strings.EqualFold(scheme, "Bearer") && token != "" && !strings.ContainsAny(token, " \t\r\n")
}
func contains(values []string, want string) bool {
	for _, value := range values {
		if subtle.ConstantTimeCompare([]byte(value), []byte(want)) == 1 {
			return true
		}
	}
	return false
}
func validDigest(value string) bool {
	if len(value) != 64 {
		return false
	}
	for _, char := range value {
		if !((char >= '0' && char <= '9') || (char >= 'a' && char <= 'f')) {
			return false
		}
	}
	return true
}
