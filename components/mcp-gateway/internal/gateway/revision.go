package gateway

import "strings"

func validateCredentialRevisions(revisions map[string]uint64) error {
	if len(revisions) > 256 {
		return ErrInvalid
	}
	for key, revision := range revisions {
		if key == "" || len(key) > 256 || strings.ContainsAny(key, "\x00\r\n") || revision == 0 {
			return ErrInvalid
		}
	}
	return nil
}

// credentialsCurrent 在绑定 CAS 中检查向量，慢请求不能覆盖更高版本的个人密钥。
// 相同键缺失也拒绝；删除授权材料不能通过旧快照重新创建。
func credentialsCurrent(previous, next map[string]uint64) bool {
	for key, revision := range previous {
		if next[key] < revision {
			return false
		}
	}
	return true
}
