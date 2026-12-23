package sandbox

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	providercontract "github.com/SkyMythos-ai/fusion-harness/contracts/provider/v1"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

const ProviderProtocolV1 = providercontract.ProtocolVersion

type InstallationID string

type Feature string

const (
	FeatureLifecycle    Feature = "lifecycle"
	FeatureBootstrap    Feature = "bootstrap"
	FeatureRunnerAccess Feature = "runner-access"
	FeatureSecretLease  Feature = "secret-lease"
)

var providerIdentityPattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)
var gitCommitPattern = regexp.MustCompile(`^(?:[0-9a-f]{40}|[0-9a-f]{64})$`)

// SecretLeaseRef is an opaque, non-secret reference to material kept by the
// control-plane broker. It is safe to serialize into a bootstrap plan.
type SecretLeaseRef struct {
	LeaseID   string    `json:"leaseId"`
	Audience  string    `json:"audience"`
	ExpiresAt time.Time `json:"expiresAt"`
	OneTime   bool      `json:"oneTime"`
	Bindings  []string  `json:"bindings,omitempty"`
}

type RuntimePlan struct {
	Image   string   `json:"image"`
	Command []string `json:"command,omitempty"`
	Args    []string `json:"args,omitempty"`
	Env     []EnvVar `json:"env,omitempty"`
}

type RepositoryPlan struct {
	URL          string          `json:"url"`
	BaseBranch   string          `json:"baseBranch"`
	BaseRevision string          `json:"baseRevision"`
	GitLease     *SecretLeaseRef `json:"gitLease,omitempty"`
}

// VerifiedFile describes immutable content addressable input. Content and
// download credentials deliberately do not belong to this contract.
type VerifiedFile struct {
	Path      string `json:"path"`
	Digest    string `json:"digest"`
	SizeBytes int64  `json:"sizeBytes"`
	SourceRef string `json:"sourceRef"`
	Mode      uint32 `json:"mode"`
}

type EgressPolicy string

const (
	EgressDenyAll   EgressPolicy = "deny-all"
	EgressAllowList EgressPolicy = "allow-list"
	EgressAllowAll  EgressPolicy = "allow-all"
)

type NetworkIntent struct {
	EgressPolicy EgressPolicy `json:"egressPolicy"`
	AllowedHosts []string     `json:"allowedHosts,omitempty"`
}

type Readiness struct {
	HTTPPath     string        `json:"httpPath"`
	Port         int32         `json:"port"`
	InitialDelay time.Duration `json:"initialDelay,omitempty"`
	Timeout      time.Duration `json:"timeout"`
}

type BootstrapPlan struct {
	Runtime                     RuntimePlan               `json:"runtime"`
	Repository                  RepositoryPlan            `json:"repository"`
	Files                       []VerifiedFile            `json:"files,omitempty"`
	Capabilities                CapabilityLock            `json:"capabilities,omitempty"`
	CapabilityMaterializerImage string                    `json:"capabilityMaterializerImage,omitempty"`
	Toolchain                   runnerv1.ToolchainLock    `json:"toolchain,omitempty"`
	SecretLeases                []SecretLeaseRef          `json:"secretLeases,omitempty"`
	Network                     NetworkIntent             `json:"network"`
	Readiness                   Readiness                 `json:"readiness"`
	InteractiveWorkspace        *InteractiveWorkspacePlan `json:"interactiveWorkspace,omitempty"`
	AccessPorts                 []AccessPort              `json:"accessPorts,omitempty"`
}

type AccessExposure string

const (
	AccessInternal AccessExposure = "internal"
	AccessNode     AccessExposure = "node"
)

// AccessPort 声明 Sandbox 内非 Runner 应用的端口和暴露范围。
// Node 是 Provider 的通用端口能力，不代表平台支持原生 SSH 接入。
type AccessPort struct {
	Name     string         `json:"name"`
	Port     int32          `json:"port"`
	Exposure AccessExposure `json:"exposure"`
}

// InteractiveWorkspacePlan adds a task-private agent-ide sidecar. The image
// contains the Go IDE Host, code-server, and immutable official Agent
// extensions; no browser credential or ACP ownership is placed here.
type InteractiveWorkspacePlan struct {
	Image string `json:"image"`
	Port  int32  `json:"port"`
}

