package agentsandbox

import (
	"path"
	"slices"
	"strings"
	"unicode"
)

const sourceNASDriver = "nasplugin.csi.alibabacloud.com"

// sourceNASRetainFresh 仅接受阿里云 NAS 首次动态供应的独立子目录。
// Retain 本身不能证明空卷；由 PVC UID 派生的 handle、规范直接子目录和供应时间
// 共同排除旧目录或共享根，再由调用方检查 namespace 内 claim 的唯一消费者。
// 例如 UID=abc、server=nas.example:/fusion、handle=nas-abc、path=/fusion/nas-abc 可通过；
// /fusion 共享根、/fusion/../old、旧 PV 或快照来源均拒绝，不修改原 Delete 卷合同。
func sourceNASRetainFresh(claim sourceClaim, volume sourcePV, class sourceStorageClass) bool {
	if !sourceNASRetainSupported(volume, class) || !sourceClaimFilesystem(claim) || !sourceNASUID(claim.Metadata.UID) {
		return false
	}
	attributes := volume.Spec.CSI.VolumeAttributes
	host, root, ok := sourceNASRoot(class.Parameters["server"])
	if !ok || attributes["server"] != host {
		return false
	}
	handle := "nas-" + claim.Metadata.UID
	expected := root + "/" + handle
	return volume.Spec.CSI.VolumeHandle == handle && attributes["path"] == expected &&
		path.Clean(expected) == expected && sourceVolumeProvisionedFresh(claim, volume, class)
}

func sourceNASRetainSupported(volume sourcePV, class sourceStorageClass) bool {
	return volume.Spec.CSI.Driver == sourceNASDriver && class.Provisioner == sourceNASDriver &&
		volume.Spec.PersistentVolumeReclaimPolicy == "Retain" && class.ReclaimPolicy == "Retain" &&
		class.VolumeBindingMode == "Immediate" && volume.Spec.VolumeMode == "Filesystem" &&
		slices.Equal(volume.Spec.AccessModes, []string{"ReadWriteOnce"}) && volume.Spec.CSI.FSType == "nas" &&
		class.Parameters["volumeAs"] == "subpath" && volume.Spec.CSI.VolumeAttributes["volumeAs"] == "subpath"
}

func sourceNASRoot(server string) (string, string, bool) {
	host, root, ok := strings.Cut(server, ":")
	if !ok || !sourceNASHost(host) {
		return "", "", false
	}
	if !path.IsAbs(root) || root == "/" || path.Clean(root) != root ||
		strings.Contains(root, "\\") || strings.ContainsFunc(root, unicode.IsControl) {
		return "", "", false
	}
	return host, root, true
}

func sourceNASHost(host string) bool {
	return host != "" && !strings.ContainsAny(host, "/\\,:") && !strings.ContainsFunc(host, sourceNASUnsafeRune)
}

func sourceNASUID(uid string) bool {
	return uid != "" && !strings.ContainsAny(uid, "/\\,:") && !strings.ContainsFunc(uid, sourceNASUnsafeRune)
}

func sourceNASUnsafeRune(value rune) bool {
	return unicode.IsSpace(value) || unicode.IsControl(value)
}
