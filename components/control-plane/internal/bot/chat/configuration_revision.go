package workspaceagent

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"

	executionenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// NativeConfigurationRevision 重新授权配置目标，并返回不含凭据的模型输入指纹。
// 目录、个人凭据版本、协议和容量改变时，已发现的原生配置必须重新读取。
func (a *Application) NativeConfigurationRevision(ctx context.Context, p iam.Principal, q NativeConfigurationRequest) (string, error) {
	if err := a.authorizeNativeConfiguration(ctx, p, q); err != nil {
		return "", err
	}
	if a.ValidateRuntimeTarget != nil {
		if err := a.ValidateRuntimeTarget(ctx, p, q.WorkspaceID, q.ConversationID, q.ProjectID); err != nil {
			return "", err
		}
	}
	constraint, _ := executionenvironment.RuntimeConstraintFromContext(ctx)
	if machine, _ := executionenvironment.Selected(ctx); machine != "" {
		return fmt.Sprintf("%s:%v", machine, constraint), nil
	}
	locker, ok := a.executionModels(ConversationTypeAgentSession).(selectedModelLocker)
	if !ok {
		return "", ErrCapabilityUnavailable
	}
	lock, err := locker.LockModel(nativeConfigurationModelContext(ctx, p, q), q.ModelRef, q.RuntimeID)
	if err != nil {
		return "", err
	}
	encoded, err := json.Marshal(lock)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(encoded)), nil
}
