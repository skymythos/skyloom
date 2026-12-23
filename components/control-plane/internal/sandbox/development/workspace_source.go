package developmentenvironment

import (
	"errors"
	"strings"

	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

// bindWorkspaceSource 只回传provider观察到的候选引用；候选并不等于可用编辑证明。
// owner/environment来自当前已授权的创建请求，provider必须再次核查实际PVC注解。
func bindWorkspaceSource(workspace *sandbox.PersistentWorkspace, status sandbox.PersistentWorkspaceStatus) error {
	ref := status.Bootstrap
	if ref == nil {
		return nil
	}
	if ref.OwnerID != workspace.BootstrapOwnerID || ref.EnvironmentID != workspace.BootstrapEnvironmentID || ref.Identity != status.Identity {
		return errors.New("workspace source owner does not match allocated storage")
	}
	if len(ref.Nonce) != 64 || strings.Trim(ref.Nonce, "0123456789abcdef") != "" {
		return errors.New("workspace source nonce is invalid")
	}
	workspace.BootstrapNonce = ref.Nonce
	return nil
}
