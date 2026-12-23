package sandboxdiagnostic

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
)

var errInvalidArtifact = errors.New("invalid diagnostic artifact")

const (
	MaxArtifactBytes      = 4 << 20
	MaxArtifactChunkBytes = 64 << 10
	MaxArtifactPageSize   = 32
)

// ExecutionArtifact 是已净化的实际执行记录。Digest 绑定 Body 原始字节，不能由重新执行补造。
type ExecutionArtifact struct {
	ExecutionID string          `json:"executionId"`
	Phase       string          `json:"phase"`
	Digest      string          `json:"digest"`
	Body        json.RawMessage `json:"body"`
}

// Receipt 仅在控制面已持久接收对应摘要后返回。
type Receipt struct {
	Digest string `json:"digest"`
}

type ArtifactRef struct {
	ExecutionID string `json:"executionId"`
	Phase       string `json:"phase"`
	Digest      string `json:"digest"`
	Size        int    `json:"size"`
}

type ArtifactPage struct {
	Artifacts  []ArtifactRef `json:"artifacts"`
	NextCursor string        `json:"nextCursor,omitempty"`
}

type ArtifactChunk struct {
	ArtifactRef
	Offset int    `json:"offset"`
	Data   []byte `json:"data"`
	EOF    bool   `json:"eof"`
}

// ArtifactProvider 只暴露当前可信请求范围的待传记录，不能接受路径或扩大查询范围。
// 每次 List、Read、Acknowledge 都须从持久来源复核用户、Workspace、目标、Origin 和摘要。
// Acknowledge 的幂等键为执行 ID、阶段和摘要；仅控制面持久化后的 Receipt 可使记录已采集。
type ArtifactProvider interface {
	List(context.Context, Request, string) (ArtifactPage, error)
	Read(context.Context, Request, ArtifactRef, int, int) (ArtifactChunk, error)
	Acknowledge(context.Context, Request, ArtifactRef, Receipt) error
}

// Collector 将受限分块重组的完整记录持久化；同键异摘要须拒绝，重试不能重新执行程序。
type Collector interface {
	Accept(context.Context, Request, ExecutionArtifact) (Receipt, error)
}

func validArtifactRef(ref ArtifactRef) bool {
	digest, err := hex.DecodeString(ref.Digest)
	return validIdentifier(ref.ExecutionID) && (ref.Phase == "accepted" || ref.Phase == "terminal") &&
		err == nil && len(digest) == sha256.Size && hex.EncodeToString(digest) == ref.Digest && ref.Size > 0 && ref.Size <= MaxArtifactBytes
}

func validateArtifactBody(ref ArtifactRef, body []byte) error {
	if !validArtifactRef(ref) || len(body) != ref.Size || !json.Valid(body) {
		return errors.New("invalid diagnostic artifact")
	}
	digest := sha256.Sum256(body)
	if hex.EncodeToString(digest[:]) != ref.Digest {
		return errors.New("diagnostic artifact digest mismatch")
	}
	return nil
}
