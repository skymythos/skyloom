package openapikey

import (
	"context"
	"time"
)

// StoredRecord 表示包含秘密哈希在内的完整持久化记录，仅供鉴权与仓库内部流转。
type StoredRecord struct {
	Key        Key
	SecretHash []byte
}

// CreateRecordInput 描述仓库层新建密钥所需的完整输入。
type CreateRecordInput struct {
	Key        Key
	SecretHash []byte
	Event      Event
}

// UpdateRecordInput 描述仓库层 CAS 编辑名称、说明与授权范围的输入。
type UpdateRecordInput struct {
	WorkspaceID      string
	KeyID            string
	ExpectedRevision int64
	Name             string
	Description      string
	Grants           []Grant
	Event            Event
}

// RenewRecordInput 描述仓库层 CAS 延长有效期的输入。
type RenewRecordInput struct {
	WorkspaceID      string
	KeyID            string
	ExpectedRevision int64
	ExpiresAt        time.Time
	Event            Event
}

// RotateRecordInput 描述仓库层 CAS 轮换秘密与升级 fok_v1 的输入。
type RotateRecordInput struct {
	WorkspaceID      string
	KeyID            string
	ExpectedRevision int64
	DisplayPrefix    string
	HashScheme       HashScheme
	SecretHash       []byte
	ExpiresAt        *time.Time
	Event            Event
}

// RevokeRecordInput 描述仓库层 CAS 吊销密钥的输入。
type RevokeRecordInput struct {
	WorkspaceID      string
	KeyID            string
	ExpectedRevision int64
	RevokedAt        time.Time
	RevokedBy        string
	Event            Event
}

// RebindOwnerRecordInput 描述仓库层 CAS 接管委托责任人的输入。
type RebindOwnerRecordInput struct {
	WorkspaceID      string
	KeyID            string
	ExpectedRevision int64
	NewOwnerID       string
	Event            Event
}

// Store 抽象平台 OpenAPI Key 的持久化存储能力。
type Store interface {
	Create(ctx context.Context, input CreateRecordInput) (Key, error)
	Get(ctx context.Context, workspaceID, keyID string) (Key, error)
	ListWorkspace(ctx context.Context, workspaceID string) ([]Key, error)
	ListEvents(ctx context.Context, workspaceID, keyID string, limit int) ([]Event, error)
	GetForAuthByID(ctx context.Context, keyID string) (StoredRecord, error)
	GetForAuthByHash(ctx context.Context, secretHash []byte) (StoredRecord, error)
	Update(ctx context.Context, input UpdateRecordInput) (Key, error)
	Renew(ctx context.Context, input RenewRecordInput) (Key, error)
	Rotate(ctx context.Context, input RotateRecordInput) (Key, error)
	Revoke(ctx context.Context, input RevokeRecordInput) (Key, error)
	RebindOwner(ctx context.Context, input RebindOwnerRecordInput) (Key, error)
	TouchLastUsed(ctx context.Context, keyID string, at time.Time, threshold time.Time) error
}
