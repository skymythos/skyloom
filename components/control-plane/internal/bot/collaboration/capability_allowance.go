package collaboration

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
)

// CapabilitySnapshotDigest 是能力引用的稳定摘要，与入库顺序无关。
func CapabilitySnapshotDigest(refs []assetlibrary.ManagedCapabilityReference) string {
	if len(refs) == 0 {
		return ""
	}
	cloned := append([]assetlibrary.ManagedCapabilityReference(nil), refs...)
	// required 属于发布依赖策略，不是实际执行能力身份。Profile 只冻结引用身份。
	for i := range cloned {
		cloned[i].Required = nil
	}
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
