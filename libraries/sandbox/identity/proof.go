package sandboxidentity

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
)

// CSRProof 返回绑定规范身份 URI 与原始 CSR PEM 字节的 HMAC-SHA256 小写十六进制证明。
// 消息严格为 identity.URI().String()+"\n"+string(csrPEM)，不归一化 PEM 字节。
// bootstrapKey 至少为 32 字节，须经可信 SecretLease 注入；证明可公开传输，密钥不能传输。
// 例如相同 key/身份/CSR → 相同证明；更换 CSR 公钥或代际 → 不同证明。
func CSRProof(bootstrapKey []byte, identity Identity, csrPEM []byte) (string, error) {
	sum, err := csrProofSum(bootstrapKey, identity, csrPEM)
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(sum), nil
}

// VerifyCSRProof 验证十六进制证明，使用 hmac.Equal 常量时间比较 MAC 字节。
// 无效身份、短密钥、格式错误、不同 CSR 或身份均返回 false，不接受由证明决定的签发身份。
func VerifyCSRProof(bootstrapKey []byte, identity Identity, csrPEM []byte, proof string) bool {
	if len(proof) != sha256.Size*2 {
		return false
	}
	provided, err := hex.DecodeString(proof)
	if err != nil {
		return false
	}
	expected, err := csrProofSum(bootstrapKey, identity, csrPEM)
	return err == nil && hmac.Equal(provided, expected)
}

func csrProofSum(bootstrapKey []byte, identity Identity, csrPEM []byte) ([]byte, error) {
	if len(bootstrapKey) < sha256.Size {
		return nil, errors.New("bootstrap key must contain at least 32 bytes")
	}
	uri, err := identity.URI()
	if err != nil {
		return nil, err
	}
	mac := hmac.New(sha256.New, bootstrapKey)
	// hash.Hash 的 Write 合同保证不返回错误，且不修改输入。
	_, _ = mac.Write([]byte(uri.String() + "\n"))
	_, _ = mac.Write(csrPEM)
	return mac.Sum(nil), nil
}
