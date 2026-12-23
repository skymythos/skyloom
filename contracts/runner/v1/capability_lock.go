package runnerv1

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
)

// RunnerModelAPIKeyEnv is the task-scoped model credential injection key. It
// is part of the Runner bootstrap contract, not of any Sandbox provider.
const RunnerModelAPIKeyEnv = "FUSION_LLM_GATEWAY_API_KEY"

// CapabilityLockVersion is the JSON schema version carried in a Runner V1
// capability lock payload.
const CapabilityLockVersion = "fusion.io/v1alpha1"

// CapabilityLock is the fully resolved, immutable capability payload supplied
// to one Runner. Download URLs are task-scoped provisioning URLs, never
// release-content input.
type CapabilityLock struct {
	Version           string                   `json:"version"`
	Skills            []SkillBundleLock        `json:"skills,omitempty"`
	StdioMCP          []StdioMCPLock           `json:"stdioMcp,omitempty"`
	LocalMCP          []LocalMCPLock           `json:"localMcp,omitempty"`
	RemoteMCP         []RemoteMCPLock          `json:"remoteMcp,omitempty"`
	ConnectorBindings []ConnectorBindingLock   `json:"connectorBindings,omitempty"`
	StageProfiles     []StageCapabilityProfile `json:"stageProfiles,omitempty"`
}

type SkillBundleLock struct {
	ID          string `json:"id"`
	SkillName   string `json:"skillName"`
	Version     string `json:"version"`
	Digest      string `json:"digest"`
	BlobRef     string `json:"blobRef"`
	DownloadURL string `json:"downloadUrl"`
	EntryPoint  string `json:"entryPoint"`
	Required    bool   `json:"required"`
}

type LocalMCPLock struct {
	ID             string   `json:"id"`
	ServerName     string   `json:"serverName"`
	Version        string   `json:"version"`
	Image          string   `json:"image"`
	Transport      string   `json:"transport"`
	Port           int      `json:"port"`
	EndpointPath   string   `json:"endpointPath"`
	HealthPath     string   `json:"healthPath"`
	Required       bool     `json:"required"`
	ConnectorSlots []string `json:"connectorSlots,omitempty"`
}

type RemoteMCPLock struct {
	// MCPGateway 标识控制面冻结的 Gateway 绑定，不能由资产内容选择。
	MCPGateway          bool              `json:"mcpGateway,omitempty"`
	ID                  string            `json:"id"`
	ServerName          string            `json:"serverName"`
	Version             string            `json:"version"`
	URL                 string            `json:"url"`
	Transport           string            `json:"transport"`
	ProxyPort           int               `json:"proxyPort"`
	EndpointPath        string            `json:"endpointPath"`
	HealthPath          string            `json:"healthPath"`
	Required            bool              `json:"required"`
	ConnectorSlots      []string          `json:"connectorSlots,omitempty"`
	CredentialHeaders   map[string]string `json:"credentialHeaders,omitempty"`
	EgressProxyURL      string            `json:"egressProxyUrl"`
	EgressProxyTaskID   string            `json:"egressProxyTaskId"`
	EgressProxyTokenEnv string            `json:"egressProxyTokenEnv"`
}

type ConnectorBindingLock struct {
	CapabilityID string `json:"capabilityId"`
	Slot         string `json:"slot"`
	ConnectorID  string `json:"connectorId"`
	Revision     uint64 `json:"revision"`
}

type StageCapabilityProfile struct {
	WorkNodeID string   `json:"workNodeId"`
	Skills     []string `json:"skills,omitempty"`
	MCP        []string `json:"mcp,omitempty"`
}

func (lock CapabilityLock) Empty() bool {
	return len(lock.StdioMCP) == 0 && len(lock.Skills) == 0 && len(lock.LocalMCP) == 0 && len(lock.RemoteMCP) == 0 && len(lock.ConnectorBindings) == 0 && len(lock.StageProfiles) == 0
}

var (
	capabilityIDPattern          = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9._-]*[a-z0-9])?(?:/[a-z0-9](?:[a-z0-9._-]*[a-z0-9])?)*$`)
	capabilityVersionPattern     = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?$`)
	capabilityDigestPattern      = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	capabilityEnvironmentPattern = regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)
	runtimeNamePattern           = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)
	gatewayMCPPathPattern        = regexp.MustCompile(`^/mcp/[0-9a-f]{64}$`)
	gatewayLeasePattern          = regexp.MustCompile(`^FUSION_ARTIFACT_MCP_[0-9A-F]{16}$`)
)

