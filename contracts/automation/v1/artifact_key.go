package automation

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// ArtifactKeyRoot 是产物在 S3 桶中的独立前缀。产物可以与知识库或能力资产共用一个桶，
// 因为其他子系统的对象键不以这个前缀开头。
const ArtifactKeyRoot = "automation"

// plainSegment 是可以直接作为对象键片段的工作区 ID。它不含 "."，
// 所以不会与 "h." 开头的摘要形式相同。
var plainSegment = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

// ValidWorkspaceID 报告工作区 ID 是否可以出现在产物键中：不为空，最多 128 字节，
// 两端没有空白，并且不含控制字符。
func ValidWorkspaceID(id string) bool {
	if id == "" || len(id) > 128 || strings.TrimSpace(id) != id {
		return false
	}
	return !strings.ContainsFunc(id, func(r rune) bool { return r < 0x20 || r == 0x7f })
}

// WorkspaceSegment 把工作区 ID 编码为一个安全的键片段。满足 plainSegment 的 ID 原样返回；
// 其他 ID 返回 "h." 加 SHA-256 的前 32 位十六进制。编码是确定的，两种形式不会相同。
func WorkspaceSegment(id string) (string, error) {
	if !ValidWorkspaceID(id) {
		return "", fmt.Errorf("invalid workspace id")
	}
	if plainSegment.MatchString(id) {
		return id, nil
	}
	digest := sha256.Sum256([]byte(id))
	return "h." + hex.EncodeToString(digest[:16]), nil
}

// ArtifactRunPrefix 返回一次 Run 的产物键前缀：automation/<工作区片段>/runs/<Run ID>/。
func ArtifactRunPrefix(workspace, runID string) (string, error) {
	segment, err := WorkspaceSegment(workspace)
	if err != nil {
		return "", err
	}
	if !MatchRunID(runID) {
		return "", fmt.Errorf("invalid run id")
	}
	return ArtifactKeyRoot + "/" + segment + "/runs/" + runID + "/", nil
}

// ArtifactKey 返回一次 Attempt 的产物键前缀：automation/<工作区片段>/runs/<Run>/<节点>/a<次数>。
func ArtifactKey(workspace, runID, nodeID string, attempt int) (string, error) {
	prefix, err := ArtifactRunPrefix(workspace, runID)
	if err != nil {
		return "", err
	}
	if nodeID == "" || strings.ContainsAny(nodeID, `/\`) || attempt < 1 {
		return "", fmt.Errorf("invalid artifact node or attempt")
	}
	return prefix + nodeID + "/a" + strconv.Itoa(attempt), nil
}

// OwnsArtifactKey 报告对象键是否在这个工作区的这个 Run 的前缀 automation/<工作区>/runs/<Run>/ 下。
func OwnsArtifactKey(workspace, runID, key string) bool {
	if !ValidWorkspaceID(workspace) || !MatchRunID(runID) {
		return false
	}
	prefix, err := ArtifactRunPrefix(workspace, runID)
	return err == nil && strings.HasPrefix(key, prefix)
}
