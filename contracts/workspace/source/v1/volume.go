package workspacesourcev1

import "strings"

// Valid 校验互斥来源合同；无 kind 的旧 CSI 合同仍有效，未知与混合类型拒绝。
func (v *Volume) Valid() bool {
	if v == nil || !nonempty(v.PVName, v.PVUID, v.StorageClassName, v.StorageClassUID) {
		return false
	}
	switch v.Kind {
	case "", "csi":
		return v.Local == nil && nonempty(v.CSIDriver) && validDigest(v.VolumeHandleDigest)
	case "local":
		return v.Local != nil && v.CSIDriver == "" && v.VolumeHandleDigest == "" && v.Local.valid()
	default:
		return false
	}
}

func (v LocalVolume) valid() bool {
	return v.Provisioner == "rancher.io/local-path" && nonempty(v.NodeName, v.NodeUID) && validDigest(v.LocalPathDigest)
}

func nonempty(values ...string) bool {
	for _, value := range values {
		if strings.TrimSpace(value) == "" {
			return false
		}
	}
	return true
}

func validDigest(value string) bool {
	return len(value) == 64 && strings.Trim(value, "0123456789abcdef") == ""
}
