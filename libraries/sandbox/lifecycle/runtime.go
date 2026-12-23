// Package sandbox defines the provider-neutral lifecycle contract used by the
// control plane. Kubernetes and Cube adapters must translate these values to
// their own API objects without leaking provider-specific types upstream.
package sandbox

import (
	"context"
	"errors"
	"time"

	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

var ErrNotFound = errors.New("sandbox not found")

type Provider interface {
	Create(context.Context, SandboxSpec) (Handle, error)
	Get(context.Context, Handle) (Status, error)
	List(context.Context) ([]Handle, error)
	Bind(context.Context, Handle, string, string) error
	Delete(context.Context, Handle) error
}

// LifecycleProvider is an optional capability for long-lived Sandboxes whose
// runtime can be suspended and resumed without changing its immutable spec.
// The control plane persists the desired state separately; providers apply the
// state to their native runtime and report the observed state through Get.
type LifecycleProvider interface {
	Stop(context.Context, Handle) error
	Start(context.Context, Handle) error
}

// CreationRuntimeRetirer is an optional observation capability for recovery
// flows. Stop records desired state; RetireRuntime returns only after the
// provider has observed that the prior backing runtime is no longer running.
// Callers must supply a context with a deadline.
type CreationRuntimeRetirer interface {
	RetireRuntime(context.Context, Handle) error
}

// DevelopmentRuntimeUpgrader 升级已停止的个人开发环境受控运行时。
// 镜像及 provider 部署配置指定的安全投影必须原子更新；实现须幂等，
// 并在写入结果不确定时读回确认。
type DevelopmentRuntimeUpgrader interface {
	InspectDevelopmentRuntime(context.Context, Handle) (DevelopmentRuntimeImages, error)
	UpgradeDevelopmentRuntime(context.Context, Handle, DevelopmentRuntimeImages, string) error
}

type DevelopmentRuntimeImages struct {
	// RuntimeIsolationRevision 固定被观察的容器安全投影，参与运行时升级 CAS。
	RuntimeIsolationRevision string `json:"runtimeIsolationRevision,omitempty"`
	RunnerImage              string `json:"runnerImage"`
	HomeInitImage            string `json:"homeInitImage"`
	ResourceUID              string `json:"resourceUid"`
	ResourceVersion          string `json:"resourceVersion"`
}

// WorkspaceBootstrapRef 是 Provider 观察到的编辑证明候选；它不表示原生编辑已可用。
type WorkspaceBootstrapRef struct {
	Nonce         string `json:"nonce"`
	OwnerID       string `json:"ownerId"`
	EnvironmentID string `json:"environmentId"`
	Identity      string `json:"pvcUid"`
}

// PersistentWorkspaceStatus 返回 Provider 管理的存储引用和不可替换的数据身份。
// Ready 表示已有数据可恢复；首次分配允许等待消费者，随后由运行时就绪完成启动。
// StorageProfile 仅是 Provider 的展示信息，不参与业务层的存储能力判断。
// Created 只在本次 Ensure 确定新建成功时为真；复用及结果不确定时为假。
// 历史 JSON 字段名保留，业务层不得解释 Reference、Identity 或 StorageProfile。
type PersistentWorkspaceStatus struct {
	Reference      string                 `json:"claimName"`
	Identity       string                 `json:"uid"`
	Ready          bool                   `json:"ready"`
	Created        bool                   `json:"created,omitempty"`
	SizeGiB        int                    `json:"sizeGiB"`
	StorageProfile string                 `json:"storageClassName,omitempty"`
	Bootstrap      *WorkspaceBootstrapRef `json:"bootstrap,omitempty"`
}

// PersistentWorkspaceProvider owns durable workspace allocations separately
// from Sandbox lifecycle. Stop must never remove the allocation, and Delete is
// explicit so the development-environment retention policy stays authoritative.
type PersistentWorkspaceProvider interface {
	EnsurePersistentWorkspace(context.Context, PersistentWorkspace) (PersistentWorkspaceStatus, error)
	GetPersistentWorkspace(context.Context, string) (PersistentWorkspaceStatus, error)
	DeletePersistentWorkspace(context.Context, string, string) error
}

// SecretSealer is an optional provider capability. Once init containers and
// the runner are healthy, the control plane removes the provider-side Secret;
// already-started processes retain only their in-memory environment values.
type SecretSealer interface {
	SealSecrets(context.Context, Handle) error
}

// RetentionMarker records the observed terminal time and immutable deletion
// deadline on the provider resource. It contains no secret data.
type RetentionMarker interface {
	MarkRetention(context.Context, Handle, time.Time, time.Time) error
}

// RunnerAccessResolver refreshes relay routes whose generation may change
// independently of the Sandbox lifecycle.
type RunnerAccessResolver interface {
	ResolveRunnerAccess(context.Context, Handle) (RunnerAccess, error)
}

type EnvVar struct {
	Name  string
	Value string
}

// Runner bootstrap locks are owned by the Runner V1 contract. Aliases keep the
// lifecycle API source-compatible while preventing a second semantic model
// from growing inside the Sandbox implementation library.
const RunnerModelAPIKeyEnv = runnerv1.RunnerModelAPIKeyEnv
const CapabilityLockVersion = runnerv1.CapabilityLockVersion

type CapabilityLock = runnerv1.CapabilityLock
type SkillBundleLock = runnerv1.SkillBundleLock
type StdioMCPLock = runnerv1.StdioMCPLock

type LocalMCPLock = runnerv1.LocalMCPLock
type RemoteMCPLock = runnerv1.RemoteMCPLock
type ConnectorBindingLock = runnerv1.ConnectorBindingLock
type StageCapabilityProfile = runnerv1.StageCapabilityProfile

type ResourceRequirements struct {
	Requests map[string]string `json:"requests,omitempty"`
	Limits   map[string]string `json:"limits,omitempty"`
}

type Handle struct {
	ID                 string         `json:"id"`
	TaskID             string         `json:"taskId"`
	Endpoint           string         `json:"endpoint"`
	PublicTaskID       string         `json:"publicTaskId,omitempty"`
	WorkspaceID        string         `json:"workspaceId,omitempty"`
	InstallationID     InstallationID `json:"installationId,omitempty"`
	ProviderID         string         `json:"providerId,omitempty"`
	ProviderInstanceID string         `json:"providerInstanceId,omitempty"`
	ProtocolVersion    string         `json:"protocolVersion,omitempty"`
	SpecDigest         SpecDigest     `json:"specDigest,omitempty"`
	RunnerAccess       RunnerAccess   `json:"runnerAccess,omitempty"`
	// Properties is opaque provider state persisted by the control plane and
	// interpreted only by the provider that created the handle.
	Properties map[string]string `json:"properties,omitempty"`
}

type Status struct {
	Phase              Phase
	Ready              bool
	Endpoint           string
	ReasonCode         ReasonCode
	Retryable          bool
	ObservedGeneration uint64
	// RunnerAccess is populated by V1 providers. Endpoint remains during the
	// legacy Provider migration so existing adapters keep compiling.
	RunnerAccess RunnerAccess
	PodIP        string
	NodeName     string
	Access       map[string]AccessEndpoint
}

type AccessEndpoint struct {
	Host  string `json:"host"`
	Port  int32  `json:"port"`
	Scope string `json:"scope"`
}

type ReasonCode string

const (
	ReasonNone              ReasonCode = ""
	ReasonProvisioning      ReasonCode = "provisioning"
	ReasonInvalidSpec       ReasonCode = "invalid-spec"
	ReasonCapacityExhausted ReasonCode = "capacity-exhausted"
	ReasonBootstrapFailed   ReasonCode = "bootstrap-failed"
	ReasonRunnerUnavailable ReasonCode = "runner-unavailable"
)

type Phase string

const (
	PhaseUnknown   Phase = "unknown"
	PhasePending   Phase = "pending"
	PhaseRunning   Phase = "running"
	PhaseSucceeded Phase = "succeeded"
	PhaseFailed    Phase = "failed"
)

func (phase Phase) Terminal() bool { return phase == PhaseSucceeded || phase == PhaseFailed }
