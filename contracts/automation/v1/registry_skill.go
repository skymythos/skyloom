package automation

import (
	"crypto/sha1" //nolint:gosec // UUIDv5 按 RFC 9562 规定使用 SHA-1，这里不用于安全目的。
	"encoding/hex"
)

// registrySkillNamespace 是Skill 注册表别名的 UUIDv5 命名空间。值固定，改变它会改变全部别名。
var registrySkillNamespace = [16]byte{0x5c, 0x2e, 0x8b, 0x41, 0x0d, 0x7a, 0x4f, 0x63, 0x9e, 0x15, 0x3b, 0xa2, 0x6c, 0xd0, 0x47, 0x19}

// RegistrySkillAssetID 返回注册表 Skill 在 Marketplace 投影中的稳定 UUID。
func RegistrySkillAssetID(capabilityID string) string {
	return registrySkillUUID("skill-id/" + capabilityID)
}

// RegistrySkillReleaseID 返回指定注册表 Skill 版本在 Marketplace 投影中的稳定 UUID。
func RegistrySkillReleaseID(capabilityID, version string) string {
	return registrySkillUUID("skill-release/" + capabilityID + "@" + version)
}

func registrySkillUUID(key string) string {
	hash := sha1.New() //nolint:gosec // 见导入说明。
	hash.Write(registrySkillNamespace[:])
	hash.Write([]byte("capability-registry/" + key))
	sum := hash.Sum(nil)
	sum[6] = sum[6]&0x0f | 0x50
	sum[8] = sum[8]&0x3f | 0x80
	text := hex.EncodeToString(sum[:16])
	return text[0:8] + "-" + text[8:12] + "-" + text[12:16] + "-" + text[16:20] + "-" + text[20:32]
}
