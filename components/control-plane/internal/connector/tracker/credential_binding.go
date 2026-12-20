package trackerconnector

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strings"
)

// boundCredentialPrefix 标记密文由本包 write 时的绑定格式写入；前缀之后是
// 定义指纹，读取时可先做 O(1) 判断，再决定是否需要解密。
const boundCredentialPrefix = "bound-v1."

// connectorBinding 为一次凭据绑定生成稳定的 SHA-256 指纹，覆盖用户、
// connector、provider 与站点地址。任何一项变化都会产生新指纹，使旧密文
// 既无法通过解密（AAD 不同），也能被 StatusCurrent 识别为需要重新授权。
//
// 输入：userID="user-a"，connector={ID:"linear", Provider:"linear",
// BaseURL:"https://linear.app", APIBaseURL:"https://api.linear.app/graphql"}。
// 输出：64 位小写 hex 指纹；相同输入稳定复现。
// 边界：指纹不含秘密，可安全写入密文前缀；它只用于完整性/一致性判断，
// 不代替 KeyProvider 的密钥隔离。
func connectorBinding(userID string, connector Connector) string {
	value := strings.Join([]string{
		userID,
		connector.ID,
		string(connector.Provider),
		strings.TrimRight(connector.BaseURL, "/"),
		strings.TrimRight(connector.APIBaseURL, "/"),
	}, "\x00")
	digest := sha256.Sum256([]byte(value))
	return hex.EncodeToString(digest[:])
}

// bindingMatches 判断密文是否由当前用户与 connector 定义写入；仅比较前缀，
// 不做解密，因此损坏或旧格式密文会返回 false 并触发重新授权提示。
func bindingMatches(userID string, connector Connector, ciphertext string) bool {
	return strings.HasPrefix(ciphertext, boundCredentialPrefix+connectorBinding(userID, connector)+".")
}

// credentialAAD 生成顶层 AAD：绑定 (userID, connectorID, revision)。revision
// 参与 AAD，使同一用户/connector 的旧 revision 密文不能在轮换后被复用。
func credentialAAD(userID, connectorID string, revision uint64) []byte {
	return []byte(fmt.Sprintf("%s\x00%s\x00%d", userID, connectorID, revision))
}

// boundAAD 在顶层 AAD 后追加定义指纹，防止密文被搬到另一份 connector 定义
// 下解密（即使 userID/connectorID/revision 完全相同）。
func boundAAD(aad []byte, binding string) []byte {
	value := make([]byte, 0, len(aad)+1+len(binding))
	value = append(value, aad...)
	value = append(value, 0)
	return append(value, binding...)
}

// encryptBound 用随机 DEK 加密 token：ciphertext 为 AES-256-GCM 密文，
// DEK 由 KeyProvider 以同一 AAD 包裹，输出带 "bound-v<N>.<binding>." 前缀。
// 输入：已校验的非空 token 与 revision（写入后的 revision）。
// 输出：密文、包裹后的 DEK；失败时均返回空串且不产生持久化副作用。
func (r *Registry) encryptBound(ctx context.Context, connector Connector, userID, secret string, revision uint64) (string, string, error) {
	if r.keys == nil {
		return "", "", ErrSecretUnavailable
	}
	binding := connectorBinding(userID, connector)
	aad := boundAAD(credentialAAD(userID, connector.ID, revision), binding)
	dek := make([]byte, 32)
	defer clear(dek)
	if _, err := rand.Read(dek); err != nil {
		return "", "", err
	}
	ciphertext, err := seal(dek, []byte(secret), aad)
	if err != nil {
		return "", "", err
	}
	wrapped, err := r.keys.Wrap(ctx, dek, aad)
	if err != nil {
		return "", "", err
	}
	return boundCredentialPrefix + binding + "." + ciphertext, wrapped, nil
}

// decryptBound 校验密文前缀与 AAD 后还原 token。所有失败路径统一返回
// ErrSecretUnavailable，不区分“定义变化”“密钥不匹配”“密文损坏”，避免把
// 内部加密细节泄露给调用方；需要展示原因时调用方应结合 StatusCurrent 判断。
//
// 输入：credential 为持久化的最新密文与 revision；userID/connector 必须与
// 写入时一致。输出：明文 token；任一绑定不一致或解密失败都返回
// ErrSecretUnavailable，且不修改任何状态。
func (r *Registry) decryptBound(ctx context.Context, connector Connector, userID string, revision uint64, ciphertext, wrapped, keyVersion string) (string, error) {
	if r.keys == nil {
		return "", ErrSecretUnavailable
	}
	binding := connectorBinding(userID, connector)
	if !bindingMatches(userID, connector, ciphertext) {
		return "", ErrSecretUnavailable
	}
	aad := boundAAD(credentialAAD(userID, connector.ID, revision), binding)
	dek, err := r.keys.Unwrap(ctx, keyVersion, wrapped, aad)
	if err != nil {
		return "", ErrSecretUnavailable
	}
	defer clear(dek)
	plaintext, err := open(dek, strings.TrimPrefix(ciphertext, boundCredentialPrefix+binding+"."), aad)
	if err != nil {
		return "", ErrSecretUnavailable
	}
	defer clear(plaintext)
	return string(plaintext), nil
}

// seal 用 AES-256-GCM 加密明文，nonce 随机生成并前置；输出 RawStdEncoding
// （无 padding）便于数据库 text 列存储。
func seal(key, plaintext, aad []byte) (string, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err = rand.Read(nonce); err != nil {
		return "", err
	}
	return base64.RawStdEncoding.EncodeToString(aead.Seal(nonce, nonce, plaintext, aad)), nil
}

// open 解密 seal 的输出；AAD 不匹配或密文被截断时返回错误，调用方统一映射
// 为 ErrSecretUnavailable。
func open(key []byte, encoded string, aad []byte) ([]byte, error) {
	sealed, err := base64.RawStdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil || len(sealed) < aead.NonceSize() {
		return nil, ErrInvalid
	}
	return aead.Open(nil, sealed[:aead.NonceSize()], sealed[aead.NonceSize():], aad)
}