type RunnerAccessMode string

const (
	RunnerAccessDirect RunnerAccessMode = "direct"
	RunnerAccessRelay  RunnerAccessMode = "relay"
)

// RunnerAccess tells the control plane how to reach a Runner. Authentication
// remains owned by the control plane and is never carried in this value.
type RunnerAccess struct {
	Mode        RunnerAccessMode `json:"mode"`
	Endpoint    string           `json:"endpoint"`
	WebEndpoint string           `json:"webEndpoint,omitempty"`
	RouteID     string           `json:"routeId,omitempty"`
	Generation  uint64           `json:"generation"`
}

type SpecDigest string

type Purpose string

const (
	PurposeTask        Purpose = "task"
	PurposeDevelopment Purpose = "development"
)

// PersistentWorkspace 引用 Provider 管理的持久工作区；Reference 与 Identity
// 均由 Provider 解释。Ensure 时可省略 Reference，由 Provider 按 owner/environment
// 分配；挂载时必须提供 Reference。历史 JSON 名保留以兼容存量 spec digest。
// Identity 为空只用于升级前的存量 spec；新分配必须携带 Provider 返回的身份。
type PersistentWorkspace struct {
	// SizeGiB 仅用于新建卷的容量请求，零值兼容历史默认容量；不扩缩既有卷。
	SizeGiB                int    `json:"sizeGiB,omitempty"`
	Reference              string `json:"claimName"`
	Identity               string `json:"identity,omitempty"`
	BootstrapOwnerID       string `json:"bootstrapOwnerId,omitempty"`
	BootstrapEnvironmentID string `json:"bootstrapEnvironmentId,omitempty"`
	BootstrapNonce         string `json:"bootstrapNonce,omitempty"`
}

func (workspace PersistentWorkspace) Validate() error {
	if workspace.SizeGiB < 0 || workspace.SizeGiB > 65536 {
		return errors.New("persistent workspace capacity must be between 1 and 65536 GiB when specified")
	}
	if !validOpaqueIdentity(workspace.Reference) {
		return errors.New("persistent workspace reference is required")
	}
	return nil
}

// SandboxSpec is the immutable provider-neutral creation input. InstallationID
// fences discovery and cleanup; RequiredFeatures makes negotiation fail closed.
type SandboxSpec struct {
	Purpose             Purpose              `json:"purpose,omitempty"`
	InstallationID      InstallationID       `json:"installationId"`
	SandboxID           string               `json:"sandboxId"`
	TaskID              string               `json:"taskId"`
	WorkspaceID         string               `json:"workspaceId,omitempty"`
	OwnerID             string               `json:"ownerId,omitempty"`
	RuntimeRevision     uint64               `json:"runtimeRevision"`
	TemplateRef         string               `json:"templateRef"`
	PreferredNodeName   string               `json:"preferredNodeName,omitempty"`
	PersistentWorkspace *PersistentWorkspace `json:"persistentWorkspace,omitempty"`
	AgentRun            *AgentRunBinding     `json:"agentRun,omitempty"`
	Resources           ResourceRequirements `json:"resources"`
	Bootstrap           BootstrapPlan        `json:"bootstrap"`
	RequiredFeatures    []Feature            `json:"requiredFeatures"`
}

