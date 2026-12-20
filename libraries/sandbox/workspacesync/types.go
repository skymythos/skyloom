// Package workspacesync 提供个人开发工作台的本地 NVMe + 5 层隔离加密 S3 增量同步、
// 二级休眠（短空闲 Pause / 长空闲与升镜像销毁重建）、快拉/懒拉分层唤醒以及存量 PVC 离线迁 S3 能力。
// 严格满足 T2（WorkspaceSyncAndSleep）与 L3（WorkspacePathAndTenantIsolation）形式化不变式。
package workspacesync

import (
	"errors"
	"fmt"
	"path"
	"strings"
	"time"
)

// StorageVolumeMode 标识工作台持久化挂载模式；默认多云 NVMe+S3，保留 CSI 与 E2B Volumes 扩展口。
type StorageVolumeMode string

const (
	// VolumeModeNVMeS3 默认多云统一模式：本地 NVMe emptyDir + 5 层隔离加密 S3 增量同步。
	VolumeModeNVMeS3 StorageVolumeMode = "nvme-s3"
	// VolumeModeOpenKruiseCSI 保留扩展口：对接 OpenKruise CSI 持久化卷。
	VolumeModeOpenKruiseCSI StorageVolumeMode = "openkruise-csi"
	// VolumeModeE2BVolumes 保留扩展口：对接标准 E2B Volumes 持久化卷。
	VolumeModeE2BVolumes StorageVolumeMode = "e2b-volumes"
)

// Layer 标识工作区 5 层物理隔离目录。
type Layer string

const (
	LayerRepositories Layer = "repositories"
	LayerInputs       Layer = "inputs"
	LayerArtifacts    Layer = "artifacts"
	LayerCheckpoints  Layer = "checkpoints"
	LayerMeta         Layer = "meta"
)

const (
	// DefaultShortIdleThreshold 默认短空闲阈值（30 分钟），触发先刷 S3 再 Pause。
	DefaultShortIdleThreshold = 30 * time.Minute
	// DefaultLongIdleThreshold 默认长空闲阈值（24 小时），触发终态 S3 同步后销毁 Pod。
	DefaultLongIdleThreshold = 24 * time.Hour
	// DefaultCheckpointRetentionDays 默认可回滚检查点保留天数（7 天）。
	DefaultCheckpointRetentionDays = 7
	// DefaultMaxRetainedCheckpoints 默认最多保留的可回滚检查点数（20 个）。
	DefaultMaxRetainedCheckpoints = 20
	// DefaultLazyHydrateThresholdBytes 超过 2 MiB 的非当前轮引用文件在冷唤醒时延后按需懒拉。
	DefaultLazyHydrateThresholdBytes int64 = 2 << 20
)

var (
	// ErrInvalidScope 表示租户隔离标识（org/workspace/user）非法或含越界字符。
	ErrInvalidScope = errors.New("workspacesync: invalid tenant scope")
	// ErrInvalidPath 表示相对路径为空、越界穿越或位于未授权层级。
	ErrInvalidPath = errors.New("workspacesync: invalid workspace path")
	// ErrExcludedCredentialPath 表示路径命中个人订阅 OAuth 或 .ssh 敏感凭据目录，禁止写入可回滚工作区快照。
	ErrExcludedCredentialPath = errors.New("workspacesync: sensitive credential path excluded from workspace snapshot")
	// ErrStaleIncarnation 表示旧沙箱化身尝试写入 S3 同步，已被代际围栏拒绝以防僵尸双挂。
	ErrStaleIncarnation = errors.New("workspacesync: stale sandbox incarnation fenced")
	// ErrDigestMismatch 表示回水文件 SHA-256 与清单摘要不匹配。
	ErrDigestMismatch = errors.New("workspacesync: hydrated file digest mismatch")
)

// TenantScope 唯一绑定租户工作区 S3 键空间，防止跨租户 CAS 去重或路径碰撞（L3 不变式）。
type TenantScope struct {
	OrgID       string `json:"orgId"`
	WorkspaceID string `json:"workspaceId"`
	UserID      string `json:"userId"`
}

// Validate 核验租户三元组非空且不含路径分隔符或控制字符。
func (s TenantScope) Validate() error {
	for _, seg := range []string{s.OrgID, s.WorkspaceID, s.UserID} {
		trimmed := strings.TrimSpace(seg)
		if trimmed == "" || trimmed == "." || trimmed == ".." || strings.ContainsAny(trimmed, "/\\\x00\r\n") {
			return ErrInvalidScope
		}
	}
	return nil
}

// ObjectKey 构造租户专属的 5 层隔离 S3 对象键：ws/<org>/<ws>/<user>/<layer>/<cleanRelPath>。
// 严禁跨租户复用内容寻址路径，且禁止路径穿越和敏感个人凭据落入工作区快照。
func (s TenantScope) ObjectKey(layer Layer, relPath string) (string, error) {
	if err := s.Validate(); err != nil {
		return "", err
	}
	if !isValidLayer(layer) {
		return "", fmt.Errorf("%w: unknown layer %q", ErrInvalidPath, layer)
	}
	cleanRel, err := CleanRelativePath(relPath)
	if err != nil {
		return "", err
	}
	if IsExcludedWorkspacePath(cleanRel) {
		return "", fmt.Errorf("%w: %s", ErrExcludedCredentialPath, cleanRel)
	}
	return fmt.Sprintf("ws/%s/%s/%s/%s/%s",
		strings.TrimSpace(s.OrgID),
		strings.TrimSpace(s.WorkspaceID),
		strings.TrimSpace(s.UserID),
		string(layer),
		cleanRel,
	), nil
}

// CleanRelativePath 规范化工作区相对路径并拒绝绝对路径、空路径及 ../ 穿越。
func CleanRelativePath(raw string) (string, error) {
	normalized := strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/")
	if normalized == "" || strings.HasPrefix(normalized, "/") || strings.ContainsAny(normalized, "\x00\r\n") {
		return "", ErrInvalidPath
	}
	cleaned := path.Clean(normalized)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return "", ErrInvalidPath
	}
	return cleaned, nil
}

// IsExcludedWorkspacePath 判断路径是否命中必须交由 SecretStore 独立托管的敏感个人凭据目录。
func IsExcludedWorkspacePath(raw string) bool {
	cleaned := path.Clean("/" + strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/"))
	for _, prefix := range []string{
		"/.fusion/skybot-subscriptions",
		"/home/fusion/.fusion/skybot-subscriptions",
		"/.ssh",
		"/home/fusion/.ssh",
	} {
		if cleaned == prefix || strings.HasPrefix(cleaned, prefix+"/") {
			return true
		}
	}
	return false
}

func isValidLayer(layer Layer) bool {
	switch layer {
	case LayerRepositories, LayerInputs, LayerArtifacts, LayerCheckpoints, LayerMeta:
		return true
	default:
		return false
	}
}
