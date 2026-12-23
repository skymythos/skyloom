// Package sandboxsettings owns the deployment-wide Sandbox template catalog.
// A concrete runtime is resolved from the catalog once and frozen into the
// corresponding Environment or Task. Later catalog changes never mutate it.
package sandboxsettings

import (
	"errors"
	"regexp"
	"strings"
	"time"
)

var (
	ErrNotFound         = errors.New("sandbox runtime settings not found")
	ErrForbidden        = errors.New("sandbox runtime settings forbidden")
	ErrInvalid          = errors.New("invalid sandbox runtime settings")
	ErrCorruptCatalog   = errors.New("sandbox runtime catalog is corrupt")
	ErrRevisionConflict = errors.New("sandbox runtime settings revision conflict")
	// ErrWorkspaceOverrideRetired 表示 Workspace 运行配置覆盖已退出产品合同。
	// 旧请求必须得到明确拒绝，不能改写成一次全局保存。
	ErrWorkspaceOverrideRetired = errors.New("workspace sandbox runtime override is retired")
)

const (
	DefaultCPURequestMillis      = 2000
	DefaultMemoryRequestMiB      = 4096
	DefaultCPULimitMillis        = 2000
	DefaultMemoryLimitMiB        = 4096
	CompanionMinCPURequestMillis = 150
	CompanionMinMemoryRequestMiB = 512
	TierCompanion                = "companion"
	TierWorkstation              = "workstation"
	DefaultRetentionSeconds      = int64(7 * 24 * time.Hour / time.Second)
)

