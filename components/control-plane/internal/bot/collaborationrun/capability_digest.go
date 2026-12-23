package collaborationrun

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
	"strings"
)

// DigestCapabilityRefs 计算能力引用的稳定摘要。空列表返回空字符串，调用方保留发布默认摘要。
func DigestCapabilityRefs(refs []CapabilityRef) string {
	if len(refs) == 0 {
		return ""
	}
	cloned := append([]CapabilityRef(nil), refs...)
	sort.Slice(cloned, func(i, j int) bool {
		if cloned[i].Kind != cloned[j].Kind {
			return cloned[i].Kind < cloned[j].Kind
		}
		if cloned[i].Name != cloned[j].Name {
			return cloned[i].Name < cloned[j].Name
		}
		if cloned[i].Version != cloned[j].Version {
			return cloned[i].Version < cloned[j].Version
		}
		if cloned[i].AssetID != cloned[j].AssetID {
			return cloned[i].AssetID < cloned[j].AssetID
		}
		return cloned[i].Digest < cloned[j].Digest
	})
	raw, err := json.Marshal(cloned)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// Profile 的空选择也是固定配置；旧运行快照的空能力摘要仍保持原来的 fallback 语义。
func digestProfileCapabilityRefs(refs []CapabilityRef) string {
	if len(refs) != 0 {
		return DigestCapabilityRefs(refs)
	}
	sum := sha256.Sum256([]byte("[]"))
	return hex.EncodeToString(sum[:])
}

func validateCapabilityRefs(refs []CapabilityRef) error {
	for _, ref := range refs {
		kind, name, version, digest := strings.TrimSpace(ref.Kind), strings.TrimSpace(ref.Name), strings.TrimSpace(ref.Version), strings.TrimSpace(ref.Digest)
		if (kind != "skill" && kind != "mcp") || name == "" || version == "" || version == "latest" || !strings.HasPrefix(digest, "sha256:") || len(digest) != len("sha256:")+64 {
			return ErrInvalid
		}
	}
	return nil
}

// DigestRoleProfile 冻结本人配置身份；连接或发布改变也会产生新摘要。
func DigestRoleProfile(p RoleUseProfile) string {
	fields := []any{p.OwnerUserID, p.OrganizationID, p.WorkspaceID, p.ProjectID, p.AgentID, p.ReleaseID, p.CapabilityDigest, p.ConnectionRef, p.ConnectionRevision, p.ExpectedRevision + 1}
	if p.EmployeeID != "" {
		fields = append(fields, p.EmployeeID)
	}
	raw, _ := json.Marshal(fields)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
func ProfileSnapshotDigest(p RoleUseProfile) string {
	if p.ProfileDigest != "" {
		return p.ProfileDigest
	}
	return p.CapabilityDigest // 升级前存量快照只按旧不可变摘要恢复。
}
