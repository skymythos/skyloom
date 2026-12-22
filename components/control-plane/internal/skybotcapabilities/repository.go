package skybotcapabilities

import (
	"context"
	"errors"
	"time"
)

var (
	// ErrInvalid 表示请求参数不合法。
	ErrInvalid = errors.New("invalid skybot capability request")
	// ErrForbidden 表示当前用户无权读取或安装目标能力。
	ErrForbidden = errors.New("skybot capability access forbidden")
	// ErrNotFound 表示目标能力或安装记录不存在。
	ErrNotFound = errors.New("skybot capability not found")
	// ErrReservedSkill 表示目标 Skill 使用了系统保留名称，不能重复安装。
	ErrReservedSkill = errors.New("reserved system skill cannot be installed")
	// ErrInvalidSkillBundle 表示 Skill 包归档或完整性校验失败，无法安装。
	ErrInvalidSkillBundle = errors.New("skill bundle archive is invalid or corrupted")
	// ErrUnavailable 表示能力目录或仓储服务当前不可用。
	ErrUnavailable = errors.New("skybot capability service unavailable")
)

const (
	KindSkill = "skill"
	KindMCP   = "mcp"

	SourceAsset      = "asset"
	SourceCapability = "capability"

	StatusReady        = "ready"
	StatusAuthRequired = "auth_required"
	StatusUnavailable  = "unavailable"
	StatusDegraded     = "degraded"

	SyncSynced         = "synced"
	SyncPendingSandbox = "pending_sandbox"
	SyncFailed         = "sync_failed"
	SyncNoSandbox      = "no_sandbox"
)

// InstalledCapabilityRecord 表示持久化的用户级 SkyBot 能力安装记录。
type InstalledCapabilityRecord struct {
	UserID            string    `json:"userId"`
	Kind              string    `json:"kind"`
	CapabilityID      string    `json:"capabilityId"`
	SourceType        string    `json:"sourceType"`
	OriginWorkspaceID string    `json:"originWorkspaceId"`
	Enabled           bool      `json:"enabled"`
	InstalledAt       time.Time `json:"installedAt"`
	UpdatedAt         time.Time `json:"updatedAt"`
}

// Repository 管理用户级 SkyBot 能力安装记录和单调递增版本。
type Repository interface {
	List(ctx context.Context, userID string) ([]InstalledCapabilityRecord, uint64, error)
	Upsert(ctx context.Context, record InstalledCapabilityRecord) (uint64, error)
	SetEnabled(ctx context.Context, userID, kind, capabilityID string, enabled bool, now time.Time) (uint64, error)
	Delete(ctx context.Context, userID, kind, capabilityID string, now time.Time) (uint64, bool, error)
}
