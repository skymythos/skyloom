package developmentenvironment

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/runtimefeature"
)

var (
	ErrRuntimeFeatureUnsupported = errors.New("runtime feature requires an updated Sandbox")
	ErrRuntimeFeatureUnavailable = errors.New("runtime feature is unavailable")
	ErrRuntimeFeatureConflict    = errors.New("runtime feature command conflicts with current state")
)

type BrowserFeatureCommand struct {
	ID string `json:"id"`
	runtimefeature.Command
}

// BrowserFeature 只查询当前本人、指定 ID 的运行实例；停止的 Sandbox 不会为查询自动开机。
func (service *Service) BrowserFeature(ctx context.Context, principal identity.Principal, id string) (runtimefeature.Status, error) {
	return service.browserFeature(ctx, principal, id, nil)
}

// ControlBrowserFeature 返回的是命令受理后的状态，下载和进程就绪由后续查询确认。
func (service *Service) ControlBrowserFeature(ctx context.Context, principal identity.Principal, input BrowserFeatureCommand) (runtimefeature.Status, error) {
	// mode 为空表示沿用当前模式，显式取值只接受契约中的 headless/headed。
	if !runtimefeature.ValidAction(input.Action) || !runtimefeature.ValidMode(input.Mode) || !artifactOperationIDPattern.MatchString(input.OperationID) || input.ExpectedRevision == 0 {
		return runtimefeature.Status{}, ErrInvalid
	}
	return service.browserFeature(ctx, principal, input.ID, &input.Command)
}

func (service *Service) browserFeature(ctx context.Context, principal identity.Principal, id string, command *runtimefeature.Command) (runtimefeature.Status, error) {
	if id == "" {
		return runtimefeature.Status{}, ErrInvalid
	}
	if _, err := service.owned(ctx, principal, id); err != nil {
		return runtimefeature.Status{}, err
	}
	base, generation, err := service.ConversationWorkspaceEndpoint(ctx, principal)
	if err != nil {
		return runtimefeature.Status{}, err
	}
	method := http.MethodGet
	var body []byte
	if command != nil {
		method = http.MethodPost
		body, err = json.Marshal(command)
		if err != nil {
			return runtimefeature.Status{}, ErrInvalid
		}
	}
	var result runtimefeature.Status
	err = service.requestOwnedRuntimeJSON(ctx, principal, base, generation, method, "/internal/v1/runtime-features/browser", body, &result)
	if err != nil {
		return runtimefeature.Status{}, runtimeFeatureError(err)
	}
	if result.ID != runtimefeature.Browser || result.Revision == 0 {
		return runtimefeature.Status{}, ErrRuntimeFeatureUnavailable
	}
	// 旧 Runtime 已暴露接口但没有 mode；返回空值会违反新契约并让 Console 缺少可渲染模式，
	// 因此按“需要更新运行时”处理，而不是把不存在的模式当成 headless。
	if result.Mode == "" || !runtimefeature.ValidMode(result.Mode) {
		return runtimefeature.Status{}, ErrRuntimeFeatureUnsupported
	}
	return result, nil
}

func runtimeFeatureError(err error) error {
	switch {
	case errors.Is(err, ErrArtifactInstallationUnsupported):
		return ErrRuntimeFeatureUnsupported
	case errors.Is(err, ErrArtifactInstallationConflict):
		return ErrRuntimeFeatureConflict
	case errors.Is(err, ErrArtifactInstallationUnavailable):
		return ErrRuntimeFeatureUnavailable
	default:
		return err
	}
}