// ValidateCapabilityLock rejects floating, ambiguous, or unsafe runtime
// inputs. An empty lock remains valid for V1 compatibility.
func ValidateCapabilityLock(lock CapabilityLock) error {
	if lock.Empty() {
		if lock.Version != "" && lock.Version != CapabilityLockVersion {
			return fmt.Errorf("unsupported empty capability lock version %q", lock.Version)
		}
		return nil
	}
	if lock.Version != CapabilityLockVersion {
		return fmt.Errorf("capability lock version must be %q", CapabilityLockVersion)
	}
	skills := make(map[string]struct{}, len(lock.Skills))
	skillNames := make(map[string]string, len(lock.Skills))
	mcp := make(map[string]map[string]struct{}, len(lock.LocalMCP)+len(lock.RemoteMCP))
	mcpNames := make(map[string]string, len(lock.LocalMCP)+len(lock.RemoteMCP))
	ports := map[int]string{8081: "runner"}
	for _, skill := range lock.Skills {
		if err := validateCapabilityIdentity(skill.ID, skill.Version); err != nil {
			return fmt.Errorf("skill: %w", err)
		}
		if _, exists := skills[skill.ID]; exists {
			return fmt.Errorf("duplicate skill capability %q", skill.ID)
		}
		if !runtimeNamePattern.MatchString(skill.SkillName) || len(skill.SkillName) > 64 {
			return fmt.Errorf("skill %q requires a valid runtime skill name", skill.ID)
		}
		if owner, exists := skillNames[skill.SkillName]; exists {
			return fmt.Errorf("skills %q and %q use duplicate runtime name %q", owner, skill.ID, skill.SkillName)
		}
		skillNames[skill.SkillName] = skill.ID
		skills[skill.ID] = struct{}{}
		if !capabilityDigestPattern.MatchString(skill.Digest) || strings.TrimSpace(skill.BlobRef) == "" {
			return fmt.Errorf("skill %q requires an immutable blob ref and sha256 digest", skill.ID)
		}
		if err := validateResolvedURL(skill.DownloadURL); err != nil {
			return fmt.Errorf("skill %q download URL: %w", skill.ID, err)
		}
		if !safeRelativePath(skill.EntryPoint) || path.Base(skill.EntryPoint) != "SKILL.md" {
			return fmt.Errorf("skill %q entry point must be a safe SKILL.md path", skill.ID)
		}
	}
	for _, local := range lock.LocalMCP {
		if err := validateCapabilityIdentity(local.ID, local.Version); err != nil {
			return fmt.Errorf("local MCP: %w", err)
		}
		if _, exists := mcp[local.ID]; exists {
			return fmt.Errorf("duplicate MCP capability %q", local.ID)
		}
		if !runtimeNamePattern.MatchString(local.ServerName) {
			return fmt.Errorf("local MCP %q requires a valid runtime server name", local.ID)
		}
		if owner, exists := mcpNames[local.ServerName]; exists {
			return fmt.Errorf("MCPs %q and %q use duplicate runtime name %q", owner, local.ID, local.ServerName)
		}
		mcpNames[local.ServerName] = local.ID
		if !DigestPinnedImage(local.Image) {
			return fmt.Errorf("local MCP %q image must be pinned by sha256 digest", local.ID)
		}
		if err := validateMCPRuntime(local.ID, local.Transport, local.Port, local.EndpointPath, local.HealthPath, ports); err != nil {
			return err
		}
		mcp[local.ID] = stringSet(local.ConnectorSlots)
	}
	for _, remote := range lock.RemoteMCP {
		if err := validateCapabilityIdentity(remote.ID, remote.Version); err != nil {
			return fmt.Errorf("remote MCP: %w", err)
		}
		if _, exists := mcp[remote.ID]; exists {
			return fmt.Errorf("duplicate MCP capability %q", remote.ID)
		}
		if !runtimeNamePattern.MatchString(remote.ServerName) {
			return fmt.Errorf("remote MCP %q requires a valid runtime server name", remote.ID)
		}
		if owner, exists := mcpNames[remote.ServerName]; exists {
			return fmt.Errorf("MCPs %q and %q use duplicate runtime name %q", owner, remote.ID, remote.ServerName)
		}
		mcpNames[remote.ServerName] = remote.ID
		if err := validateRemoteMCPURL(remote.URL); err != nil {
			return fmt.Errorf("remote MCP %q URL: %w", remote.ID, err)
		}
		if err := validateRemoteMCPRoute(remote); err != nil {
			return fmt.Errorf("remote MCP %q: %w", remote.ID, err)
		}
		if err := validateMCPRuntime(remote.ID, remote.Transport, remote.ProxyPort, remote.EndpointPath, remote.HealthPath, ports); err != nil {
			return err
		}
		for header, envName := range remote.CredentialHeaders {
			if http.CanonicalHeaderKey(header) == "" || strings.ContainsAny(header, "\r\n:") || !capabilityEnvironmentPattern.MatchString(envName) {
				return fmt.Errorf("remote MCP %q has invalid credential header mapping", remote.ID)
			}
		}
		mcp[remote.ID] = stringSet(remote.ConnectorSlots)
	}
	if err := validateStdioMCPLocks(lock.StdioMCP, mcp, mcpNames); err != nil {
		return err
	}
	bindings := make(map[string]struct{}, len(lock.ConnectorBindings))
	for _, binding := range lock.ConnectorBindings {
		slots, exists := mcp[binding.CapabilityID]
		if !exists || binding.Slot == "" {
			return fmt.Errorf("connector binding references unknown MCP %q or empty slot", binding.CapabilityID)
		}
		if _, exists := slots[binding.Slot]; !exists {
			return fmt.Errorf("connector binding references undeclared slot %q on MCP %q", binding.Slot, binding.CapabilityID)
		}
		if binding.ConnectorID == "" || binding.Revision == 0 {
			return fmt.Errorf("connector binding %q/%q requires connector ID and positive revision", binding.CapabilityID, binding.Slot)
		}
		key := binding.CapabilityID + "\x00" + binding.Slot
		if _, exists := bindings[key]; exists {
			return fmt.Errorf("duplicate connector binding for MCP %q slot %q", binding.CapabilityID, binding.Slot)
		}
		bindings[key] = struct{}{}
	}
	for capabilityID, slots := range mcp {
		for slot := range slots {
			if _, exists := bindings[capabilityID+"\x00"+slot]; !exists {
				return fmt.Errorf("MCP %q connector slot %q is not bound", capabilityID, slot)
			}
		}
	}
	profiles := make(map[string]struct{}, len(lock.StageProfiles))
	if len(lock.StageProfiles) == 0 {
		return errors.New("non-empty capability lock requires at least one stage profile")
	}
	referencedSkills := make(map[string]bool, len(skills))
	referencedMCP := make(map[string]bool, len(mcp))
	for _, profile := range lock.StageProfiles {
		if strings.TrimSpace(profile.WorkNodeID) == "" {
			return errors.New("stage capability profile requires a stage ID")
		}
		if _, exists := profiles[profile.WorkNodeID]; exists {
			return fmt.Errorf("duplicate stage capability profile %q", profile.WorkNodeID)
		}
		profiles[profile.WorkNodeID] = struct{}{}
		for _, id := range profile.Skills {
			if _, exists := skills[id]; !exists {
				return fmt.Errorf("stage %q references unknown skill %q", profile.WorkNodeID, id)
			}
			referencedSkills[id] = true
		}
		for _, id := range profile.MCP {
			if _, exists := mcp[id]; !exists {
				return fmt.Errorf("stage %q references unknown MCP %q", profile.WorkNodeID, id)
			}
			referencedMCP[id] = true
		}
	}
	for id := range skills {
		if !referencedSkills[id] {
			return fmt.Errorf("skill %q is not assigned to any stage profile", id)
		}
	}
	for id := range mcp {
		if !referencedMCP[id] {
			return fmt.Errorf("MCP %q is not assigned to any stage profile", id)
		}
	}
	return nil
}

