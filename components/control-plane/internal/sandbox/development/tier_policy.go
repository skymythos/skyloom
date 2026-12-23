package developmentenvironment

import (
	"context"
	"errors"
	"fmt"
	"strings"

	sandboxsettings "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/settings"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

const (
	TierCompanion                    = sandboxsettings.TierCompanion
	TierWorkstation                  = sandboxsettings.TierWorkstation
	companionDefaultWorkspaceSizeGiB = 10
	companionDefaultIdleMinutes      = 30
)

// CompanionConnectorDisabler 在轻量云电脑原位升配为完全体工作站时互斥禁用本机 local-connector。
type CompanionConnectorDisabler interface {
	DisableForWorkstation(ctx context.Context, userID, reason string) error
}

// WithConnectorDisabler 注入工作站升配互斥禁用本机连接器的回调，必须在启动装配期调用。
func (service *Service) WithConnectorDisabler(disabler CompanionConnectorDisabler) *Service {
	service.connectorDisabler = disabler
	return service
}

// PersonalEnvironmentTier 查询用户当前个人云电脑层级；不存在或已删除返回 ErrNotFound，供连接器授权校验互斥边界。
func (service *Service) PersonalEnvironmentTier(ctx context.Context, userID string) (string, error) {
	if strings.TrimSpace(userID) == "" {
		return "", ErrForbidden
	}
	record, err := service.repository.GetPersonalEnvironment(ctx, userID)
	if err != nil {
		if errors.Is(err, ErrPersonalEnvironmentNotFound) {
			return "", ErrNotFound
		}
		return "", err
	}
	if record.DeletedAt != nil {
		return "", ErrNotFound
	}
	return sandboxsettings.NormalizeTier(record.Tier), nil
}

func resolveTierForCreate(requestedTier, sizeTier string) (string, error) {
	req := strings.TrimSpace(requestedTier)
	if req != "" && req != TierCompanion && req != TierWorkstation {
		return "", fmt.Errorf("%w: tier", ErrInvalid)
	}
	resolved := TierWorkstation
	if strings.TrimSpace(sizeTier) != "" {
		resolved = sandboxsettings.NormalizeTier(sizeTier)
	}
	if req != "" && strings.TrimSpace(sizeTier) != "" && req != resolved {
		return "", fmt.Errorf("%w: tier does not match size", ErrInvalid)
	}
	if req != "" {
		return req, nil
	}
	return resolved, nil
}

func defaultSizeForCreate(request CreateRequest) string {
	if strings.TrimSpace(request.Size) != "" {
		return strings.TrimSpace(request.Size)
	}
	if strings.TrimSpace(request.Tier) == TierCompanion {
		return "companion-slim"
	}
	return ""
}

func resolveCreateIdleAndDisk(service *Service, tier string, request CreateRequest, workspaceSizeGiB int) (*int64, int, error) {
	idleRequest := request.IdleTimeoutMinutes
	if idleRequest == nil && !request.NeverStop && tier == TierCompanion {
		idleRequest = new(companionDefaultIdleMinutes)
	}
	idleTimeout, err := service.normalizeIdleTimeout(idleRequest, request.NeverStop)
	if err != nil {
		return nil, 0, err
	}
	if tier == TierCompanion && workspaceSizeGiB == defaultWorkspaceSizeGiB {
		workspaceSizeGiB = companionDefaultWorkspaceSizeGiB
	}
	return idleTimeout, workspaceSizeGiB, nil
}

func appendTierEnvVar(vars []sandbox.EnvVar, tier string) []sandbox.EnvVar {
	return append(vars, sandbox.EnvVar{Name: "FUSION_COMPANION_TIER", Value: sandboxsettings.NormalizeTier(tier)})
}
