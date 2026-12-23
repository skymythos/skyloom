// Package sandboxcatalog owns the deployment-wide Sandbox Provider catalog,
// immutable template releases, Workspace policy, and deterministic Provider
// matching. Provider-specific SDK and infrastructure types do not belong here.
package sandboxcatalog

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	providercontract "github.com/SkyMythos-ai/fusion-harness/contracts/provider/v1"
)

var (
	ErrInvalid          = errors.New("invalid Sandbox Provider catalog value")
	ErrNotFound         = errors.New("Sandbox Provider catalog value not found")
	ErrForbidden        = errors.New("Sandbox Provider catalog operation forbidden")
	ErrRevisionConflict = errors.New("Sandbox Provider catalog revision conflict")
	ErrReleaseExists    = errors.New("Sandbox template release already exists")
	ErrNoMatch          = errors.New("no Sandbox Provider satisfies the request")
)

// ProtocolVersion is the only Sandbox Provider protocol accepted before a V2
// contract is explicitly designed and released.
const ProtocolVersion = providercontract.ProtocolVersion

var (
	idPattern       = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)
	platformPattern = regexp.MustCompile(`^linux/(?:amd64|arm64)$`)
	versionPattern  = regexp.MustCompile(`^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(?:-[0-9A-Za-z.-]+)?$`)
	digestPattern   = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	featurePattern  = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)
)

type ArtifactKind string

const (
	ArtifactOCIImage         ArtifactKind = "oci-image"
	ArtifactRootFS           ArtifactKind = "rootfs"
	ArtifactVMImage          ArtifactKind = "vm-image"
	ArtifactProviderTemplate ArtifactKind = "provider-template"
)

type InstanceState string

const (
	InstanceEnabled  InstanceState = "enabled"
	InstanceDraining InstanceState = "draining"
	InstanceDisabled InstanceState = "disabled"
)

type CapacityClass string

const (
	CapacityAvailable   CapacityClass = "available"
	CapacityConstrained CapacityClass = "constrained"
	CapacityExhausted   CapacityClass = "exhausted"
	CapacityUnknown     CapacityClass = "unknown"
)

type RunnerAccessMode string

const (
	RunnerAccessDirect RunnerAccessMode = "direct"
	RunnerAccessRelay  RunnerAccessMode = "provider-relay"
)

type Feature struct {
	Name    string `json:"name"`
	Version uint32 `json:"version"`
}

type RuntimeArtifactRef struct {
	Kind      ArtifactKind `json:"kind"`
	Reference string       `json:"reference"`
	Digest    string       `json:"digest"`
	Platform  string       `json:"platform"`
}

type ProviderDefinition struct {
	ID               string         `json:"id"`
	Name             string         `json:"name"`
	ProtocolVersions []string       `json:"protocolVersions"`
	Features         []Feature      `json:"features"`
	ArtifactKinds    []ArtifactKind `json:"artifactKinds"`
	Platforms        []string       `json:"platforms"`
	Revision         uint64         `json:"revision"`
	UpdatedBy        string         `json:"updatedBy"`
	UpdatedAt        time.Time      `json:"updatedAt"`
}

const (
	ConnectionMounted    = "mounted"
	ConnectionRegistered = "registered"
	ConnectionUnknown    = "unknown"
)

