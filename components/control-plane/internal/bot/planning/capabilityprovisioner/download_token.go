package capabilityprovisioner

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"sort"
	"time"
)

type downloadToken struct {
	TaskID    string   `json:"taskId"`
	Digests   []string `json:"digests"`
	ExpiresAt int64    `json:"expiresAt"`
}

func (p *Provisioner) signDownloadToken(taskID string, digests []string) (string, time.Time, error) {
	expiresAt := p.now().UTC().Add(p.tokenTTL)
	token, err := SignDownloadToken(p.tokenKey, taskID, digests, expiresAt)
	return token, expiresAt, err
}

// SignDownloadToken 签发 /internal/capabilities/<digest> 的下载令牌。令牌只允许下载 digests
// 中的包，在 expiresAt 之后失效。key 必须与下载入口的 Provisioner 使用同一个令牌密钥。
// 编排 Run 的包下载也使用它，taskID 是 Run ID。
func SignDownloadToken(key []byte, taskID string, digests []string, expiresAt time.Time) (string, error) {
	if len(key) < 32 || taskID == "" || len(digests) == 0 {
		return "", ErrInvalidConfig
	}
	allowed := append([]string(nil), digests...)
	sort.Strings(allowed)
	// 结构只含字符串和整数，编码不会失败。
	payload, _ := json.Marshal(downloadToken{TaskID: taskID, Digests: allowed, ExpiresAt: expiresAt.Unix()})
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write(payload)
	return base64.RawURLEncoding.EncodeToString(payload) + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}
