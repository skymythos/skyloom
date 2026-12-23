// Package planningstate 定义请求级规划持久合同；候选正文仍使用 Planner 的原始 Proposal JSON。
package planningstate

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
)

var (
	ErrConflict      = errors.New("planning operation conflict")
	ErrFenced        = errors.New("planning generation fenced")
	ErrCanceled      = errors.New("planning canceled")
	ErrCommitted     = errors.New("planning already committed")
	ErrCommitUnknown = errors.New("planning commit_unknown")
)

// BeginRequest 的 ExpectedGeneration 是恢复 CAS；0 首次创建，已有请求必须提供当前代次。
type BeginRequest struct {
	WorkspaceID        string `json:"workspaceId"`
	RequestID          string `json:"requestId"`
	TaskID             string `json:"taskId"`
	OwnerID            string `json:"ownerId"`
	InputSHA256        string `json:"inputSha256"`
	ExpectedGeneration uint64 `json:"expectedGeneration"`
}

type Request struct {
	WorkspaceID string               `json:"workspaceId"`
	RequestID   string               `json:"requestId"`
	TaskID      string               `json:"taskId"`
	OwnerID     string               `json:"ownerId"`
	InputSHA256 string               `json:"inputSha256"`
	Generation  uint64               `json:"generation"`
	State       string               `json:"state"`
	Checkpoint  *Checkpoint          `json:"checkpoint,omitempty"`
	Receipt     *Receipt             `json:"receipt,omitempty"`
	Operations  map[string]Operation `json:"operations"`
}

// Checkpoint 把原 Proposal、读取证据和阶段作为同一个修订保存，避免恢复到缺失证据的候选。
type Checkpoint struct {
	Revision    uint64          `json:"revision"`
	CandidateID string          `json:"candidateId"`
	Stage       string          `json:"stage"`
	Payload     json.RawMessage `json:"payload"`
	SHA256      string          `json:"sha256"`
}

type CheckpointRequest struct {
	WorkspaceID      string          `json:"workspaceId"`
	RequestID        string          `json:"requestId"`
	Generation       uint64          `json:"generation"`
	OperationID      string          `json:"operationId"`
	ExpectedRevision uint64          `json:"expectedRevision"`
	CandidateID      string          `json:"candidateId"`
	Stage            string          `json:"stage"`
	Payload          json.RawMessage `json:"payload"`
}

// CommitRequest 只能由受信服务校验后构造；QualityReport 保存实际证据，不表示未运行的 Verifier 已通过。
type CommitRequest struct {
	WorkspaceID       string          `json:"workspaceId"`
	RequestID         string          `json:"requestId"`
	Generation        uint64          `json:"generation"`
	OperationID       string          `json:"operationId"`
	CandidateRevision uint64          `json:"candidateRevision"`
	QualityReport     json.RawMessage `json:"qualityReport"`
}

type Operation struct {
	SHA256   string `json:"sha256"`
	Revision uint64 `json:"revision"`
}

type Receipt struct {
	RequestID        string          `json:"requestId"`
	WorkspaceID      string          `json:"workspaceId"`
	TaskID           string          `json:"taskId"`
	SnapshotRevision uint64          `json:"snapshotRevision"`
	SnapshotSHA256   string          `json:"snapshotSha256"`
	CandidateSHA256  string          `json:"candidateSha256"`
	QualitySHA256    string          `json:"qualitySha256"`
	QualityReport    json.RawMessage `json:"qualityReport"`
	CommittedAt      string          `json:"committedAt"`
	EventID          string          `json:"eventId"`
}

// Digest 对规范化 JSON（或非 JSON 原文）计算摘要；同 operationId 更换任何请求字段均被拒绝。
func Digest(value []byte) string {
	var decoded any
	decoder := json.NewDecoder(bytes.NewReader(value))
	decoder.UseNumber()
	if json.Valid(value) && decoder.Decode(&decoded) == nil {
		if canonical, err := json.Marshal(decoded); err == nil {
			value = canonical
		}
	}
	sum := sha256.Sum256(value)
	return hex.EncodeToString(sum[:])
}
