package sandboxsettings

import (
	"context"
	"time"
)

type Repository interface {
	Get(context.Context) (Catalog, error)
	Save(context.Context, Catalog, uint64) (Catalog, error)
	GetWorkspaceOverride(context.Context, string) (WorkspaceOverride, error)
	SaveWorkspaceOverride(context.Context, string, Catalog, uint64) (WorkspaceOverride, error)
	ResetWorkspaceOverride(context.Context, string, string, time.Time, uint64) (WorkspaceOverride, error)
}
