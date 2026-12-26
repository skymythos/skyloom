package egressauth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"strings"
)

func DeriveProxyPassword(serviceToken, sandboxID string) string {
	tok := strings.TrimSpace(serviceToken)
	sb := strings.TrimSpace(sandboxID)
	if tok == "" || sb == "" {
		return ""
	}
	mac := hmac.New(sha256.New, []byte(tok))
	_, _ = mac.Write([]byte("fusion-egress-proxy-auth:v1:" + sb))
	return hex.EncodeToString(mac.Sum(nil))
}

func VerifyProxyAuth(serviceToken, headerValue string) (string, bool) {
	tok := strings.TrimSpace(serviceToken)
	if tok == "" {
		return "", false
	}
	scheme, encoded, ok := strings.Cut(strings.TrimSpace(headerValue), " ")
	if !ok || !strings.EqualFold(scheme, "Basic") {
		return "", false
	}
	decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encoded))
	if err != nil {
		return "", false
	}
	sandboxID, pass, ok := strings.Cut(string(decoded), ":")
	if !ok || strings.TrimSpace(sandboxID) == "" {
		return "", false
	}
	want := DeriveProxyPassword(tok, sandboxID)
	if want == "" || !hmac.Equal([]byte(pass), []byte(want)) {
		return "", false
	}
	return strings.TrimSpace(sandboxID), true
}
