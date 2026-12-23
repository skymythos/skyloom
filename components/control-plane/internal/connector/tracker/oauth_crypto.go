package trackerconnector

import (
	"context"
	"crypto/rand"
	"fmt"
)

// 本文件是 tracker 域内 OAuth 秘密的统一加密入口：client secret、PKCE verifier 与
// token 集合都走随机 DEK + AES-256-GCM，DEK 由 KeyProvider 包裹；AAD 由各调用点
// 绑定其记录身份，密文被搬到其它 connector/user/revision 下会解密失败。

// wrapOAuthSecret 加密一段明文并返回 (ciphertext, wrappedDEK, keyVersion)。
// 输入：非空明文与已绑定的 AAD；KeyProvider 缺失时返回 ErrUnavailable。
// 输出：ciphertext 为 nonce 前置的 AES-GCM 密文（RawStdEncoding），wrapped 为
// KeyProvider 包裹的 DEK。失败时不产生任何持久化副作用。
func (r *Registry) wrapOAuthSecret(ctx context.Context, plaintext string, aad []byte) (string, string, string, error) {
	if r.keys == nil {
		return "", "", "", ErrUnavailable
	}
	dek := make([]byte, 32)
	defer clear(dek)
	if _, err := rand.Read(dek); err != nil {
		return "", "", "", err
	}
	ciphertext, err := seal(dek, []byte(plaintext), aad)
	if err != nil {
		return "", "", "", err
	}
	wrapped, err := r.keys.Wrap(ctx, dek, aad)
	if err != nil {
		return "", "", "", err
	}
	return ciphertext, wrapped, r.keys.Version(), nil
}

// unwrapOAuthSecret 解密密文。所有失败路径统一返回 ErrUnavailable：AAD 不匹配、
// 密钥缺失、密文损坏都表示“部署级配置不可用”，不向调用方区分内部细节。
func (r *Registry) unwrapOAuthSecret(ctx context.Context, ciphertext, wrapped, keyVersion string, aad []byte) (string, error) {
	if r.keys == nil {
		return "", ErrUnavailable
	}
	dek, err := r.keys.Unwrap(ctx, keyVersion, wrapped, aad)
	if err != nil {
		return "", ErrUnavailable
	}
	defer clear(dek)
	plaintext, err := open(dek, ciphertext, aad)
	if err != nil {
		return "", ErrUnavailable
	}
	defer clear(plaintext)
	return string(plaintext), nil
}

// oauthConfigAAD 绑定部署级 OAuth app 配置到 connector；配置不能跨 connector 复用。
func oauthConfigAAD(connectorID string) []byte {
	return []byte("tracker-oauth-config\x00" + connectorID)
}

// oauthTransactionAAD 绑定一次授权事务到 state 哈希、connector 与发起用户，
// 防止 PKCE verifier 被搬到另一笔事务。
func oauthTransactionAAD(stateHash, connectorID, userID string) []byte {
	return []byte("tracker-oauth-state\x00" + stateHash + "\x00" + connectorID + "\x00" + userID)
}

// oauthGrantAAD 绑定授权到 (userID, connectorID, revision)；轮换后旧 revision 的
// token 密文不能再解密。
func oauthGrantAAD(userID, connectorID string, revision uint64) []byte {
	return []byte(fmt.Sprintf("tracker-oauth-grant\x00%s\x00%s\x00%d", userID, connectorID, revision))
}
