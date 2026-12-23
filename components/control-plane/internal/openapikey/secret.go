package openapikey

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/base64"
	"strings"
)

// ParsedToken 描述从外部 Authorization Bearer 头解析出的未验签凭据部件。
type ParsedToken struct {
	Scheme     HashScheme
	ID         string
	SecretPart string
	FullToken  string
	LookupHash []byte
}

// GenerateKeyID 生成 12 位小写 base32 密钥公开标识。
func GenerateKeyID() (string, error) {
	idBytes := make([]byte, 8)
	if _, err := rand.Read(idBytes); err != nil {
		return "", err
	}
	idBytes[7] &= 0xf0
	return strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(idBytes))[:12], nil
}

// GenerateSecretMaterial 为指定密钥 ID 生成 32 字节密码学随机秘密、完整 fok_ 明文、展示前缀与 SHA-256 摘要。
func GenerateSecretMaterial(keyID string) (token string, displayPrefix string, secretHash []byte, err error) {
	secretBytes := make([]byte, 32)
	if _, err = rand.Read(secretBytes); err != nil {
		return "", "", nil, err
	}
	secret := base64.RawURLEncoding.EncodeToString(secretBytes)
	token = "fok_" + keyID + "_" + secret
	displayPrefix = "fok_" + keyID + "_..."
	sum := sha256.Sum256([]byte(token))
	return token, displayPrefix, sum[:], nil
}

// ParseBearer 解析 Bearer 凭据并识别 fok_、fsk_ 与存量 ksk_ 三种格式。
func ParseBearer(raw string) (ParsedToken, bool) {
	trimmed := strings.TrimSpace(raw)
	switch {
	case strings.HasPrefix(trimmed, "fok_"):
		return parseIDPrefixedToken(trimmed, "fok_", HashSchemeFokV1, true)
	case strings.HasPrefix(trimmed, "fsk_"):
		return parseIDPrefixedToken(trimmed, "fsk_", HashSchemeLegacyFsk, false)
	case strings.HasPrefix(trimmed, "ksk_"):
		secret := strings.TrimPrefix(trimmed, "ksk_")
		decoded, err := base64.RawURLEncoding.DecodeString(secret)
		if err != nil || len(decoded) != 32 {
			return ParsedToken{}, false
		}
		sum := sha256.Sum256([]byte(trimmed))
		return ParsedToken{Scheme: HashSchemeLegacyKsk, FullToken: trimmed, LookupHash: sum[:]}, true
	default:
		return ParsedToken{}, false
	}
}

func parseIDPrefixedToken(trimmed, prefix string, scheme HashScheme, allowMigratedID bool) (ParsedToken, bool) {
	body := strings.TrimPrefix(trimmed, prefix)
	sep := strings.IndexByte(body, '_')
	if sep <= 0 {
		return ParsedToken{}, false
	}
	id, secret := body[:sep], body[sep+1:]
	if !validKeyID(id, allowMigratedID) {
		return ParsedToken{}, false
	}
	decoded, err := base64.RawURLEncoding.DecodeString(secret)
	if err != nil || len(decoded) != 32 {
		return ParsedToken{}, false
	}
	return ParsedToken{
		Scheme:     scheme,
		ID:         id,
		SecretPart: secret,
		FullToken:  trimmed,
	}, true
}

func validKeyID(id string, allowMigrated bool) bool {
	if !allowMigrated {
		return validFokID(id)
	}
	return validMigratedID(id)
}

func validFokID(id string) bool {
	if len(id) != 12 {
		return false
	}
	for _, ch := range id {
		if !strings.ContainsRune("abcdefghijklmnopqrstuvwxyz234567", ch) {
			return false
		}
	}
	return true
}

func validMigratedID(id string) bool {
	if len(id) < 8 || len(id) > 64 {
		return false
	}
	for _, ch := range id {
		if (ch < 'a' || ch > 'z') && (ch < '0' || ch > '9') && ch != '-' {
			return false
		}
	}
	return true
}

// VerifyHash 根据数据库记录的 hash_scheme 使用常量时间比较验证明文凭据。
func VerifyHash(expectedScheme HashScheme, expectedHash []byte, parsed ParsedToken) bool {
	if expectedScheme != parsed.Scheme || len(expectedHash) == 0 {
		return false
	}
	var actual [32]byte
	switch expectedScheme {
	case HashSchemeFokV1, HashSchemeLegacyKsk:
		actual = sha256.Sum256([]byte(parsed.FullToken))
	case HashSchemeLegacyFsk:
		actual = sha256.Sum256([]byte(parsed.SecretPart))
	default:
		return false
	}
	return subtle.ConstantTimeCompare(actual[:], expectedHash) == 1
}
