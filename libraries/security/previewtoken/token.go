// Package previewtoken 提供跨控制面与入网网关共享的无状态沙箱预览票据签发、校验与源站隔离原语。
package previewtoken

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"
)

const (
	// EnvdReservedPort 是 E2B 沙箱内部控制进程端口，严禁通过任何预览入口访问。
	EnvdReservedPort = 49983
	// CookieName 是独立预览域上的无状态预览授权 Cookie 名称。
	CookieName = "fusion_sandbox_preview"
	// TicketQueryParam 是 Console 跳转至独立预览域换取 HttpOnly Cookie 的一次性查询参数名。
	TicketQueryParam = "__fusion_preview_ticket"
	minSigningKeyLen = 32
)

var (
	// ErrReservedPortBlocked 表示请求尝试通过预览入网访问受保护控制端口（如 envd:49983）。
	ErrReservedPortBlocked = errors.New("previewtoken: sandbox control port is forbidden")
	// ErrSameOriginForbidden 表示预览主机名与 Console 主机名同源，违反跨站隔离约束。
	ErrSameOriginForbidden = errors.New("previewtoken: preview origin must be isolated from console host")
	// ErrInvalidToken 表示无状态预览票据签名无效、过期或与目标沙箱/端口不匹配。
	ErrInvalidToken = errors.New("previewtoken: invalid or expired preview token")
)

// NormalizeHostname 规范化主机名（去端口、转小写、去尾部点号）。
func NormalizeHostname(raw string) string {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	if host, _, err := net.SplitHostPort(trimmed); err == nil {
		trimmed = host
	}
	return strings.TrimSuffix(trimmed, ".")
}

// CheckTarget 校验目标端口非 envd:49983 且预览主机名与 Console 主机名严格分离。
func CheckTarget(consoleHost, previewHost string, targetPort int) error {
	if targetPort <= 0 || targetPort > 65535 || targetPort == EnvdReservedPort {
		return fmt.Errorf("%w: port %d", ErrReservedPortBlocked, targetPort)
	}
	cHost := NormalizeHostname(consoleHost)
	pHost := NormalizeHostname(previewHost)
	if cHost == "" || pHost == "" || pHost == cHost {
		return fmt.Errorf("%w: %s", ErrSameOriginForbidden, previewHost)
	}
	return nil
}

// Sign 签发绑定到特定 (sandboxID, targetPort) 的短期无状态 HMAC 预览令牌。
func Sign(signingKey []byte, sandboxID string, targetPort int, expiresAt time.Time) (string, error) {
	sbID := strings.TrimSpace(sandboxID)
	if len(signingKey) < minSigningKeyLen || sbID == "" || targetPort <= 0 || targetPort > 65535 || targetPort == EnvdReservedPort {
		return "", ErrInvalidToken
	}
	body := fmt.Sprintf("%s|%d|%d", sbID, targetPort, expiresAt.UTC().Unix())
	payload := base64.RawURLEncoding.EncodeToString([]byte(body))
	return payload + "." + signPayload(signingKey, payload), nil
}

// Verify 校验无状态预览令牌签名、有效期与目标 (sandboxID, targetPort) 绑定关系。
func Verify(signingKey []byte, token, expectedSandboxID string, expectedPort int, now time.Time) error {
	if len(signingKey) < minSigningKeyLen {
		return ErrInvalidToken
	}
	payload, sig, ok := strings.Cut(strings.TrimSpace(token), ".")
	if !ok || payload == "" || !hmac.Equal([]byte(sig), []byte(signPayload(signingKey, payload))) {
		return ErrInvalidToken
	}
	sbID, port, exp, err := decodeClaims(payload)
	if err != nil {
		return ErrInvalidToken
	}
	if sbID != strings.TrimSpace(expectedSandboxID) || port != expectedPort || port == EnvdReservedPort {
		return ErrInvalidToken
	}
	if now.UTC().Unix() > exp {
		return ErrInvalidToken
	}
	return nil
}

func decodeClaims(payload string) (string, int, int64, error) {
	raw, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return "", 0, 0, err
	}
	parts := strings.Split(string(raw), "|")
	if len(parts) != 3 {
		return "", 0, 0, ErrInvalidToken
	}
	port, err := strconv.Atoi(parts[1])
	if err != nil {
		return "", 0, 0, err
	}
	exp, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil {
		return "", 0, 0, err
	}
	return parts[0], port, exp, nil
}

func signPayload(signingKey []byte, payload string) string {
	mac := hmac.New(sha256.New, signingKey)
	_, _ = mac.Write([]byte("preview-token:v1:" + payload))
	return hex.EncodeToString(mac.Sum(nil))
}

func DeriveResolverToken(key string) string {
	trimmed := strings.TrimSpace(key)
	if len(trimmed) < minSigningKeyLen {
		return ""
	}
	mac := hmac.New(sha256.New, []byte(trimmed))
	_, _ = mac.Write([]byte("fusion-preview-resolve-bearer:v1"))
	return hex.EncodeToString(mac.Sum(nil))
}
