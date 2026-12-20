package conversationpg

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safeio"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
)

// ArtifactService 以控制面 + S3 为 inputs/ 与 artifacts/ 的唯一权威，
// 支持浏览器在沙箱休眠状态下直接上传/下载，并严格强制租户路径隔离与配额上限。
type ArtifactService struct {
	blobs        transcriptstore.BlobSink
	quotaPerUser int64
	mu           sync.RWMutex
	entriesByKey map[string]WorkspaceArtifact
	usageByUser  map[string]int64
}

// NewArtifactService 构造 S3 权威工作区大文件服务（默认单用户 50 GiB 配额）。
func NewArtifactService(blobs transcriptstore.BlobSink, quotaPerUser int64) *ArtifactService {
	if blobs == nil {
		blobs = transcriptstore.NewMemoryBlobSink()
	}
	if quotaPerUser <= 0 {
		quotaPerUser = DefaultUserQuotaBytes
	}
	return &ArtifactService{
		blobs:        blobs,
		quotaPerUser: quotaPerUser,
		entriesByKey: make(map[string]WorkspaceArtifact),
		usageByUser:  make(map[string]int64),
	}
}

// Put 将上传的 inputs/ 或 artifacts/ 文件直接写入隔离租户 S3 键空间并登记元数据，无需唤醒沙箱。
func (a *ArtifactService) Put(
	ctx context.Context,
	userID, workspaceID, area, relPath, contentType string,
	data []byte,
) (WorkspaceArtifact, error) {
	uID, wsID, cleanArea, cleanRel, err := validateArtifactLocation(userID, workspaceID, area, relPath)
	if err != nil {
		return WorkspaceArtifact{}, err
	}
	s3Key := fmt.Sprintf("ws/%s/%s/%s/%s", wsID, uID, cleanArea, cleanRel)
	size := int64(len(data))
	if err := a.reserveQuota(uID, s3Key, size); err != nil {
		return WorkspaceArtifact{}, err
	}
	if err := a.blobs.PutSegment(ctx, s3Key, data); err != nil {
		a.rollbackQuota(uID, s3Key, size)
		return WorkspaceArtifact{}, err
	}
	sum := sha256.Sum256(data)
	if strings.TrimSpace(contentType) == "" {
		contentType = "application/octet-stream"
	}
	meta := WorkspaceArtifact{
		UserID: uID, WorkspaceID: wsID, Area: cleanArea, RelPath: cleanRel,
		S3Key: s3Key, SHA256: hex.EncodeToString(sum[:]), SizeBytes: size,
		ContentType: contentType, CreatedAt: time.Now().UTC(),
	}
	a.mu.Lock()
	a.entriesByKey[s3Key] = meta
	a.mu.Unlock()
	return meta, nil
}

// Get 直接从 S3 权威读取 inputs/ 或 artifacts/ 文件内容，无需唤醒沙箱。
func (a *ArtifactService) Get(ctx context.Context, userID, workspaceID, area, relPath string) (WorkspaceArtifact, []byte, error) {
	uID, wsID, cleanArea, cleanRel, err := validateArtifactLocation(userID, workspaceID, area, relPath)
	if err != nil {
		return WorkspaceArtifact{}, nil, err
	}
	s3Key := fmt.Sprintf("ws/%s/%s/%s/%s", wsID, uID, cleanArea, cleanRel)
	a.mu.RLock()
	meta, ok := a.entriesByKey[s3Key]
	a.mu.RUnlock()
	if !ok || meta.UserID != uID || meta.WorkspaceID != wsID {
		return WorkspaceArtifact{}, nil, ErrNotFound
	}
	rc, err := a.blobs.GetSegment(ctx, s3Key)
	if err != nil {
		return WorkspaceArtifact{}, nil, err
	}
	defer func() { _ = rc.Close() }()
	maxBytes := max(meta.SizeBytes, safeio.DefaultMaxBodyBytes)
	if a.quotaPerUser > 0 && maxBytes > a.quotaPerUser {
		maxBytes = a.quotaPerUser
	}
	raw, err := safeio.ReadAllLimit(rc, maxBytes)
	if err != nil {
		return WorkspaceArtifact{}, nil, err
	}
	return meta, raw, nil
}

// List 列出目标用户在指定工作区与目录区（inputs/artifacts）下的文件索引。
func (a *ArtifactService) List(userID, workspaceID, area string) ([]WorkspaceArtifact, error) {
	uID := strings.TrimSpace(userID)
	wsID := strings.TrimSpace(workspaceID)
	cleanArea := strings.TrimSpace(area)
	if uID == "" || wsID == "" || (cleanArea != "inputs" && cleanArea != "artifacts") {
		return nil, ErrInvalid
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	var out []WorkspaceArtifact
	for _, meta := range a.entriesByKey {
		if meta.UserID == uID && meta.WorkspaceID == wsID && meta.Area == cleanArea {
			out = append(out, meta)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].RelPath < out[j].RelPath })
	return out, nil
}

func (a *ArtifactService) reserveQuota(userID, s3Key string, newSize int64) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	prev := a.entriesByKey[s3Key].SizeBytes
	projected := a.usageByUser[userID] - prev + newSize
	if projected > a.quotaPerUser {
		return ErrQuotaExceeded
	}
	a.usageByUser[userID] = projected
	return nil
}

func (a *ArtifactService) rollbackQuota(userID, s3Key string, failedSize int64) {
	a.mu.Lock()
	prev := a.entriesByKey[s3Key].SizeBytes
	a.usageByUser[userID] = max(a.usageByUser[userID]-failedSize+prev, 0)
	a.mu.Unlock()
}

func validateArtifactLocation(userID, workspaceID, area, relPath string) (string, string, string, string, error) {
	uID := strings.TrimSpace(userID)
	wsID := strings.TrimSpace(workspaceID)
	cleanArea := strings.TrimSpace(area)
	if !validArtifactScope(uID, wsID, cleanArea) {
		return "", "", "", "", ErrInvalid
	}
	cleaned, ok := cleanArtifactRelPath(relPath)
	if !ok {
		return "", "", "", "", ErrInvalid
	}
	return uID, wsID, cleanArea, cleaned, nil
}

func validArtifactScope(uID, wsID, area string) bool {
	if uID == "" || wsID == "" || strings.ContainsAny(uID+wsID, "/\\\x00") {
		return false
	}
	return area == "inputs" || area == "artifacts"
}

func cleanArtifactRelPath(relPath string) (string, bool) {
	normalized := strings.ReplaceAll(strings.TrimSpace(relPath), "\\", "/")
	if normalized == "" || strings.HasPrefix(normalized, "/") || strings.ContainsAny(normalized, "\x00\r\n") {
		return "", false
	}
	cleaned := path.Clean(normalized)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return "", false
	}
	return cleaned, true
}