func (plan BootstrapPlan) Validate() error {
	if !DigestPinnedImage(plan.Runtime.Image) {
		return errors.New("runtime image must be pinned by sha256 digest")
	}
	if plan.InteractiveWorkspace != nil {
		if !DigestPinnedImage(plan.InteractiveWorkspace.Image) {
			return errors.New("interactive workspace image must be pinned by sha256 digest")
		}
		if plan.InteractiveWorkspace.Port < 1 || plan.InteractiveWorkspace.Port > 65535 {
			return errors.New("interactive workspace port must be between 1 and 65535")
		}
	}
	portNames := make(map[string]struct{}, len(plan.AccessPorts))
	portNumbers := make(map[int32]struct{}, len(plan.AccessPorts))
	for _, access := range plan.AccessPorts {
		if !providerIdentityPattern.MatchString(access.Name) || access.Port < 1 || access.Port > 65535 || (access.Exposure != AccessInternal && access.Exposure != AccessNode) {
			return errors.New("access port requires a DNS-label name, valid port, and supported exposure")
		}
		if _, exists := portNames[access.Name]; exists {
			return fmt.Errorf("duplicate access port name %q", access.Name)
		}
		if _, exists := portNumbers[access.Port]; exists {
			return fmt.Errorf("duplicate access port %d", access.Port)
		}
		portNames[access.Name] = struct{}{}
		portNumbers[access.Port] = struct{}{}
	}
	environmentNames := make(map[string]struct{}, len(plan.Runtime.Env))
	for _, env := range plan.Runtime.Env {
		if !environmentPattern.MatchString(env.Name) {
			return fmt.Errorf("runtime environment variable %q has an invalid name", env.Name)
		}
		if looksLikeSecretName(env.Name) && env.Value != "" {
			return fmt.Errorf("runtime environment variable %q must use a secret lease", env.Name)
		}
		if looksLikeSecretValue(env.Value) {
			return fmt.Errorf("runtime environment variable %q appears to contain credential material and must use a secret lease", env.Name)
		}
		if _, exists := environmentNames[env.Name]; exists {
			return fmt.Errorf("duplicate runtime environment variable %q", env.Name)
		}
		environmentNames[env.Name] = struct{}{}
	}
	if err := validateRepositoryPlan(plan.Repository); err != nil {
		return err
	}
	paths := make(map[string]struct{}, len(plan.Files))
	for _, file := range plan.Files {
		if !safeAbsoluteFilePath(file.Path) {
			return fmt.Errorf("verified file %q requires an absolute clean path", file.Path)
		}
		if !digestPattern.MatchString(file.Digest) {
			return fmt.Errorf("verified file %q requires a sha256 digest", file.Path)
		}
		if file.SizeBytes <= 0 || !validImmutableSourceRef(file.SourceRef) {
			return fmt.Errorf("verified file %q requires a positive size and immutable source ref", file.Path)
		}
		if file.Mode == 0 || file.Mode > 0o777 {
			return fmt.Errorf("verified file %q mode must contain only permission bits", file.Path)
		}
		if _, exists := paths[file.Path]; exists {
			return fmt.Errorf("duplicate verified file path %q", file.Path)
		}
		paths[file.Path] = struct{}{}
	}
	if err := ValidateCapabilityLock(plan.Capabilities); err != nil {
		return fmt.Errorf("capability lock: %w", err)
	}
	if plan.Toolchain.SchemaVersion != "" {
		if err := plan.Toolchain.Validate(); err != nil {
			return fmt.Errorf("toolchain lock: %w", err)
		}
	}
	if len(plan.Capabilities.Skills) > 0 && !DigestPinnedImage(plan.CapabilityMaterializerImage) {
		return errors.New("Skill capabilities require a digest-pinned capability materializer image")
	}
	if len(plan.Capabilities.Skills) == 0 && strings.TrimSpace(plan.CapabilityMaterializerImage) != "" {
		return errors.New("capability materializer image requires Skill capabilities")
	}
	leases := make(map[string]struct{}, len(plan.SecretLeases))
	for _, lease := range plan.SecretLeases {
		if err := lease.Validate(); err != nil {
			return fmt.Errorf("secret lease: %w", err)
		}
		if _, exists := leases[lease.LeaseID]; exists {
			return fmt.Errorf("duplicate secret lease %q", lease.LeaseID)
		}
		leases[lease.LeaseID] = struct{}{}
	}
	if err := plan.Network.Validate(); err != nil {
		return err
	}
	if !safeAbsoluteHTTPPath(plan.Readiness.HTTPPath) || plan.Readiness.Port < 1 || plan.Readiness.Port > 65535 || plan.Readiness.InitialDelay < 0 || plan.Readiness.Timeout <= 0 {
		return errors.New("readiness requires a safe HTTP path, valid port, non-negative delay, and positive timeout")
	}
	return nil
}

func (lease SecretLeaseRef) Validate() error {
	if strings.TrimSpace(lease.LeaseID) == "" || strings.ContainsAny(lease.LeaseID, "\r\n/\\") {
		return errors.New("lease ID is required and must be opaque")
	}
	if strings.TrimSpace(lease.Audience) == "" || strings.ContainsAny(lease.Audience, "\r\n") {
		return errors.New("lease audience is required")
	}
	if lease.ExpiresAt.IsZero() {
		return errors.New("lease expiry is required")
	}
	seen := make(map[string]struct{}, len(lease.Bindings))
	for _, binding := range lease.Bindings {
		if !environmentPattern.MatchString(binding) {
			return fmt.Errorf("lease binding %q has an invalid environment name", binding)
		}
		if _, exists := seen[binding]; exists {
			return fmt.Errorf("duplicate lease binding %q", binding)
		}
		seen[binding] = struct{}{}
	}
	return nil
}

