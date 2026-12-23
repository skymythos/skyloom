package workspacesync

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// PVCMigrationReport 记录停机窗口内从存量开发机 PVC 导入 5 层隔离 S3 的核验统计。
type PVCMigrationReport struct {
	CheckpointID  string `json:"checkpointId"`
	UploadedFiles int    `json:"uploadedFiles"`
	ExcludedFiles int    `json:"excludedFiles"`
	VerifiedFiles int    `json:"verifiedFiles"`
	SkippedLinks  int    `json:"skippedLinks"`
}

// MigrateDirectoryToS3 扫描已挂载的存量工作区 PVC 目录，按分层前缀安全同步至租户隔离 S3，
// 自动排除符号链接与敏感个人凭据（.ssh、skybot-subscriptions），并对全部上传对象执行 SHA-256 回读核验。
func (e *SyncEngine) MigrateDirectoryToS3(
	ctx context.Context,
	scope TenantScope,
	pvcRoot string,
	incarnation uint64,
) (PVCMigrationReport, error) {
	if err := scope.Validate(); err != nil {
		return PVCMigrationReport{}, err
	}
	absRoot, err := filepath.Abs(strings.TrimSpace(pvcRoot))
	if err != nil {
		return PVCMigrationReport{}, ErrInvalidPath
	}
	files, skippedLinks, err := collectPVCFiles(absRoot)
	if err != nil {
		return PVCMigrationReport{}, err
	}
	res, err := e.SyncIncremental(ctx, scope, incarnation, incarnation, nil, files)
	if err != nil {
		return PVCMigrationReport{}, err
	}
	for _, entry := range res.Manifest.Files {
		if _, err := e.HydrateFile(ctx, entry); err != nil {
			return PVCMigrationReport{}, fmt.Errorf("verify migrated file %s: %w", entry.RelPath, err)
		}
	}
	if rawManifest, mErr := json.Marshal(res.Manifest); mErr == nil {
		if latestKey, kErr := scope.ObjectKey(LayerCheckpoints, "latest.json"); kErr == nil {
			if err := e.blobs.PutSegment(ctx, latestKey, rawManifest); err != nil {
				return PVCMigrationReport{}, fmt.Errorf("write latest checkpoint manifest: %w", err)
			}
		}
	}
	return PVCMigrationReport{
		CheckpointID:  res.Manifest.CheckpointID,
		UploadedFiles: res.UploadedFiles,
		ExcludedFiles: res.ExcludedFiles,
		VerifiedFiles: len(res.Manifest.Files),
		SkippedLinks:  skippedLinks,
	}, nil
}

func collectPVCFiles(absRoot string) ([]LocalFile, int, error) {
	root, err := os.OpenRoot(absRoot)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = root.Close() }()

	var files []LocalFile
	skippedLinks := 0
	err = filepath.WalkDir(absRoot, func(current string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.Type()&os.ModeSymlink != 0 {
			skippedLinks++
			return nil
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(absRoot, current)
		if err != nil {
			return err
		}
		relSlash := filepath.ToSlash(rel)
		layer, trimmed := classifyPVCLayer(relSlash)
		raw, err := root.ReadFile(relSlash)
		if err != nil {
			return err
		}
		files = append(files, LocalFile{Layer: layer, RelPath: trimmed, Content: raw})
		return nil
	})
	return files, skippedLinks, err
}

func classifyPVCLayer(relSlash string) (Layer, string) {
	switch {
	case strings.HasPrefix(relSlash, "inputs/"):
		return LayerInputs, strings.TrimPrefix(relSlash, "inputs/")
	case strings.HasPrefix(relSlash, "artifacts/"):
		return LayerArtifacts, strings.TrimPrefix(relSlash, "artifacts/")
	case strings.HasPrefix(relSlash, "repositories/"):
		return LayerRepositories, strings.TrimPrefix(relSlash, "repositories/")
	default:
		return LayerRepositories, relSlash
	}
}
