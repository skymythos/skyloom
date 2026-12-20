package secretstorage

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"sync"
	"time"
)

// Record 表示持久化在控制面存储（如 fusion_secrets 表）中的一条加密凭据记录。
type Record struct {
	ID         string
	Scope      Scope
	KeyVersion string
	Ciphertext string
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// Repository 抽象底层密文记录表读写，使 libraries/secretstorage 不耦合具体数据库驱动。
type Repository interface {
	PutRecord(ctx context.Context, rec Record) error
	GetRecord(ctx context.Context, id string) (Record, error)
	DeleteRecord(ctx context.Context, id string) error
}

// EnvelopeStore 实现基于 KeyProvider 与 Repository 的默认 pg-encrypted SecretStore。
type EnvelopeStore struct {
	repo Repository
	keys KeyProvider
	now  func() time.Time
}

// NewEnvelopeStore 构造使用 keys 做信封加密、repo 做持久化的 pg-encrypted SecretStore。
func NewEnvelopeStore(repo Repository, keys KeyProvider) (*EnvelopeStore, error) {
	if repo == nil || keys == nil {
		return nil, fmt.Errorf("%w: repository and key provider are required", ErrInvalid)
	}
	return &EnvelopeStore{repo: repo, keys: keys, now: time.Now}, nil
}

// Provider 返回存储后端标识 pg-encrypted。
func (s *EnvelopeStore) Provider() string { return ProviderPGEncrypted }

// Put 加密凭据并持久化，返回不透明 SecretRef（pg-encrypted://<id>）。
func (s *EnvelopeStore) Put(ctx context.Context, scope Scope, value []byte) (SecretRef, error) {
	if err := scope.Validate(); err != nil {
		return "", err
	}
	if len(value) == 0 {
		return "", fmt.Errorf("%w: secret value must not be empty", ErrInvalid)
	}
	id, err := randomSecretID()
	if err != nil {
		return "", err
	}
	ver, cipherText, err := s.keys.Wrap(ctx, value, scope.AAD())
	if err != nil {
		return "", err
	}
	now := s.now().UTC()
	rec := Record{
		ID: id, Scope: scope, KeyVersion: ver, Ciphertext: cipherText,
		CreatedAt: now, UpdatedAt: now,
	}
	if err := s.repo.PutRecord(ctx, rec); err != nil {
		return "", err
	}
	return FormatSecretRef(ProviderPGEncrypted, id)
}

// Get 强校验租户 Scope 归属与 AAD 后解密返回明文。
func (s *EnvelopeStore) Get(ctx context.Context, scope Scope, ref SecretRef) ([]byte, error) {
	rec, err := s.loadScopedRecord(ctx, scope, ref)
	if err != nil {
		return nil, err
	}
	return s.keys.Unwrap(ctx, rec.KeyVersion, rec.Ciphertext, scope.AAD())
}

// Delete 核验 Scope 归属后物理删除底层密文记录。
func (s *EnvelopeStore) Delete(ctx context.Context, scope Scope, ref SecretRef) error {
	rec, err := s.loadScopedRecord(ctx, scope, ref)
	if err != nil {
		return err
	}
	return s.repo.DeleteRecord(ctx, rec.ID)
}

// Rotate 使用当前激活主密钥版本重新封装存量密文。
func (s *EnvelopeStore) Rotate(ctx context.Context, scope Scope, ref SecretRef) error {
	rec, err := s.loadScopedRecord(ctx, scope, ref)
	if err != nil {
		return err
	}
	if rec.KeyVersion == s.keys.ActiveVersion() {
		return nil
	}
	plain, err := s.keys.Unwrap(ctx, rec.KeyVersion, rec.Ciphertext, scope.AAD())
	if err != nil {
		return err
	}
	ver, cipherText, err := s.keys.Wrap(ctx, plain, scope.AAD())
	if err != nil {
		return err
	}
	rec.KeyVersion = ver
	rec.Ciphertext = cipherText
	rec.UpdatedAt = s.now().UTC()
	return s.repo.PutRecord(ctx, rec)
}

// ValidateExternalRef 在纯本地 pg-encrypted 模式下拒绝外部 Vault 引用。
func (s *EnvelopeStore) ValidateExternalRef(_ context.Context, _ Scope, ref SecretRef) error {
	return fmt.Errorf("%w: external ref %q requires external vault backend", ErrUnsupportedProvider, ref)
}

func (s *EnvelopeStore) loadScopedRecord(ctx context.Context, scope Scope, ref SecretRef) (Record, error) {
	if err := scope.Validate(); err != nil {
		return Record{}, err
	}
	provider, id, err := ParseSecretRef(ref)
	if err != nil {
		return Record{}, err
	}
	if provider != ProviderPGEncrypted {
		return Record{}, fmt.Errorf("%w: %s", ErrUnsupportedProvider, provider)
	}
	rec, err := s.repo.GetRecord(ctx, id)
	if err != nil {
		return Record{}, err
	}
	if !rec.Scope.Equal(scope) {
		return Record{}, ErrScopeMismatch
	}
	return rec, nil
}

func randomSecretID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw[:]), nil
}

// MemoryRepository 提供线程安全的内存密文仓储，用于单元测试与无数据库演练。
type MemoryRepository struct {
	mu      sync.RWMutex
	records map[string]Record
}

// NewMemoryRepository 构造空的内存密文仓储。
func NewMemoryRepository() *MemoryRepository {
	return &MemoryRepository{records: make(map[string]Record)}
}

// PutRecord 写入或更新指定 ID 的密文记录。
func (m *MemoryRepository) PutRecord(_ context.Context, rec Record) error {
	m.mu.Lock()
	m.records[rec.ID] = rec
	m.mu.Unlock()
	return nil
}

// GetRecord 按 ID 查询密文记录。
func (m *MemoryRepository) GetRecord(_ context.Context, id string) (Record, error) {
	m.mu.RLock()
	rec, ok := m.records[id]
	m.mu.RUnlock()
	if !ok {
		return Record{}, ErrNotFound
	}
	return rec, nil
}

// DeleteRecord 按 ID 删除密文记录。
func (m *MemoryRepository) DeleteRecord(_ context.Context, id string) error {
	m.mu.Lock()
	delete(m.records, id)
	m.mu.Unlock()
	return nil
}
