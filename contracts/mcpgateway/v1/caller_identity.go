package mcpgateway

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	CallerIdentityHeaderPrefix   = "x-fusion-caller-"
	CallerContextHeader          = "X-Fusion-Caller-Context"
	CallerTimestampHeader        = "X-Fusion-Caller-Timestamp"
	CallerSignatureHeader        = "X-Fusion-Caller-Signature"
	CallerSignatureVersionPrefix = "v1="
)

var (
	ErrCallerIdentityMissing = errors.New("caller identity headers missing")
	ErrCallerIdentityInvalid = errors.New("caller identity verification failed")
	ErrCallerIdentityExpired = errors.New("caller identity timestamp outside allowed skew")
)

type VerifiedCallerIdentity struct {
	ActorUserID       string `json:"actorUserId,omitempty"`
	DisplayName       string `json:"displayName,omitempty"`
	Email             string `json:"email,omitempty"`
	WorkspaceID       string `json:"workspaceId,omitempty"`
	EmployeeID        string `json:"employeeId,omitempty"`
	SessionID         string `json:"sessionId,omitempty"`
	CredentialMode    string `json:"credentialMode,omitempty"`
	TriggerMode       string `json:"triggerMode,omitempty"`
	ExternalProvider  string `json:"externalProvider,omitempty"`
	ExternalTenantKey string `json:"externalTenantKey,omitempty"`
	ExternalOpenID    string `json:"externalOpenId,omitempty"`
	ExternalUnionID   string `json:"externalUnionId,omitempty"`
	ExternalChatID    string `json:"externalChatId,omitempty"`
}

func (c VerifiedCallerIdentity) IsEmpty() bool {
	return c == (VerifiedCallerIdentity{})
}

func (c VerifiedCallerIdentity) Equal(other VerifiedCallerIdentity) bool {
	return c == other
}

func (c VerifiedCallerIdentity) Valid() bool {
	if c.IsEmpty() {
		return false
	}
	if !validCallerCredentialMode(c.CredentialMode) {
		return false
	}
	fields := []string{
		c.ActorUserID,
		c.DisplayName,
		c.Email,
		c.WorkspaceID,
		c.EmployeeID,
		c.SessionID,
		c.CredentialMode,
		c.TriggerMode,
		c.ExternalProvider,
		c.ExternalTenantKey,
		c.ExternalOpenID,
		c.ExternalUnionID,
		c.ExternalChatID,
	}
	for _, f := range fields {
		if f == "" {
			continue
		}
		if len(f) > 256 || strings.TrimSpace(f) != f || !utf8.ValidString(f) || strings.IndexFunc(f, unicode.IsControl) >= 0 {
			return false
		}
	}
	return c.ActorUserID != ""
}

func validCallerCredentialMode(mode string) bool {
	switch mode {
	case "", "workspace", "obo", "bot", "personal":
		return true
	default:
		return false
	}
}

func IsReservedCallerIdentityHeader(name string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(name)), CallerIdentityHeaderPrefix)
}

func StripCallerIdentityHeaders(header http.Header) {
	if header == nil {
		return
	}
	for key := range header {
		if IsReservedCallerIdentityHeader(key) {
			delete(header, key)
		}
	}
}

func StripCallerIdentityHeaderMap(headers map[string]string) {
	for key := range headers {
		if IsReservedCallerIdentityHeader(key) {
			delete(headers, key)
		}
	}
}

func SignCallerIdentityHeaders(identity VerifiedCallerIdentity, signingKey []byte, ts time.Time) (map[string]string, error) {
	if !identity.Valid() || len(signingKey) < 32 {
		return nil, ErrCallerIdentityInvalid
	}
	raw, err := json.Marshal(identity)
	if err != nil {
		return nil, ErrCallerIdentityInvalid
	}
	encoded := base64.RawURLEncoding.EncodeToString(raw)
	timestamp := strconv.FormatInt(ts.UTC().Unix(), 10)
	sig := computeCallerSignature(signingKey, timestamp, encoded)
	return map[string]string{
		CallerContextHeader:   encoded,
		CallerTimestampHeader: timestamp,
		CallerSignatureHeader: CallerSignatureVersionPrefix + hex.EncodeToString(sig),
	}, nil
}

func VerifyCallerIdentityHeaders(header http.Header, signingKey []byte, now time.Time, maxSkew time.Duration) (VerifiedCallerIdentity, error) {
	if header == nil || len(signingKey) < 32 {
		return VerifiedCallerIdentity{}, ErrCallerIdentityInvalid
	}
	encoded := strings.TrimSpace(header.Get(CallerContextHeader))
	timestamp := strings.TrimSpace(header.Get(CallerTimestampHeader))
	rawSig := strings.TrimSpace(header.Get(CallerSignatureHeader))
	if encoded == "" || timestamp == "" || rawSig == "" {
		return VerifiedCallerIdentity{}, ErrCallerIdentityMissing
	}
	if err := verifyCallerHMAC(encoded, timestamp, rawSig, signingKey); err != nil {
		return VerifiedCallerIdentity{}, err
	}
	if err := verifyCallerTimestamp(timestamp, now, maxSkew); err != nil {
		return VerifiedCallerIdentity{}, err
	}
	return decodeVerifiedCallerIdentity(encoded)
}

func verifyCallerHMAC(encoded, timestamp, rawSig string, signingKey []byte) error {
	sigHex, ok := strings.CutPrefix(rawSig, CallerSignatureVersionPrefix)
	if !ok || len(sigHex) != 2*sha256.Size {
		return ErrCallerIdentityInvalid
	}
	providedSig, err := hex.DecodeString(sigHex)
	if err != nil {
		return ErrCallerIdentityInvalid
	}
	if !hmac.Equal(providedSig, computeCallerSignature(signingKey, timestamp, encoded)) {
		return ErrCallerIdentityInvalid
	}
	return nil
}

func verifyCallerTimestamp(timestamp string, now time.Time, maxSkew time.Duration) error {
	unixSec, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil {
		return ErrCallerIdentityInvalid
	}
	if maxSkew <= 0 {
		return nil
	}
	delta := now.UTC().Sub(time.Unix(unixSec, 0).UTC())
	if delta < -maxSkew || delta > maxSkew {
		return ErrCallerIdentityExpired
	}
	return nil
}

func decodeVerifiedCallerIdentity(encoded string) (VerifiedCallerIdentity, error) {
	decoded, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return VerifiedCallerIdentity{}, ErrCallerIdentityInvalid
	}
	var identity VerifiedCallerIdentity
	if err := json.Unmarshal(decoded, &identity); err != nil || !identity.Valid() {
		return VerifiedCallerIdentity{}, ErrCallerIdentityInvalid
	}
	return identity, nil
}

func computeCallerSignature(signingKey []byte, timestamp, encoded string) []byte {
	mac := hmac.New(sha256.New, signingKey)
	_, _ = mac.Write([]byte(timestamp))
	_, _ = mac.Write([]byte("."))
	_, _ = mac.Write([]byte(encoded))
	return mac.Sum(nil)
}
