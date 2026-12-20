package developmentenvironment

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
)

// RegisteredExecutionEndpoint 仅解析已授权回收登记的原目标；不启动环境或读取默认目标。
func (service *Service) RegisteredExecutionEndpoint(ctx context.Context, owner, environment string, generation uint64) (string, uint64, error) {
	if strings.TrimSpace(owner) == "" || strings.TrimSpace(environment) == "" || generation == 0 {
		return "", 0, ErrInvalid
	}
	record, err := service.repository.GetPersonalEnvironment(ctx, owner)
	if errors.Is(err, ErrPersonalEnvironmentNotFound) {
		return "", 0, ErrNotFound
	}
	if err != nil {
		return "", 0, err
	}
	if record.UserID != owner || record.ID != environment {
		return "", 0, ErrForbidden
	}
	return service.recordConversationEndpoint(ctx, record, generation)
}

func (service *Service) recordConversationEndpoint(ctx context.Context, record PersonalEnvironment, generation uint64) (string, uint64, error) {
	if record.DeletedAt != nil || maintenanceActive(record) || record.DesiredState != DesiredRunning {
		return "", 0, ErrLifecycle
	}
	value, err := service.describe(ctx, record)
	if err != nil {
		return "", 0, err
	}
	if !value.Ready || value.PodIP == "" || value.Generation == 0 || (generation != 0 && generation != value.Generation) {
		return "", 0, ErrLifecycle
	}
	return (&url.URL{Scheme: "http", Host: net.JoinHostPort(value.PodIP, fmt.Sprintf("%d", managedServicePortFromEnvironment(value, "workspace-api")))}).String(), value.Generation, nil
}
