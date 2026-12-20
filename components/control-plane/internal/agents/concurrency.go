package agentsservice

import (
	"context"
	"errors"
	"strings"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/jackc/pgx/v5"
)

const defaultAutomationConcurrency = 4

const concurrencySchema = `CREATE TABLE IF NOT EXISTS automation_concurrency_settings(
 workspace_id text PRIMARY KEY,workspace_limit integer NOT NULL CHECK(workspace_limit BETWEEN 0 AND 1000),
 automation_limit integer NOT NULL CHECK(automation_limit BETWEEN 1 AND 1000),revision bigint NOT NULL);
 ALTER TABLE automation_concurrency_settings DROP CONSTRAINT IF EXISTS automation_concurrency_settings_workspace_limit_check;
 ALTER TABLE automation_concurrency_settings ADD CONSTRAINT automation_concurrency_settings_workspace_limit_check CHECK(workspace_limit BETWEEN 0 AND 1000);
 WITH initial AS (
 INSERT INTO automation_concurrency_settings(workspace_id,workspace_limit,automation_limit,revision)
 SELECT '',4,GREATEST(4,COALESCE(max(LEAST(workspace_limit,automation_limit)),4)),1 FROM automation_concurrency_settings WHERE workspace_id<>''
 ON CONFLICT DO NOTHING RETURNING 1)
 UPDATE automation_concurrency_settings SET workspace_limit=LEAST(workspace_limit,automation_limit) WHERE workspace_id<>'' AND EXISTS(SELECT 1 FROM initial);`

// ConcurrencySettings 的数值均为单个 Automation 的并发运行数；空 WorkspaceID 代表平台配置。
// WorkspaceLimit 在平台是 Workspace 默认值，在工作区是已解析的上限；Inherited 表示继承平台。
type ConcurrencySettings struct {
	WorkspaceID     string `json:"workspaceId"`
	WorkspaceLimit  int    `json:"workspaceLimit"`
	AutomationLimit int    `json:"automationLimit"`
	Revision        uint64 `json:"revision"`
	DefaultLimit    int    `json:"defaultLimit"`
	Inherited       bool   `json:"inherited,omitempty"`
}

type ConcurrencyStore interface {
	GetConcurrency(context.Context, string) (ConcurrencySettings, error)
	SaveConcurrency(context.Context, ConcurrencySettings) (ConcurrencySettings, error)
}

func (s *Service) GetConcurrency(ctx context.Context, p iam.Principal, workspace string) (ConcurrencySettings, error) {
	if !p.CanOperatePlatform() && (workspace == "" || !p.CanAccessWorkspace(workspace)) {
		return ConcurrencySettings{}, ErrForbidden
	}
	store, ok := s.Store.(ConcurrencyStore)
	if !ok {
		return ConcurrencySettings{}, ErrUnavailable
	}
	return store.GetConcurrency(ctx, workspace)
}

func (s *Service) SaveConcurrency(ctx context.Context, p iam.Principal, input ConcurrencySettings) (ConcurrencySettings, error) {
	if !p.CanOperatePlatform() {
		return ConcurrencySettings{}, ErrForbidden
	}
	store, ok := s.Store.(ConcurrencyStore)
	if !ok {
		return ConcurrencySettings{}, ErrUnavailable
	}
	if input.WorkspaceID != "" {
		if strings.TrimSpace(input.WorkspaceID) == "" {
			return ConcurrencySettings{}, ErrInvalid
		}
		platform, err := store.GetConcurrency(ctx, "")
		if err != nil {
			return ConcurrencySettings{}, err
		}
		input.AutomationLimit = platform.AutomationLimit
	}
	if err := input.validate(); err != nil {
		return ConcurrencySettings{}, err
	}
	return store.SaveConcurrency(ctx, input)
}

func (v ConcurrencySettings) validate() error {
	if v.WorkspaceLimit < 0 || v.WorkspaceLimit > v.AutomationLimit || v.AutomationLimit < 1 || v.AutomationLimit > 1000 || (v.WorkspaceID == "" && v.WorkspaceLimit == 0) {
		return ErrInvalid
	}
	return nil
}

func readConcurrency(ctx context.Context, q rowQuerier, workspace string, fallback int) (ConcurrencySettings, error) {
	v := ConcurrencySettings{WorkspaceID: workspace}
	var own, defaultLimit int
	err := q.QueryRow(ctx, `SELECT COALESCE(w.workspace_limit,0),COALESCE(p.workspace_limit,$2),COALESCE(p.automation_limit,$2),COALESCE(w.revision,0)
 FROM (SELECT 1) base LEFT JOIN automation_concurrency_settings p ON p.workspace_id='' LEFT JOIN automation_concurrency_settings w ON w.workspace_id=$1`, workspace, fallback).Scan(&own, &defaultLimit, &v.AutomationLimit, &v.Revision)
	v.DefaultLimit = min(defaultLimit, v.AutomationLimit)
	v.Inherited = workspace != "" && own == 0
	if own == 0 {
		own = defaultLimit
	}
	v.WorkspaceLimit = min(own, v.AutomationLimit)
	return v, err
}

func (s PostgresStore) GetConcurrency(ctx context.Context, workspace string) (ConcurrencySettings, error) {
	return readConcurrency(ctx, s.Pool, workspace, defaultAutomationConcurrency)
}

// SaveConcurrency 按作用域检查版本；工作区的零值恢复平台继承。
func (s PostgresStore) SaveConcurrency(ctx context.Context, v ConcurrencySettings) (ConcurrencySettings, error) {
	var revision uint64
	var err error
	if v.Revision == 0 {
		err = s.Pool.QueryRow(ctx, `INSERT INTO automation_concurrency_settings(workspace_id,workspace_limit,automation_limit,revision) VALUES($1,$2,$3,1) ON CONFLICT DO NOTHING RETURNING revision`, v.WorkspaceID, v.WorkspaceLimit, v.AutomationLimit).Scan(&revision)
	} else {
		err = s.Pool.QueryRow(ctx, `UPDATE automation_concurrency_settings SET workspace_limit=$2,automation_limit=$3,revision=revision+1 WHERE workspace_id=$1 AND revision=$4 RETURNING revision`, v.WorkspaceID, v.WorkspaceLimit, v.AutomationLimit, v.Revision).Scan(&revision)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return ConcurrencySettings{}, ErrConflict
	}
	if err != nil {
		return ConcurrencySettings{}, err
	}
	return s.GetConcurrency(ctx, v.WorkspaceID)
}

func (v ConcurrencySettings) flowLimit(own int) int {
	limit := min(v.WorkspaceLimit, v.AutomationLimit)
	if own > 0 {
		limit = min(limit, own)
	}
	return limit
}