func validateRemoteMCPRoute(remote RemoteMCPLock) error {
	if !remote.MCPGateway {
		return validateEgressProxy(remote)
	}
	if err := validateGatewayMCPPath(remote.URL); err != nil {
		return err
	}
	if remote.EgressProxyURL != "" || remote.EgressProxyTaskID != "" || remote.EgressProxyTokenEnv != "" {
		return errors.New("gateway MCP cannot carry upstream egress bindings")
	}
	if remote.Transport != "streamable-http" || remote.EndpointPath != "/mcp" {
		return errors.New("gateway MCP requires streamable HTTP on its local MCP endpoint")
	}
	return validateGatewayMCPLease(remote.CredentialHeaders)
}

func validateGatewayMCPPath(endpoint string) error {
	parsed, err := url.Parse(endpoint)
	if err != nil || !gatewayMCPPathPattern.MatchString(parsed.Path) || parsed.RawPath != "" {
		return errors.New("gateway MCP requires an exact binding URL")
	}
	return nil
}

func validateGatewayMCPLease(headers map[string]string) error {
	for header, lease := range headers {
		if header != "Authorization" || !gatewayLeasePattern.MatchString(lease) {
			return errors.New("gateway MCP only accepts its Authorization lease")
		}
	}
	return nil
}

