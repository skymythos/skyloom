package llmproxy

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
)

const TokenPrefix = "fms_"

var ErrInvalidToken = errors.New("invalid dynamic llm proxy token")

type Claims struct {
	V           int    `json:"v"`
	Kind        string `json:"k"`
	UserID      string `json:"u,omitempty"`
	WorkspaceID string `json:"w,omitempty"`
	TaskID      string `json:"t,omitempty"`
	SandboxID   string `json:"s"`
	CLI         string `json:"c,omitempty"`
	GatewayID   string `json:"g,omitempty"`
	Model       string `json:"m,omitempty"`
	Protocol    string `json:"p,omitempty"`
	Generation  int    `json:"gen,omitempty"`
}

func Sign(key []byte, claims Claims) (string, error) {
	if len(key) < 32 {
		return "", errors.New("dynamic llm proxy token key must be at least 32 bytes")
	}
	if claims.V == 0 {
		claims.V = 1
	}
	if strings.TrimSpace(claims.Kind) == "" || strings.TrimSpace(claims.SandboxID) == "" {
		return "", ErrInvalidToken
	}
	raw, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	payload := base64.RawURLEncoding.EncodeToString(raw)
	sig := computeMAC(key, payload)
	return TokenPrefix + payload + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

func Verify(key []byte, token string) (Claims, error) {
	payload, sigEnc, ok := splitSignedToken(key, token)
	if !ok {
		return Claims{}, ErrInvalidToken
	}
	sig, err := base64.RawURLEncoding.DecodeString(sigEnc)
	if err != nil || !hmac.Equal(sig, computeMAC(key, payload)) {
		return Claims{}, ErrInvalidToken
	}
	return decodeClaims(payload)
}

func splitSignedToken(key []byte, token string) (string, string, bool) {
	if len(key) < 32 || !strings.HasPrefix(token, TokenPrefix) {
		return "", "", false
	}
	payload, sigEnc, ok := strings.Cut(strings.TrimPrefix(token, TokenPrefix), ".")
	if !ok || payload == "" || sigEnc == "" {
		return "", "", false
	}
	return payload, sigEnc, true
}

func decodeClaims(payload string) (Claims, error) {
	raw, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return Claims{}, ErrInvalidToken
	}
	var claims Claims
	if err := json.Unmarshal(raw, &claims); err != nil {
		return Claims{}, ErrInvalidToken
	}
	if claims.V != 1 || strings.TrimSpace(claims.Kind) == "" || strings.TrimSpace(claims.SandboxID) == "" {
		return Claims{}, ErrInvalidToken
	}
	return claims, nil
}

func computeMAC(key []byte, payload string) []byte {
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte("fusion-dynamic-llm-proxy:v1:" + payload))
	return mac.Sum(nil)
}

func ProxyBaseURL(origin, token string) string {
	return strings.TrimRight(strings.TrimSpace(origin), "/") + "/internal/managed-llm/" + strings.TrimSpace(token)
}
