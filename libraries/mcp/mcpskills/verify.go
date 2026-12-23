package mcpskills

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"strings"
)

// ComputeSHA256Hex 计算字节内容的标准小写十六进制 SHA-256 摘要。
func ComputeSHA256Hex(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}

// VerifyContentDigest 核验资源体积上限与 SHA-256 摘要一致性，防止远端内容篡改。
func VerifyContentDigest(manifestSHA256 string, content []byte) error {
	if len(content) > MaxResourceBytes {
		return fmt.Errorf("%w: %d > %d", ErrResourceTooLarge, len(content), MaxResourceBytes)
	}
	expected := normalizeSHA256(manifestSHA256)
	if expected == "" {
		return fmt.Errorf("%w: invalid expected SHA-256", ErrDigestMismatch)
	}
	actual := ComputeSHA256Hex(content)
	if subtle.ConstantTimeCompare([]byte(expected), []byte(actual)) != 1 {
		return fmt.Errorf("%w: expected %s got %s", ErrDigestMismatch, expected, actual)
	}
	return nil
}

// ValidateManifest 校验 Skill 清单名称、资源数量上限、URI 归属与摘要格式。
func ValidateManifest(m SkillManifest) error {
	if !isSafeSegment(m.Name) {
		return fmt.Errorf("%w: invalid skill name %q", ErrInvalidManifest, m.Name)
	}
	if len(m.Resources) == 0 || len(m.Resources) > MaxSkillFiles {
		return fmt.Errorf("%w: resource count %d out of range [1,%d]", ErrInvalidManifest, len(m.Resources), MaxSkillFiles)
	}
	for _, r := range m.Resources {
		if err := validateResourceDescriptor(m.Name, r); err != nil {
			return err
		}
	}
	return nil
}

func validateResourceDescriptor(skillName string, r ResourceDescriptor) error {
	parsed, err := ParseSkillURI(r.URI)
	if err != nil {
		return err
	}
	if parsed.SkillName != skillName {
		return fmt.Errorf("%w: resource %q does not belong to skill %q", ErrInvalidManifest, r.URI, skillName)
	}
	if r.Size < 0 || r.Size > MaxResourceBytes {
		return fmt.Errorf("%w: resource %q size %d invalid", ErrResourceTooLarge, r.URI, r.Size)
	}
	if normalizeSHA256(r.SHA256) == "" {
		return fmt.Errorf("%w: resource %q missing valid sha256", ErrInvalidManifest, r.URI)
	}
	return nil
}

func normalizeSHA256(raw string) string {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	trimmed = strings.TrimPrefix(trimmed, "sha256:")
	if len(trimmed) != sha256.Size*2 {
		return ""
	}
	if _, err := hex.DecodeString(trimmed); err != nil {
		return ""
	}
	return trimmed
}
