package source

import (
	sourcev1 "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/source/v1"
	"os"
	"path/filepath"
)

// VerifyWorkflowAndConsume 验证Pod专属临时工作区并一次消费Runner启动资格。
// 例如同一Pod内第一次调用得到绑定/workspace inode的证明；第二次调用返回ErrUnproven。
// 来源OwnerID表示Task所属Workspace，并非用户授权；CP仍须独立校验操作人权限。
// Runtime及当前内容必须位于/workspace，由组合根另行核对；本方法不授权其它卷。
func VerifyWorkflowAndConsume(workspace, task string, generation uint64) (*Verified, error) {
	expected := expectedIdentity{owner: workspace, environment: task, nonce: os.Getenv(sourcev1.NonceEnv), pod: os.Getenv(sourcev1.PodUIDEnv), generation: generation, kind: sourcev1.EphemeralWorkflow}
	paths := verifyPaths{provider: filepath.Join(sourcev1.ProviderMount, sourcev1.ProviderDataKey), marker: filepath.Join(sourcev1.MarkerMount, sourcev1.MarkerName), process: sourcev1.ProcessConsumedPath, root: "/workspace"}
	return verifyAndConsume(paths, expected, validateKernelSource)
}
