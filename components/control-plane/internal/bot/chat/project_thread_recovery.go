package workspaceagent

import (
	"errors"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
)

var errProjectThreadManagedDispatch = errors.New("managed Thread requires project dispatch")

// 只有重新核验项目作用域并进入真实业务命令后的拒绝才附加固定恢复类别。
// 保留内部原因链供业务层判断；RuntimeTool 出站前只保留受信类别，不透传原始错误。
func projectThreadRecovery(err error) error {
	switch {
	case errors.Is(err, errProjectThreadManagedDispatch):
		return errors.Join(err, agentruntime.ErrRuntimeToolManagedWorkRequiresDispatch)
	case errors.Is(err, ErrConflict), errors.Is(err, ErrIdempotencyConflict):
		return errors.Join(err, agentruntime.ErrRuntimeToolStateChanged)
	case errors.Is(err, ErrNotFound):
		return errors.Join(err, agentruntime.ErrRuntimeToolResourceNotFound)
	case errors.Is(err, ErrInvalid):
		return errors.Join(err, agentruntime.ErrRuntimeToolInvalidArguments)
	default:
		return err
	}
}