func (access RunnerAccess) Validate() error {
	if !validRunnerEndpoint(access.Endpoint) {
		return errors.New("runner endpoint must be an absolute credential-free HTTP(S) URL")
	}
	if access.WebEndpoint != "" && !validRunnerEndpoint(access.WebEndpoint) {
		return errors.New("runner web endpoint must be an absolute credential-free HTTP(S) URL")
	}
	if access.Generation == 0 {
		return errors.New("runner access generation must be positive")
	}
	switch access.Mode {
	case RunnerAccessDirect:
		if access.RouteID != "" {
			return errors.New("direct runner access cannot contain a route ID")
		}
	case RunnerAccessRelay:
		if strings.TrimSpace(access.RouteID) == "" || strings.ContainsAny(access.RouteID, "\r\n/\\") {
			return errors.New("relay runner access requires an opaque route ID")
		}
	default:
		return fmt.Errorf("unsupported runner access mode %q", access.Mode)
	}
	return nil
}

func validRunnerEndpoint(value string) bool {
	parsed, err := url.Parse(strings.TrimSpace(value))
	return err == nil && (parsed.Scheme == "http" || parsed.Scheme == "https") && parsed.Host != "" && parsed.User == nil && parsed.RawQuery == "" && parsed.Fragment == ""
}

func (spec SandboxSpec) Validate() error {
	if err := spec.InstallationID.Validate(); err != nil {
		return err
	}
	for name, value := range map[string]string{
		"sandbox ID": spec.SandboxID,
		"task ID":    spec.TaskID,
	} {
		if !validOpaqueIdentity(value) {
			return fmt.Errorf("%s is required and must be an opaque identity", name)
		}
	}
	if spec.RuntimeRevision == 0 {
		return errors.New("runtime revision must be positive")
	}
	if err := spec.validatePurpose(); err != nil {
		return err
	}
	if strings.TrimSpace(spec.TemplateRef) == "" || strings.ContainsAny(spec.TemplateRef, "\r\n") {
		return errors.New("template ref is required")
	}
	if strings.ContainsAny(spec.PreferredNodeName, "\r\n") {
		return errors.New("preferred node name contains invalid characters")
	}
	if err := validateResources(spec.Resources); err != nil {
		return err
	}
	if err := spec.validationBootstrap().Validate(); err != nil {
		return fmt.Errorf("bootstrap plan: %w", err)
	}
	if len(spec.RequiredFeatures) == 0 {
		return errors.New("at least one required feature is required")
	}
	seen := make(map[Feature]struct{}, len(spec.RequiredFeatures))
	for _, feature := range spec.RequiredFeatures {
		if strings.TrimSpace(string(feature)) == "" {
			return errors.New("required feature is empty")
		}
		if _, exists := seen[feature]; exists {
			return fmt.Errorf("duplicate required feature %q", feature)
		}
		seen[feature] = struct{}{}
	}
	return nil
}