type ProviderInstance struct {
	ID                string             `json:"id"`
	ProviderID        string             `json:"providerId"`
	Name              string             `json:"name,omitempty"`
	Endpoint          string             `json:"endpoint"`
	Region            string             `json:"region,omitempty"`
	CredentialRef     string             `json:"-"`
	CPUBudgetMillis   int64              `json:"cpuBudgetMillis,omitempty"`
	MemoryBudgetMiB   int64              `json:"memoryBudgetMiB,omitempty"`
	ProtocolVersions  []string           `json:"protocolVersions"`
	Features          []Feature          `json:"features"`
	ArtifactKinds     []ArtifactKind     `json:"artifactKinds"`
	Platforms         []string           `json:"platforms"`
	RunnerAccessModes []RunnerAccessMode `json:"runnerAccessModes"`
	State             InstanceState      `json:"state"`
	Capacity          CapacityClass      `json:"capacity"`
	RetryAfterSeconds int64              `json:"retryAfterSeconds,omitempty"`
	Revision          uint64             `json:"revision"`
	UpdatedBy         string             `json:"updatedBy"`
	UpdatedAt         time.Time          `json:"updatedAt"`
	// ConnectionTokenCipher 只留在存储边界。API 只暴露是否已配置。
	ConnectionTokenCipher     string `json:"-"`
	ConnectionTokenConfigured bool   `json:"connectionTokenConfigured,omitempty"`
	// AllocationStatus 为 unknown 时，分配数字不代表真实用量。
	AllocationStatus   string `json:"allocationStatus,omitempty"`
	AllocatedCPUMillis int64  `json:"allocatedCpuMillis"`
	AllocatedMemoryMiB int64  `json:"allocatedMemoryMiB"`
	// ConnectionStatus 只由本进程的真实装配结果覆写。mounted 表示适配器初始化成功，
	// registered 表示目录里有记录但当前进程没有装配，unknown 表示还不能证明。
	ConnectionStatus string `json:"connectionStatus,omitempty"`
	// SupportsPersistentWorkspace 表示该实例对应的适配器能否持久停止并恢复开发环境。
	// 响应始终带上这个布尔值。只有 fusion-agent-sandbox 且 endpoint 为 builtin://agent-sandbox 时为 true。
	// 它不入库，客户端传入的值会被忽略，任意 builtin:// 或 providerId 都不能单独声明这条能力。
	SupportsPersistentWorkspace bool `json:"supportsPersistentWorkspace"`
	// E2BConfig 保存标准 E2B 集群的可选数据面与能力配置，仅 providerId 为 e2b 时允许设置。
	E2BConfig *E2BClusterConfig `json:"e2bConfig,omitempty"`
}

// E2BClusterConfig 保存标准 E2B 集群的可选数据面与能力配置；留空字段在装配时沿用平台默认值。
type E2BClusterConfig struct {
	SandboxDomain                 string `json:"sandboxDomain,omitempty"`
	DataProxyAddr                 string `json:"dataProxyAddr,omitempty"`
	DataScheme                    string `json:"dataScheme,omitempty"`
	DefaultTemplate               string `json:"defaultTemplate,omitempty"`
	SupportsPauseResume           bool   `json:"supportsPauseResume,omitempty"`
	SupportsTemplateBuildV2       bool   `json:"supportsTemplateBuildV2,omitempty"`
	SupportsEgressHeaderInjection bool   `json:"supportsEgressHeaderInjection,omitempty"`
	IsolationRuntime              string `json:"isolationRuntime,omitempty"`
}

type TemplateRef struct {
	ID      string `json:"id"`
	Version string `json:"version"`
}

type TemplateRelease struct {
	ID               string             `json:"id"`
	Version          string             `json:"version"`
	ProviderID       string             `json:"providerId"`
	Artifact         RuntimeArtifactRef `json:"artifact"`
	Platforms        []string           `json:"platforms"`
	RequiredFeatures []Feature          `json:"requiredFeatures"`
	PublishedBy      string             `json:"publishedBy"`
	PublishedAt      time.Time          `json:"publishedAt"`
}

type WorkspacePolicy struct {
	WorkspaceID       string        `json:"workspaceId"`
	AllowedInstances  []string      `json:"allowedInstances"`
	AllowedTemplates  []TemplateRef `json:"allowedTemplates"`
	DefaultInstanceID string        `json:"defaultInstanceId,omitempty"`
	DefaultTemplate   TemplateRef   `json:"defaultTemplate"`
	RequiredFeatures  []Feature     `json:"requiredFeatures"`
	Revision          uint64        `json:"revision"`
	UpdatedBy         string        `json:"updatedBy"`
	UpdatedAt         time.Time     `json:"updatedAt"`
}

type MatchRequest struct {
	WorkspaceID      string      `json:"workspaceId"`
	InstanceID       string      `json:"instanceId,omitempty"`
	Template         TemplateRef `json:"template"`
	Platform         string      `json:"platform"`
	RequiredFeatures []Feature   `json:"requiredFeatures,omitempty"`
}

