package agentdriver

import (
	"context"
	"errors"

	dagrun "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/dag"
)

var ErrSessionChanged = errors.New("session changed")

var ErrSessionModelUnavailable = errors.New("当前 CLI 不支持切换到所选模型")

var ErrSessionNotRunning = errors.New("session is not running")

var ErrSessionContinuationUnavailable = errors.New("原 WorkNode Session 无法恢复")

var ErrSessionContinuationBusy = errors.New("WorkNode Session 正在续聊或恢复")

type Driver interface {
	Execute(context.Context, dagrun.StageRequest) error
	Queue(context.Context, string, string, string) error
	Intervene(context.Context, string, string, string) error
	Stop(context.Context, string, string) error
}
