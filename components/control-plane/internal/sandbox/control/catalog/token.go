package sandboxcatalog

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"strings"
)

func sealConnectionToken(key []byte, instanceID, token string) (string, error) {
	if len(key) == 0 || strings.TrimSpace(token) == "" || strings.TrimSpace(instanceID) == "" {
		return "", ErrInvalid
	}
	block, err := aes.NewCipher(tokenKey(key))
	if err != nil {
		return "", ErrInvalid
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return "", ErrInvalid
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err = rand.Read(nonce); err != nil {
		return "", err
	}
	sealed := aead.Seal(nonce, nonce, []byte(token), []byte("sandbox-connection-token\x00"+instanceID))
	return base64.RawStdEncoding.EncodeToString(sealed), nil
}

func openConnectionToken(key []byte, instanceID, encoded string) (string, error) {
	if len(key) == 0 || strings.TrimSpace(encoded) == "" {
		return "", ErrInvalid
	}
	sealed, err := base64.RawStdEncoding.DecodeString(encoded)
	if err != nil {
		return "", ErrInvalid
	}
	block, err := aes.NewCipher(tokenKey(key))
	if err != nil {
		return "", ErrInvalid
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return "", ErrInvalid
	}
	if len(sealed) < aead.NonceSize() {
		return "", ErrInvalid
	}
	nonce, ciphertext := sealed[:aead.NonceSize()], sealed[aead.NonceSize():]
	plain, err := aead.Open(nil, nonce, ciphertext, []byte("sandbox-connection-token\x00"+instanceID))
	if err != nil {
		return "", ErrInvalid
	}
	return string(plain), nil
}

func tokenKey(key []byte) []byte {
	sum := sha256.Sum256(key)
	return sum[:]
}

const (
	// PersistentWorkspaceProviderID 是已实现持久停止与恢复的内建 Agent Sandbox 定义。
	PersistentWorkspaceProviderID = "fusion-agent-sandbox"
	// PersistentWorkspaceEndpoint 是该适配器的进程内地址。其他 builtin:// 字符串没有这条实现。
	PersistentWorkspaceEndpoint = "builtin://agent-sandbox"
)

func builtinEndpoint(endpoint string) bool {
	return strings.HasPrefix(strings.TrimSpace(endpoint), "builtin://")
}

// supportsPersistentWorkspace 只承认已经实现 PersistentWorkspaceProvider 的内建适配器。
// 管理员把外部实例的 endpoint 改成任意 builtin:// 不能获得这个能力。
func supportsPersistentWorkspace(providerID, endpoint string) bool {
	return strings.TrimSpace(providerID) == PersistentWorkspaceProviderID && strings.TrimSpace(endpoint) == PersistentWorkspaceEndpoint
}