type Selection struct {
	ProviderID       string             `json:"providerId"`
	ProviderRevision uint64             `json:"providerRevision"`
	InstanceID       string             `json:"instanceId"`
	InstanceRevision uint64             `json:"instanceRevision"`
	ProtocolVersion  string             `json:"protocolVersion"`
	Template         TemplateRef        `json:"template"`
	Artifact         RuntimeArtifactRef `json:"artifact"`
	RunnerAccessMode RunnerAccessMode   `json:"runnerAccessMode"`
	Capacity         CapacityClass      `json:"capacity"`
	PolicyRevision   uint64             `json:"policyRevision"`
	Reasons          []string           `json:"reasons"`
}

func (value ProviderDefinition) Validate() error {
	if !validID(value.ID) || strings.TrimSpace(value.Name) == "" || len(value.Name) > 128 || len(value.ProtocolVersions) == 0 || len(value.Features) == 0 || len(value.ArtifactKinds) == 0 || len(value.Platforms) == 0 {
		return ErrInvalid
	}
	if !validProtocols(value.ProtocolVersions) || !validFeatures(value.Features) || !validArtifactKinds(value.ArtifactKinds) || !validPlatforms(value.Platforms) {
		return ErrInvalid
	}
	return nil
}

func (value ProviderInstance) Validate() error {
	if !validID(value.ID) || !validID(value.ProviderID) || !validEndpoint(value.Endpoint) || len(value.ProtocolVersions) == 0 || len(value.Features) == 0 || len(value.ArtifactKinds) == 0 || len(value.Platforms) == 0 || len(value.RunnerAccessModes) == 0 {
		return ErrInvalid
	}
	if !validProtocols(value.ProtocolVersions) || !validFeatures(value.Features) || !validArtifactKinds(value.ArtifactKinds) || !validPlatforms(value.Platforms) || !validRunnerAccessModes(value.RunnerAccessModes) {
		return ErrInvalid
	}
	if value.State != InstanceEnabled && value.State != InstanceDraining && value.State != InstanceDisabled {
		return ErrInvalid
	}
	if value.Capacity != CapacityAvailable && value.Capacity != CapacityConstrained && value.Capacity != CapacityExhausted && value.Capacity != CapacityUnknown || value.RetryAfterSeconds < 0 || value.CPUBudgetMillis < 0 || value.MemoryBudgetMiB < 0 {
		return ErrInvalid
	}
	if len(value.Name) > 128 || value.ConnectionStatus != "" && !validConnectionStatus(value.ConnectionStatus) {
		return ErrInvalid
	}
	return validateE2BConfig(value.ProviderID, value.E2BConfig)
}

func (value TemplateRelease) Validate() error {
	if !validID(value.ID) || !versionPattern.MatchString(value.Version) || !validID(value.ProviderID) || value.Artifact.Validate() != nil || len(value.Platforms) == 0 || !validPlatforms(value.Platforms) || !validFeatures(value.RequiredFeatures) {
		return ErrInvalid
	}
	if !contains(value.Platforms, value.Artifact.Platform) {
		return fmt.Errorf("%w: artifact platform is not supported by the template", ErrInvalid)
	}
	return nil
}

func (value WorkspacePolicy) Validate() error {
	if !validID(value.WorkspaceID) || len(value.AllowedInstances) == 0 || len(value.AllowedTemplates) == 0 || !validFeatures(value.RequiredFeatures) {
		return ErrInvalid
	}
	if !validUniqueIDs(value.AllowedInstances) {
		return ErrInvalid
	}
	seen := map[string]struct{}{}
	for _, ref := range value.AllowedTemplates {
		if !validTemplateRef(ref) {
			return ErrInvalid
		}
		key := ref.ID + "@" + ref.Version
		if _, exists := seen[key]; exists {
			return ErrInvalid
		}
		seen[key] = struct{}{}
	}
	if value.DefaultInstanceID != "" && !contains(value.AllowedInstances, value.DefaultInstanceID) {
		return ErrInvalid
	}
	if validTemplateRef(value.DefaultTemplate) && !containsTemplate(value.AllowedTemplates, value.DefaultTemplate) || value.DefaultTemplate.ID != "" && !validTemplateRef(value.DefaultTemplate) {
		return ErrInvalid
	}
	return nil
}

func (value RuntimeArtifactRef) Validate() error {
	if !validArtifactKinds([]ArtifactKind{value.Kind}) || strings.TrimSpace(value.Reference) == "" || len(value.Reference) > 1024 || !digestPattern.MatchString(value.Digest) || !platformPattern.MatchString(value.Platform) {
		return ErrInvalid
	}
	return nil
}
