package application

import (
	"errors"
	"path"
	"strings"
)

// workspaceSourceLocalConfiguration 只信任运维显式审核的 local-path provisioner 和存储根。
// 配置不接受任意 hostPath；provider 仍须核对新 PVC 专属路径、节点及首次 init。
func workspaceSourceLocalConfiguration(lookup func(string) (string, bool)) ([]string, string, error) {
	raw, _ := lookup("FUSION_WORKSPACE_SOURCE_LOCAL_PROVISIONERS")
	provisioners, err := sourceConfigurationList(raw, func(value string) bool { return value == "rancher.io/local-path" })
	if err != nil {
		return nil, "", errors.New("unsupported workspace source local provisioner")
	}
	root, _ := lookup("FUSION_WORKSPACE_SOURCE_LOCAL_STORAGE_ROOT")
	if len(provisioners) == 0 && root == "" {
		return nil, "", nil
	}
	if len(provisioners) == 0 || !path.IsAbs(root) || path.Clean(root) != root || root == "/" || strings.ContainsAny(root, "\x00\r\n") {
		return nil, "", errors.New("workspace source local provisioner requires a canonical trusted storage root")
	}
	return provisioners, root, nil
}
