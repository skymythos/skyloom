package secretstorage

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io"
	"strings"
	"sync"
)

const minRawKeyBytes = 32

// LocalAESKeyProvider 实现支持多版本主密钥轮换的本地 AES-256-GCM KeyProvider（local-aes-multi）。
// 轮换到新版本后保留旧版本解密环，保证历史密文持续可读且可后台平滑重加密。
type LocalAESKeyProvider struct {
	mu     sync.RWMutex
	active string
	keys   map[string][32]byte
}

// NewLocalAESKeyProvider 使用指定激活版本及版本密钥表构造多版本 AES KeyProvider。
func NewLocalAESKeyProvider(activeVersion string, rawKeys map[string][]byte) (*LocalAESKeyProvider, error) {
	active := strings.TrimSpace(activeVersion)
	if active == "" || len(rawKeys) == 0 {
		return nil, fmt.Errorf("%w: active version and keyring are required", ErrInvalid)
	}
	derived := make(map[string][32]byte, len(rawKeys))
	for ver, raw := range rawKeys {
		v := strings.TrimSpace(ver)
		if v == "" || len(raw) < minRawKeyBytes {
			return nil, fmt.Errorf("%w: key version %q must be >= %d bytes", ErrInvalid, ver, minRawKeyBytes)
		}
		derived[v] = sha256.Sum256(raw)
	}
	if _, ok := derived[active]; !ok {
		return nil, fmt.Errorf("%w: active version %q not found in keyring", ErrInvalid, active)
	}
	return &LocalAESKeyProvider{active: active, keys: derived}, nil
}

// Name 返回提供方标识 local-aes-multi。
func (p *LocalAESKeyProvider) Name() string { return "local-aes-multi" }

// ActiveVersion 返回当前写入使用的主密钥版本。
func (p *LocalAESKeyProvider) ActiveVersion() string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.active
}

// RotateActive 注册新版本主密钥并切换激活写入版本，同时保留全部历史解密密钥。
func (p *LocalAESKeyProvider) RotateActive(version string, rawKey []byte) error {
	v := strings.TrimSpace(version)
	if v == "" || len(rawKey) < minRawKeyBytes {
		return fmt.Errorf("%w: key version %q must be >= %d bytes", ErrInvalid, version, minRawKeyBytes)
	}
	sum := sha256.Sum256(rawKey)
	p.mu.Lock()
	p.keys[v] = sum
	p.active = v
	p.mu.Unlock()
	return nil
}

// Wrap 使用当前激活版本主密钥与 AAD 对明文执行 AES-256-GCM 封装。
func (p *LocalAESKeyProvider) Wrap(_ context.Context, plaintext, aad []byte) (string, string, error) {
	p.mu.RLock()
	ver := p.active
	key := p.keys[ver]
	p.mu.RUnlock()

	encoded, err := sealAESGCM(key[:], plaintext, aad)
	if err != nil {
		return "", "", err
	}
	return ver, encoded, nil
}

// Unwrap 根据密文记录的版本号查找对应主密钥并校验 AAD 与认证标签。
func (p *LocalAESKeyProvider) Unwrap(_ context.Context, version, ciphertext string, aad []byte) ([]byte, error) {
	p.mu.RLock()
	key, ok := p.keys[strings.TrimSpace(version)]
	p.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("%w: unknown key version %q", ErrKeyUnavailable, version)
	}
	return openAESGCM(key[:], ciphertext, aad)
}

func sealAESGCM(key, plaintext, aad []byte) (string, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	sealed := gcm.Seal(nonce, nonce, plaintext, aad)
	return base64.RawStdEncoding.EncodeToString(sealed), nil
}

func openAESGCM(key []byte, encoded string, aad []byte) ([]byte, error) {
	trimmed := strings.TrimSpace(encoded)
	raw, err := base64.RawStdEncoding.DecodeString(trimmed)
	if err != nil {
		raw, err = base64.RawURLEncoding.DecodeString(trimmed)
		if err != nil {
			return nil, fmt.Errorf("%w: decode ciphertext", ErrKeyUnavailable)
		}
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if len(raw) < gcm.NonceSize() {
		return nil, fmt.Errorf("%w: ciphertext truncated", ErrKeyUnavailable)
	}
	nonce, body := raw[:gcm.NonceSize()], raw[gcm.NonceSize():]
	plaintext, err := gcm.Open(nil, nonce, body, aad)
	if err != nil {
		return nil, fmt.Errorf("%w: authenticate ciphertext", ErrKeyUnavailable)
	}
	return plaintext, nil
}