// SpecDigest validates and hashes a canonical copy of the complete spec. Set-
// like slices are sorted without mutating the caller's value.
func (spec SandboxSpec) SpecDigest() (SpecDigest, error) {
	if err := spec.Validate(); err != nil {
		return "", err
	}
	canonical := spec
	canonical.RequiredFeatures = append([]Feature(nil), spec.RequiredFeatures...)
	sort.Slice(canonical.RequiredFeatures, func(i, j int) bool { return canonical.RequiredFeatures[i] < canonical.RequiredFeatures[j] })
	canonical.Bootstrap.Files = append([]VerifiedFile(nil), spec.Bootstrap.Files...)
	sort.Slice(canonical.Bootstrap.Files, func(i, j int) bool { return canonical.Bootstrap.Files[i].Path < canonical.Bootstrap.Files[j].Path })
	canonical.Bootstrap.Toolchain.Inputs = append([]runnerv1.ToolchainInput(nil), spec.Bootstrap.Toolchain.Inputs...)
	sort.Slice(canonical.Bootstrap.Toolchain.Inputs, func(i, j int) bool {
		return canonical.Bootstrap.Toolchain.Inputs[i].Path < canonical.Bootstrap.Toolchain.Inputs[j].Path
	})
	canonical.Bootstrap.Toolchain.Components = append([]runnerv1.ToolchainComponent(nil), spec.Bootstrap.Toolchain.Components...)
	sort.Slice(canonical.Bootstrap.Toolchain.Components, func(i, j int) bool {
		return canonical.Bootstrap.Toolchain.Components[i].Kind < canonical.Bootstrap.Toolchain.Components[j].Kind
	})
	canonical.Bootstrap.SecretLeases = append([]SecretLeaseRef(nil), spec.Bootstrap.SecretLeases...)
	for index := range canonical.Bootstrap.SecretLeases {
		canonical.Bootstrap.SecretLeases[index].ExpiresAt = canonical.Bootstrap.SecretLeases[index].ExpiresAt.UTC()
		canonical.Bootstrap.SecretLeases[index].Bindings = append([]string(nil), canonical.Bootstrap.SecretLeases[index].Bindings...)
		sort.Strings(canonical.Bootstrap.SecretLeases[index].Bindings)
	}
	sort.Slice(canonical.Bootstrap.SecretLeases, func(i, j int) bool {
		return canonical.Bootstrap.SecretLeases[i].LeaseID < canonical.Bootstrap.SecretLeases[j].LeaseID
	})
	canonical.Bootstrap.Network.AllowedHosts = append([]string(nil), spec.Bootstrap.Network.AllowedHosts...)
	sort.Strings(canonical.Bootstrap.Network.AllowedHosts)
	canonical.Bootstrap.Runtime.Env = append([]EnvVar(nil), spec.Bootstrap.Runtime.Env...)
	sort.Slice(canonical.Bootstrap.Runtime.Env, func(i, j int) bool {
		return canonical.Bootstrap.Runtime.Env[i].Name < canonical.Bootstrap.Runtime.Env[j].Name
	})
	if canonical.Bootstrap.Repository.GitLease != nil {
		gitLease := *canonical.Bootstrap.Repository.GitLease
		gitLease.ExpiresAt = gitLease.ExpiresAt.UTC()
		gitLease.Bindings = append([]string(nil), gitLease.Bindings...)
		sort.Strings(gitLease.Bindings)
		canonical.Bootstrap.Repository.GitLease = &gitLease
	}
	payload, err := jsonMarshalDeterministic(canonical)
	if err != nil {
		return "", fmt.Errorf("encode sandbox spec: %w", err)
	}
	digest := sha256.Sum256(payload)
	return SpecDigest("sha256:" + hex.EncodeToString(digest[:])), nil
}

func (digest SpecDigest) Validate() error {
	if !digestPattern.MatchString(string(digest)) {
		return errors.New("spec digest must be sha256")
	}
	return nil
}

func (intent NetworkIntent) Validate() error {
	switch intent.EgressPolicy {
	case EgressDenyAll:
		if len(intent.AllowedHosts) != 0 {
			return errors.New("deny-all network intent cannot contain allowed hosts")
		}
	case EgressAllowList:
		if len(intent.AllowedHosts) == 0 {
			return errors.New("allow-list network intent requires at least one allowed host")
		}
	case EgressAllowAll:
		if len(intent.AllowedHosts) != 0 {
			return errors.New("allow-all network intent cannot contain allowed hosts")
		}
	default:
		return fmt.Errorf("unsupported egress policy %q", intent.EgressPolicy)
	}
	seen := make(map[string]struct{}, len(intent.AllowedHosts))
	for _, allowed := range intent.AllowedHosts {
		if !validHostPort(allowed) {
			return fmt.Errorf("allowed host %q must be a DNS name or IP with an explicit port", allowed)
		}
		if _, exists := seen[allowed]; exists {
			return fmt.Errorf("duplicate allowed host %q", allowed)
		}
		seen[allowed] = struct{}{}
	}
	return nil
}

