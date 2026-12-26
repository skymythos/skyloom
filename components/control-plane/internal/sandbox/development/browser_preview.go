package developmentenvironment

import (
	"context"
	"errors"
	"strings"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/security/sandboxtoken"
)

func (service *Service) daemonToken(sandboxID string, _ uint64) string {
	if service == nil || len(service.daemonTokenKey) < 32 {
		return ""
	}
	return sandboxtoken.DeriveDaemonToken(service.daemonTokenKey, "development", sandboxID, 1)
}

func (service *Service) DaemonBearerToken(ctx context.Context, p identity.Principal, generation uint64) string {
	if service == nil || service.repository == nil || len(service.daemonTokenKey) < 32 {
		return ""
	}
	record, err := service.repository.GetPersonalEnvironment(ctx, p.SubjectID)
	if err != nil || record.ID == "" {
		return ""
	}
	return service.daemonToken("dev-"+record.ID, generation)
}

func (service *Service) OwnsSandbox(ctx context.Context, userID, sandboxID string) (bool, error) {
	uid, sbID := strings.TrimSpace(userID), strings.TrimSpace(sandboxID)
	if service == nil || service.repository == nil || uid == "" || sbID == "" {
		return false, nil
	}
	record, err := service.repository.GetPersonalEnvironment(ctx, uid)
	if errors.Is(err, ErrPersonalEnvironmentNotFound) {
		return false, nil
	}
	if err != nil || record.DeletedAt != nil {
		return false, err
	}
	return personalRecordMatchesSandbox(record, sbID), nil
}

func personalRecordMatchesSandbox(record PersonalEnvironment, sbID string) bool {
	if "dev-"+record.ID == sbID {
		return true
	}
	handle, err := decodeHandle(record.Handle)
	if err != nil {
		return false
	}
	return strings.TrimSpace(handle.ID) == sbID || strings.TrimSpace(handle.Properties["e2b_sandbox_id"]) == sbID
}

// BrowserPreviewEndpoint 仅解析本人指定环境；查询不启动环境，也不延长闲置期限。
func (service *Service) BrowserPreviewEndpoint(ctx context.Context, p identity.Principal, id string) (string, uint64, error) {
	if id == "" {
		return "", 0, ErrInvalid
	}
	record, err := service.owned(ctx, p, id)
	if err != nil {
		return "", 0, err
	}
	return service.recordConversationEndpoint(ctx, record, 0)
}