func DigestPinnedImage(image string) bool {
	trimmed := strings.TrimSpace(image)
	separator := strings.LastIndex(trimmed, "@")
	return separator > 0 && capabilityDigestPattern.MatchString(trimmed[separator+1:]) && !strings.ContainsAny(trimmed, "\r\n ")
}

func validateCapabilityIdentity(id, version string) error {
	if !capabilityIDPattern.MatchString(id) || strings.Contains(id, "..") {
		return fmt.Errorf("invalid capability ID %q", id)
	}
	if !capabilityVersionPattern.MatchString(version) {
		return fmt.Errorf("capability %q requires an exact SemVer version", id)
	}
	return nil
}

func validateResolvedURL(value string) error {
	parsed, err := url.Parse(strings.TrimSpace(value))
	if err != nil || parsed.Host == "" || parsed.User != nil || parsed.Fragment != "" || parsed.RawQuery != "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return errors.New("must be an absolute HTTP(S) URL without userinfo or fragment")
	}
	return nil
}

func validateRemoteMCPURL(value string) error {
	parsed, err := url.Parse(strings.TrimSpace(value))
	if err != nil || parsed.Host == "" || parsed.User != nil || parsed.Fragment != "" || parsed.RawQuery != "" {
		return errors.New("must be an absolute credential-free HTTP(S) URL")
	}
	if parsed.Scheme == "https" {
		return nil
	}
	host := strings.ToLower(parsed.Hostname())
	if parsed.Scheme == "http" && (host == "localhost" || strings.HasSuffix(host, ".svc") || strings.HasSuffix(host, ".svc.cluster.local")) {
		return nil
	}
	return errors.New("must use HTTPS unless the upstream is an internal cluster service")
}

func validateEgressProxy(remote RemoteMCPLock) error {
	parsed, err := url.Parse(strings.TrimSpace(remote.EgressProxyURL))
	if err != nil || parsed.Scheme != "http" || parsed.Host == "" || parsed.User != nil || parsed.Path != "" || parsed.RawQuery != "" || parsed.Fragment != "" {
		return errors.New("egress proxy URL must be an absolute credential-free HTTP origin")
	}
	if strings.TrimSpace(remote.EgressProxyTaskID) == "" || strings.ContainsAny(remote.EgressProxyTaskID, "\r\n") {
		return errors.New("egress proxy task ID is required")
	}
	if !capabilityEnvironmentPattern.MatchString(remote.EgressProxyTokenEnv) {
		return errors.New("egress proxy token environment name is invalid")
	}
	return nil
}

func validateMCPRuntime(id, transport string, port int, endpointPath, healthPath string, ports map[int]string) error {
	if transport != "streamable-http" && transport != "sse" {
		return fmt.Errorf("MCP %q has unsupported transport %q", id, transport)
	}
	if port < 1024 || port > 65535 {
		return fmt.Errorf("MCP %q port must be between 1024 and 65535", id)
	}
	if owner, exists := ports[port]; exists {
		return fmt.Errorf("MCP %q port %d conflicts with %s", id, port, owner)
	}
	ports[port] = id
	if !safeAbsoluteHTTPPath(endpointPath) {
		return fmt.Errorf("MCP %q endpoint path is invalid", id)
	}
	if !safeAbsoluteHTTPPath(healthPath) {
		return fmt.Errorf("MCP %q health path is invalid", id)
	}
	return nil
}

func safeRelativePath(value string) bool {
	return value != "" && !strings.HasPrefix(value, "/") && path.Clean(value) == value && value != "." && !strings.HasPrefix(value, "../") && !strings.Contains(value, "\\")
}

func safeAbsoluteHTTPPath(value string) bool {
	return strings.HasPrefix(value, "/") && path.Clean(value) == value && !strings.ContainsAny(value, "\r\n?#")
}

func stringSet(values []string) map[string]struct{} {
	result := make(map[string]struct{}, len(values))
	for _, value := range values {
		result[value] = struct{}{}
	}
	return result
}
