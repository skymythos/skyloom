// Package group 管理以群为资源身份的持久 Sandbox，管理员由群授权端口唯一维护。
package group

import (
	"context"
	"errors"
	"time"

	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

var (
	ErrNotFound = errors.New("group sandbox not found")
	ErrFenced   = errors.New("group sandbox is fenced for destruction")
	ErrBusy     = errors.New("group sandbox has active work")
	ErrNotReady = errors.New("group sandbox is not ready")
	ErrInvalid  = errors.New("invalid group sandbox input")
)

type State string

const (
	Provisioning State = "provisioning"
	Running      State = "running"
	Starting     State = "starting"
	Stopping     State = "stopping"
	Sleeping     State = "sleeping"
	Deleting     State = "deleting"
	Destroyed    State = "destroyed"
)

// Authorization 所有方法均以当前平台身份和有效群成员关系为准，不能依据资源管理员副本。
// ClaimAdministrator 必须原子检查成员并仅在 owner 为空时认领；已有 owner 时成功且不替换。
// RequireDissolved 只允许已确认解散，权限丢失、移群或上游查询失败均不得当成解散。
type Authorization interface {
	RequireMember(context.Context, string, string) error
	ClaimAdministrator(context.Context, string, string) error
	RequireAdministrator(context.Context, string, string) error
	TransferAdministrator(context.Context, string, string, string) error
	RequireDissolved(context.Context, string) error
}

// DataCleaner 幂等清理群数据；失败保留 deleting 状态供后续重试。
type DataCleaner interface {
	DeleteGroupData(context.Context, string) error
}

// Activity 观察实际执行；租约失效不代表执行结束，查询失败阻止休眠。
type Activity interface {
	ActiveExecutions(context.Context, string, string) (bool, error)
}

type RuntimeConfig struct {
	InstallationID   sandbox.InstallationID
	Image            string
	TemplateRef      string
	Revision         uint64
	Resources        sandbox.ResourceRequirements
	WorkspaceAPIPort int32
	TerminalPort     int32
}

type Config struct {
	Repository     Repository
	Provider       sandbox.Provider
	Authorization  Authorization
	Cleanup        DataCleaner
	Activity       Activity
	PostRestore    PostRestoreNotifier
	SecretLeases   sandbox.SecretLeaseBroker
	DaemonTokenKey []byte
	Runtime        RuntimeConfig
	IdleTimeout    time.Duration
	LeaseTTL       time.Duration
	Now            func() time.Time
}

// PostRestoreRequest carries the monotonic restore epoch sent to a
// memory-restored group Runner.
type PostRestoreRequest struct {
	RestoreEpoch uint64            `json:"restoreEpoch"`
	Credentials  map[string]string `json:"credentials,omitempty"`
}

// PostRestoreTarget identifies the restored group Runner endpoint.
type PostRestoreTarget struct {
	OwnerID     string
	Generation  uint64
	PodIP       string
	Port        int32
	BearerToken string
}

// PostRestoreNotifier notifies a restored group Runner after memory wake.
type PostRestoreNotifier interface {
	NotifyPostRestore(context.Context, PostRestoreTarget, PostRestoreRequest) error
}

// Access 可直接转换给 workspace；OwnerID 始终等于 GroupChatID。
// LeaseID 只保护闲时休眠，调用者须在执行期间续租，并在退出时 Release。
type Access struct {
	GroupChatID     string
	OwnerID         string
	EnvironmentID   string
	Generation      uint64
	State           State
	Handle          sandbox.Handle
	RuntimeEndpoint string
	BearerToken     string
	RunnerAccess    sandbox.RunnerAccess
	LeaseID         string
	LeaseExpiresAt  time.Time
}

type Lease struct {
	UserID    string    `json:"userId"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// Record 不保存管理员；Spec 在外部创建前持久化，重试不能改变创建输入。
type Record struct {
	GroupChatID      string                      `json:"groupChatId"`
	EnvironmentID    string                      `json:"environmentId"`
	Generation       uint64                      `json:"generation"`
	State            State                       `json:"state"`
	Spec             sandbox.SandboxSpec         `json:"spec"`
	Workspace        sandbox.PersistentWorkspace `json:"workspace"`
	Handle           sandbox.Handle              `json:"handle"`
	LastActivityAt   time.Time                   `json:"lastActivityAt"`
	Leases           map[string]Lease            `json:"leases"`
	Hibernated       bool                        `json:"hibernated,omitempty"`
	RestoreEpoch     uint64                      `json:"restoreEpoch,omitempty"`
	RuntimeDeleted   bool                        `json:"runtimeDeleted"`
	WorkspaceDeleted bool                        `json:"workspaceDeleted"`
	DataDeleted      bool                        `json:"dataDeleted"`
}

// Session 的每次 Save 都独立提交；WithGroup 锁覆盖完整外部副作用以串行同群操作。
type Session interface {
	LifecycleContext(context.Context) context.Context
	Load(context.Context) (Record, error)
	Save(context.Context, Record) error
}

type Repository interface {
	WithGroup(context.Context, string, func(Session) error) error
	List(context.Context) ([]string, error)
}