var digestImagePattern = regexp.MustCompile(`^\S+@sha256:[0-9a-f]{64}$`)
var taggedImagePattern = regexp.MustCompile(`^\S+/[^\s/:]+:[A-Za-z0-9][A-Za-z0-9._-]{0,127}$|^[^\s/:]+:[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
var templateIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)
var clusterIDPattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)

type Profile struct {
	Revision            uint64    `json:"revision"`
	RunnerImage         string    `json:"runnerImage"`
	CPURequestMillis    int       `json:"cpuRequestMillis"`
	MemoryRequestMiB    int       `json:"memoryRequestMiB"`
	CPULimitMillis      int       `json:"cpuLimitMillis"`
	MemoryLimitMiB      int       `json:"memoryLimitMiB"`
	MaxRetentionSeconds int64     `json:"maxRetentionSeconds"`
	ProviderInstanceID  string    `json:"providerInstanceId,omitempty"`
	UpdatedBy           string    `json:"updatedBy,omitempty"`
	UpdatedAt           time.Time `json:"updatedAt"`
}

type SaveRequest struct {
	Catalog          Catalog `json:"catalog"`
	ExpectedRevision uint64  `json:"expectedRevision"`
	WorkspaceID      string  `json:"workspaceId,omitempty"`
	ResetOverride    bool    `json:"resetOverride,omitempty"`
}

type ResourceTemplate struct {
	DiskGiB          int    `json:"diskGiB,omitempty"`
	Tier             string `json:"tier,omitempty"`
	ID               string `json:"id"`
	Name             string `json:"name"`
	CPURequestMillis int    `json:"cpuRequestMillis"`
	MemoryRequestMiB int    `json:"memoryRequestMiB"`
	CPULimitMillis   int    `json:"cpuLimitMillis"`
	MemoryLimitMiB   int    `json:"memoryLimitMiB"`
}

// RuntimeImage 是跨运行类型共享的镜像目录项；撤回用途不删除已有引用。
type RuntimeImage struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Image   string   `json:"image"`
	Enabled bool     `json:"enabled"`
	Uses    []string `json:"uses"`
}

// DiskTemplate 是独立于计算规格的持久卷容量候选。
type DiskTemplate struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	CapacityGiB int    `json:"capacityGiB"`
}

type ImageTemplate struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	OperatingSystem string `json:"operatingSystem"`
	Image           string `json:"image"`
}

type DevelopmentCatalog struct {
	Disks           []DiskTemplate             `json:"disks"`
	DefaultDiskID   string                     `json:"defaultDiskId"`
	Images          []ImageTemplate            `json:"images"`
	Sizes           []ResourceTemplate         `json:"sizes"`
	ManagedServices []ManagedServiceDefinition `json:"managedServices"`
	DefaultImageID  string                     `json:"defaultImageId"`
	DefaultSizeID   string                     `json:"defaultSizeId"`
	ClusterIDs      []string                   `json:"clusterIds,omitempty"`
	ClusterID       string                     `json:"clusterId,omitempty"`
}

// ManagedServiceDefinition is the versioned runtime-template contract shared
// by workload lowering, health observation and product projections.
type ManagedServiceDefinition struct {
	ID          string `json:"id"`
	DisplayName string `json:"displayName"`
	Port        int32  `json:"port"`
	Protocol    string `json:"protocol"`
	Exposure    string `json:"exposure"`
	HealthProbe string `json:"healthProbe"`
	UserVisible bool   `json:"userVisible"`
}

type FixedRuntimeTemplate struct {
	ImageID             string           `json:"imageId,omitempty"`
	Image               string           `json:"image"`
	Resources           ResourceTemplate `json:"resources"`
	MaxRetentionSeconds int64            `json:"maxRetentionSeconds"`
	// ClusterIDs 是该运行时已保存的可用集群成员；ClusterID 是其中的默认项。
	// 空列表表示尚未配置，创建实例时必须失败，不能回退到别的运行时。
	ClusterIDs []string `json:"clusterIds,omitempty"`
	ClusterID  string   `json:"clusterId,omitempty"`
}

type SizedRuntimeCatalog struct {
	Image               string             `json:"image"`
	Sizes               []ResourceTemplate `json:"sizes"`
	DefaultSizeID       string             `json:"defaultSizeId"`
	MaxRetentionSeconds int64              `json:"maxRetentionSeconds"`
}

// CatalogSpec is the only Runtime Catalog value persisted in the configuration
// JSON. Revision and audit metadata belong exclusively to the record envelope.
type CatalogSpec struct {
	Images      []RuntimeImage       `json:"images"`
	Development DevelopmentCatalog   `json:"development"`
	Workflow    FixedRuntimeTemplate `json:"workflow"`
	Serverless  SizedRuntimeCatalog  `json:"serverless"`
	// Agents 是 Fusion Agents 的独立平台配置。它不跟随 Development，
	// 也不替代仍保存在 Serverless 字段中的历史规格。
	Agents FixedRuntimeTemplate `json:"agents"`
	// ClusterBootstrap 记录一次性默认集群初始化。用户保存不能改写它。
	ClusterBootstrap *ClusterBootstrap `json:"clusterBootstrap,omitempty"`
	// CompanionTierSeeded 记录已执行过一次性轻量云电脑规格初始化；
	// 管理员随后手动删除该规格并保存后仍保持 true，重启控制面不会恢复已删除规格。
	CompanionTierSeeded bool `json:"companionTierSeeded,omitempty"`
}

// ClusterBootstrap 是已装配集群首次写入空成员列表的记录。之后的启动不再覆盖管理员选择。
type ClusterBootstrap struct {
	Development string `json:"development,omitempty"`
	Workflow    string `json:"workflow,omitempty"`
	Agents      string `json:"agents,omitempty"`
}

// WorkspaceCatalogSpec intentionally excludes Development. Personal
// Development Environments are User-scoped and must always resolve against the
// global catalog; only Task-bound Workflow and Serverless runtimes vary by
// Workspace.
type WorkspaceCatalogSpec struct {
	Workflow   FixedRuntimeTemplate `json:"workflow"`
	Serverless SizedRuntimeCatalog  `json:"serverless"`
}

// Catalog is the versioned record returned through the domain interface. The
// embedded spec keeps the existing flat Console JSON contract without making
// record metadata part of the persisted configuration payload.
type Catalog struct {
	Revision uint64 `json:"revision"`
	CatalogSpec
	UpdatedBy string    `json:"updatedBy,omitempty"`
	UpdatedAt time.Time `json:"updatedAt"`
	// Workspace metadata describes how this effective catalog was resolved.
	// It is never persisted inside a catalog configuration payload.
	WorkspaceID      string `json:"workspaceId,omitempty"`
	Overridden       bool   `json:"overridden"`
	OverrideRevision uint64 `json:"overrideRevision,omitempty"`
	// AgentsSectionPresent 表示持久化 JSON 含有 agents 段。它不进入配置载荷，
	// 也不能由调用方设置。缺段才允许一次性迁移；段存在但镜像为空仍是无效配置。
	AgentsSectionPresent bool `json:"-"`
}

// WorkspaceOverride is the independently versioned Workspace record. A
// non-overridden record is a tombstone that preserves its revision so a stale
// form cannot recreate an override after another administrator reset it.
type WorkspaceOverride struct {
	WorkspaceID string
	Revision    uint64
	CatalogSpec WorkspaceCatalogSpec
	UpdatedBy   string
	UpdatedAt   time.Time
	Overridden  bool
}

type DevelopmentSelection struct {
	Revision         uint64                     `json:"revision"`
	Image            ImageTemplate              `json:"image"`
	Resources        ResourceTemplate           `json:"resources"`
	ManagedServices  []ManagedServiceDefinition `json:"managedServices"`
	DefaultClusterID string                     `json:"defaultClusterId,omitempty"`
}

func DefaultProfile(image string) Profile {
	return Profile{RunnerImage: strings.TrimSpace(image), CPURequestMillis: DefaultCPURequestMillis, MemoryRequestMiB: DefaultMemoryRequestMiB, CPULimitMillis: DefaultCPULimitMillis, MemoryLimitMiB: DefaultMemoryLimitMiB, MaxRetentionSeconds: DefaultRetentionSeconds}
}

func DefaultCatalog(workflowImage, developmentImage string) Catalog {
	standard := ResourceTemplate{ID: "standard", Name: "标准型", CPURequestMillis: 2000, MemoryRequestMiB: 4096, CPULimitMillis: 2000, MemoryLimitMiB: 4096}
	enhanced := ResourceTemplate{ID: "enhanced", Name: "增强型", CPURequestMillis: 2000, MemoryRequestMiB: 4096, CPULimitMillis: 4000, MemoryLimitMiB: 8192}
	workflow := DefaultProfile(workflowImage)
	return Catalog{
		CatalogSpec: CatalogSpec{
			Development: DevelopmentCatalog{
				Images: []ImageTemplate{{ID: "ubuntu-24-04", Name: "Ubuntu 24.04", OperatingSystem: "ubuntu", Image: strings.TrimSpace(developmentImage)}},
				Sizes:  []ResourceTemplate{standard, enhanced}, ManagedServices: DefaultManagedServices(), DefaultImageID: "ubuntu-24-04", DefaultSizeID: "standard",
			},
			Workflow: FixedRuntimeTemplate{
				Image:               workflow.RunnerImage,
				Resources:           ResourceTemplate{ID: "workflow", Name: "Workflow 固定规格", CPURequestMillis: workflow.CPURequestMillis, MemoryRequestMiB: workflow.MemoryRequestMiB, CPULimitMillis: workflow.CPULimitMillis, MemoryLimitMiB: workflow.MemoryLimitMiB},
				MaxRetentionSeconds: workflow.MaxRetentionSeconds,
			},
			Serverless: SizedRuntimeCatalog{
				Image: workflow.RunnerImage,
				Sizes: []ResourceTemplate{
					{ID: "small", Name: "轻量型", CPURequestMillis: 250, MemoryRequestMiB: 512, CPULimitMillis: 1000, MemoryLimitMiB: 1024},
					{ID: "standard", Name: "标准型", CPURequestMillis: 500, MemoryRequestMiB: 1024, CPULimitMillis: 2000, MemoryLimitMiB: 2048},
				},
				DefaultSizeID: "standard", MaxRetentionSeconds: workflow.MaxRetentionSeconds,
			},
			Agents: FixedRuntimeTemplate{
				Image:               workflow.RunnerImage,
				Resources:           ResourceTemplate{ID: "agents", Name: "SkyMythos 默认规格", CPURequestMillis: 2000, MemoryRequestMiB: 4096, CPULimitMillis: 2000, MemoryLimitMiB: 4096},
				MaxRetentionSeconds: int64(24 * time.Hour / time.Second),
			},
		},
	}
}

func DefaultManagedServices() []ManagedServiceDefinition {
	return []ManagedServiceDefinition{
		{ID: "workspace-api", DisplayName: "Workspace API", Port: 8081, Protocol: "http", Exposure: "internal", HealthProbe: "http", UserVisible: true},
		{ID: "terminal", DisplayName: "Web Terminal", Port: 17681, Protocol: "websocket", Exposure: "internal", HealthProbe: "websocket", UserVisible: true},
	}
}

func Validate(value Profile) error {
	image := strings.TrimSpace(value.RunnerImage)
	validImage := digestImagePattern.MatchString(image) || taggedImagePattern.MatchString(image) && !strings.HasSuffix(strings.ToLower(image), ":latest")
	if !validImage {
		return ErrInvalid
	}
	if value.CPURequestMillis < 100 || value.CPURequestMillis > 32000 || value.CPULimitMillis < value.CPURequestMillis || value.CPULimitMillis > 32000 {
		return ErrInvalid
	}
	if value.MemoryRequestMiB < 128 || value.MemoryRequestMiB > 131072 || value.MemoryLimitMiB < value.MemoryRequestMiB || value.MemoryLimitMiB > 131072 {
		return ErrInvalid
	}
	if value.MaxRetentionSeconds < int64(time.Hour/time.Second) || value.MaxRetentionSeconds > int64(30*24*time.Hour/time.Second) {
		return ErrInvalid
	}
	return nil
}

func ValidateCatalog(value Catalog) error {
	if !validateRuntimeDirectory(value) {
		return ErrInvalid
	}
	if len(value.Development.Images) == 0 || len(value.Development.Sizes) == 0 || len(value.Development.ManagedServices) == 0 || len(value.Serverless.Sizes) == 0 {
		return ErrInvalid
	}
	images := map[string]struct{}{}
	for index := range value.Development.Images {
		item := &value.Development.Images[index]
		item.ID, item.Name, item.OperatingSystem, item.Image = strings.TrimSpace(item.ID), strings.TrimSpace(item.Name), strings.TrimSpace(item.OperatingSystem), strings.TrimSpace(item.Image)
		if !templateIDPattern.MatchString(item.ID) || item.Name == "" || item.OperatingSystem == "" || !validImage(item.Image) {
			return ErrInvalid
		}
		if _, duplicate := images[item.ID]; duplicate {
			return ErrInvalid
		}
		images[item.ID] = struct{}{}
	}
	if _, ok := images[value.Development.DefaultImageID]; !ok {
		return ErrInvalid
	}
	if !validateResources(value.Development.Sizes, value.Development.DefaultSizeID) ||
		!validateManagedServices(value.Development.ManagedServices) ||
		!validateResources([]ResourceTemplate{value.Workflow.Resources}, value.Workflow.Resources.ID) ||
		!validateResources(value.Serverless.Sizes, value.Serverless.DefaultSizeID) ||
		!validImage(value.Workflow.Image) || !validImage(value.Serverless.Image) || !validImage(value.Agents.Image) ||
		!validRetention(value.Workflow.MaxRetentionSeconds) || !validRetention(value.Serverless.MaxRetentionSeconds) || !validRetention(value.Agents.MaxRetentionSeconds) ||
		!validateResources([]ResourceTemplate{value.Agents.Resources}, value.Agents.Resources.ID) ||
		!validClusterBinding(value.Development.ClusterIDs, value.Development.ClusterID) ||
		!validClusterBinding(value.Workflow.ClusterIDs, value.Workflow.ClusterID) ||
		!validClusterBinding(value.Agents.ClusterIDs, value.Agents.ClusterID) {
		return ErrInvalid
	}
	return nil
}

func validClusterBinding(ids []string, defaultID string) bool {
	defaultID = strings.TrimSpace(defaultID)
	if len(ids) == 0 && defaultID == "" {
		return true
	}
	if defaultID == "" || !clusterIDPattern.MatchString(defaultID) {
		return false
	}
	seen := map[string]struct{}{}
	found := false
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if !clusterIDPattern.MatchString(id) {
			return false
		}
		if _, duplicate := seen[id]; duplicate {
			return false
		}
		seen[id] = struct{}{}
		if id == defaultID {
			found = true
		}
	}
	return found
}

func validateManagedServices(values []ManagedServiceDefinition) bool {
	seenIDs, seenPorts := map[string]struct{}{}, map[int32]struct{}{}
	for _, value := range values {
		if !templateIDPattern.MatchString(strings.TrimSpace(value.ID)) || strings.TrimSpace(value.DisplayName) == "" || value.Port < 1 || value.Port > 65535 || !value.UserVisible {
			return false
		}
		if value.Protocol != "http" && value.Protocol != "websocket" || value.Exposure != "internal" && value.Exposure != "node" || value.HealthProbe != value.Protocol {
			return false
		}
		if _, duplicate := seenIDs[value.ID]; duplicate {
			return false
		}
		if _, duplicate := seenPorts[value.Port]; duplicate {
			return false
		}
		seenIDs[value.ID], seenPorts[value.Port] = struct{}{}, struct{}{}
	}
	return true
}

// ValidateStoredCatalog checks invariants that only a persisted, versioned
// record can satisfy. Invalid operator input and corrupt authoritative state
// intentionally remain different error classes.
func ValidateStoredCatalog(value Catalog) error {
	if value.Revision == 0 || strings.TrimSpace(value.UpdatedBy) == "" || value.UpdatedAt.IsZero() || ValidateCatalog(value) != nil {
		return ErrCorruptCatalog
	}
	return nil
}

func validImage(image string) bool {
	image = strings.TrimSpace(image)
	return digestImagePattern.MatchString(image) || taggedImagePattern.MatchString(image) && !strings.HasSuffix(strings.ToLower(image), ":latest")
}

// preserveOrPinRuntimeImage 按这一份镜像单独判断。整份目录里另一份仍是历史 tag 时，这次保存仍然可以改当前页。
// 镜像字符串与已存值相同就保留，包括历史 tag；发生变化或此前没有镜像时，新值必须是 sha256 digest。
func preserveOrPinRuntimeImage(previous, next string) bool {
	next = strings.TrimSpace(next)
	if next == strings.TrimSpace(previous) {
		return true
	}
	return digestImagePattern.MatchString(next)
}

func validRetention(seconds int64) bool {
	return seconds >= int64(time.Hour/time.Second) && seconds <= int64(30*24*time.Hour/time.Second)
}

func CompanionTemplate() ResourceTemplate {
	return ResourceTemplate{
		ID:               "companion-slim",
		Name:             "轻量协调型",
		Tier:             TierCompanion,
		DiskGiB:          10,
		CPURequestMillis: 250,
		MemoryRequestMiB: 768,
		CPULimitMillis:   1000,
		MemoryLimitMiB:   2048,
	}
}

// DefaultBootstrapCatalog 为新部署提供含轻量云电脑规格的初始运行目录；保留 DefaultCatalog 给既有投影契约测试。
func DefaultBootstrapCatalog(workflowImage, developmentImage string) Catalog {
	catalog := DefaultCatalog(workflowImage, developmentImage)
	catalog.Development.Sizes = append([]ResourceTemplate{CompanionTemplate()}, catalog.Development.Sizes...)
	catalog.CompanionTierSeeded = true
	return catalog
}

func hasCompanionResource(values []ResourceTemplate) bool {
	for _, value := range values {
		if NormalizeTier(value.Tier) == TierCompanion {
			return true
		}
	}
	return false
}

func canInsertCompanionTemplate(values []ResourceTemplate, candidate ResourceTemplate) bool {
	if hasCompanionResource(values) {
		return false
	}
	for _, value := range values {
		if value.ID == candidate.ID || strings.EqualFold(strings.TrimSpace(value.Name), strings.TrimSpace(candidate.Name)) {
			return false
		}
	}
	return true
}

func validResourceTier(tier string) bool {
	return tier == "" || tier == TierCompanion || tier == TierWorkstation
}

// NormalizeTier 将缺省或空层级统一折叠为 workstation，保证存量目录与历史实例无损兼容。
func NormalizeTier(tier string) string {
	if strings.TrimSpace(tier) == TierCompanion {
		return TierCompanion
	}
	return TierWorkstation
}

func validateResources(values []ResourceTemplate, defaultID string) bool {
	seen, defaultFound := map[string]struct{}{}, false
	for _, value := range values {
		if !templateIDPattern.MatchString(strings.TrimSpace(value.ID)) || strings.TrimSpace(value.Name) == "" || !validResourceTier(strings.TrimSpace(value.Tier)) {
			return false
		}
		if _, duplicate := seen[value.ID]; duplicate {
			return false
		}
		seen[value.ID] = struct{}{}
		if value.ID == defaultID {
			defaultFound = true
		}
		if value.CPURequestMillis < 100 || value.CPURequestMillis > 32000 || value.CPULimitMillis < value.CPURequestMillis || value.CPULimitMillis > 32000 {
			return false
		}
		if value.MemoryRequestMiB < 128 || value.MemoryRequestMiB > 131072 || value.MemoryLimitMiB < value.MemoryRequestMiB || value.MemoryLimitMiB > 131072 {
			return false
		}
	}
	return defaultFound
}
