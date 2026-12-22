package edition

import (
	"context"

	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/rbac"
	httptaskruntime "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/taskruntime"
	"github.com/jackc/pgx/v5/pgxpool"
)

func Current() string {
	return CE
}

func CaptureObservationContent() bool {
	return false
}

func OpenContentAccessAudit(
	_ *pgxpool.Pool,
	_ func(bool, func(context.Context) error) error,
	_ bool,
	_ func(int, string, error) error,
) (httptaskruntime.ContentAccessAuditor, error) {
	return nil, nil
}

func OpenSecretVault(
	_ *pgxpool.Pool,
	_ *llmgateway.AESKeyProvider,
	_ func(bool, func(context.Context) error) error,
	_ bool,
	_ func(int, string, error) error,
) (SecretVaultHandle, error) {
	return nil, nil
}

func OpenAuthorizer(
	_ *pgxpool.Pool,
	_ func(bool, func(context.Context) error) error,
	_ bool,
	_ func(int, string, error) error,
) (AuthorizerHandle, error) {
	return AuthorizerHandle{
		Authorizer: rbac.NewStaticAuthorizer(rbac.EditionCE),
	}, nil
}