func validateRepositoryPlan(repository RepositoryPlan) error {
	parsed, err := url.Parse(strings.TrimSpace(repository.URL))
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || !gitCommitPattern.MatchString(strings.TrimSpace(repository.BaseRevision)) {
		return errors.New("repository requires a credential-free HTTPS URL and immutable Git commit revision")
	}
	branch := repository.BaseBranch
	if branch == "" || branch != strings.TrimSpace(branch) || strings.EqualFold(branch, "HEAD") || gitCommitPattern.MatchString(branch) || strings.ContainsAny(branch, "\r\n\t ") || strings.HasPrefix(branch, "-") {
		return errors.New("repository requires a named base branch separate from HEAD and the commit revision")
	}
	if repository.GitLease != nil {
		if err := repository.GitLease.Validate(); err != nil {
			return fmt.Errorf("repository Git lease: %w", err)
		}
	}
	return nil
}

func safeAbsoluteFilePath(value string) bool {
	return strings.HasPrefix(value, "/") && value != "/" && path.Clean(value) == value && !strings.Contains(value, "\\")
}

func looksLikeSecretName(name string) bool {
	normalized := strings.ToUpper(strings.TrimSpace(name))
	credentialMetadata := strings.Contains(normalized, "CREDENTIAL") && (strings.HasSuffix(normalized, "_ID") || strings.HasSuffix(normalized, "_REVISION"))
	return !credentialMetadata && (strings.Contains(normalized, "TOKEN") || strings.Contains(normalized, "SECRET") || strings.Contains(normalized, "PASSWORD") || strings.Contains(normalized, "API_KEY") || strings.Contains(normalized, "CREDENTIAL"))
}

func looksLikeSecretValue(value string) bool {
	trimmed := strings.TrimSpace(value)
	upper := strings.ToUpper(trimmed)
	return strings.HasPrefix(trimmed, "sk-") || strings.HasPrefix(trimmed, "ghp_") || strings.HasPrefix(trimmed, "github_pat_") || strings.HasPrefix(upper, "BEARER ") || strings.HasPrefix(trimmed, "-----BEGIN ") || looksLikeJWT(trimmed)
}

func looksLikeJWT(value string) bool {
	if len(value) <= 80 {
		return false
	}
	segments := strings.Split(value, ".")
	if len(segments) != 3 {
		return false
	}
	for _, segment := range segments {
		if segment == "" {
			return false
		}
		for _, char := range segment {
			if !('a' <= char && char <= 'z') && !('A' <= char && char <= 'Z') && !('0' <= char && char <= '9') && char != '-' && char != '_' {
				return false
			}
		}
	}
	return true
}

func validImmutableSourceRef(value string) bool {
	parsed, err := url.Parse(strings.TrimSpace(value))
	if err != nil || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return false
	}
	switch parsed.Scheme {
	case "content", "capability", "knowledge":
		return parsed.Host != "" || parsed.Opaque != "" || parsed.Path != ""
	default:
		return false
	}
}

func validHostPort(value string) bool {
	if strings.TrimSpace(value) != value || strings.ContainsAny(value, "/@?#\r\n") {
		return false
	}
	host, portValue, err := net.SplitHostPort(value)
	if err != nil || host == "" || portValue == "" {
		return false
	}
	portNumber, err := strconv.Atoi(portValue)
	if err != nil || portNumber < 1 || portNumber > 65535 {
		return false
	}
	if net.ParseIP(host) != nil {
		return true
	}
	if len(host) > 253 {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if !providerIdentityPattern.MatchString(label) {
			return false
		}
	}
	return true
}

func validOpaqueIdentity(value string) bool {
	trimmed := strings.TrimSpace(value)
	return trimmed != "" && trimmed == value && len(value) <= 256 && !strings.ContainsAny(value, "\r\n/\\")
}

func validateResources(resources ResourceRequirements) error {
	for scope, values := range map[string]map[string]string{"request": resources.Requests, "limit": resources.Limits} {
		for name, value := range values {
			if strings.TrimSpace(name) == "" || strings.TrimSpace(value) == "" || strings.ContainsAny(name+value, "\r\n") {
				return fmt.Errorf("resource %s requires a non-empty name and value", scope)
			}
		}
	}
	return nil
}

func (id InstallationID) Validate() error {
	if !providerIdentityPattern.MatchString(string(id)) {
		return errors.New("installation ID must be a DNS label")
	}
	return nil
}
