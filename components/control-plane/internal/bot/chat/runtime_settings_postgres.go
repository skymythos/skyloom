package workspaceagent

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// GetRuntimeSettings 读取 PostgreSQL 中的平台助手运行时配置。
func (r *PostgresRepository) GetRuntimeSettings(ctx context.Context) (RuntimeSettings, error) {
	if r == nil || r.pool == nil {
		return RuntimeSettings{}, ErrInvalid
	}
	var (
		timeoutSeconds         int
		smartApprovalGatewayID string
		smartApprovalModel     string
		revision               uint64
		updatedBy              string
		updatedAt              time.Time
	)
	err := r.pool.QueryRow(ctx,
		`SELECT turn_timeout_seconds, smart_approval_gateway_id, smart_approval_model, revision, updated_by, updated_at FROM workspace_agent_runtime_settings WHERE singleton = TRUE`,
	).Scan(&timeoutSeconds, &smartApprovalGatewayID, &smartApprovalModel, &revision, &updatedBy, &updatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return RuntimeSettings{}, ErrNotFound
	}
	if err != nil {
		return RuntimeSettings{}, err
	}
	ts := updatedAt.UTC()
	return normalizeRuntimeSettings(RuntimeSettings{
		TurnTimeoutMinutes: timeoutSeconds / 60,
		SmartApprovalModel: smartApprovalModelRefFromColumns(smartApprovalGatewayID, smartApprovalModel),
		Revision:           revision,
		UpdatedBy:          updatedBy,
		UpdatedAt:          &ts,
	}), nil
}

// SaveRuntimeSettings 按乐观锁保存平台助手运行时配置。
func (r *PostgresRepository) SaveRuntimeSettings(ctx context.Context, value RuntimeSettings, expected uint64) (RuntimeSettings, error) {
	if r == nil || r.pool == nil || !validAssistantTurnTimeoutMinutes(value.TurnTimeoutMinutes) || strings.TrimSpace(value.UpdatedBy) == "" {
		return RuntimeSettings{}, ErrInvalid
	}
	updatedAt := time.Now().UTC()
	if value.UpdatedAt != nil {
		updatedAt = value.UpdatedAt.UTC()
	}
	timeoutSeconds := value.TurnTimeoutMinutes * 60
	smartApprovalGatewayID, smartApprovalModel := smartApprovalColumns(value.SmartApprovalModel)
	var row pgx.Row
	if expected == 0 {
		row = r.pool.QueryRow(ctx,
			`INSERT INTO workspace_agent_runtime_settings (singleton, turn_timeout_seconds, smart_approval_gateway_id, smart_approval_model, revision, updated_by, updated_at)
			 VALUES (TRUE, $1, $2, $3, 1, $4, $5)
			 ON CONFLICT (singleton) DO NOTHING
			 RETURNING turn_timeout_seconds, smart_approval_gateway_id, smart_approval_model, revision, updated_by, updated_at`,
			timeoutSeconds, smartApprovalGatewayID, smartApprovalModel, strings.TrimSpace(value.UpdatedBy), updatedAt,
		)
	} else {
		row = r.pool.QueryRow(ctx,
			`UPDATE workspace_agent_runtime_settings
			 SET turn_timeout_seconds = $1, smart_approval_gateway_id = $2, smart_approval_model = $3, revision = revision + 1, updated_by = $4, updated_at = $5
			 WHERE singleton = TRUE AND revision = $6
			 RETURNING turn_timeout_seconds, smart_approval_gateway_id, smart_approval_model, revision, updated_by, updated_at`,
			timeoutSeconds, smartApprovalGatewayID, smartApprovalModel, strings.TrimSpace(value.UpdatedBy), updatedAt, expected,
		)
	}
	var (
		savedSeconds   int
		savedGatewayID string
		savedModel     string
		revision       uint64
		updatedBy      string
		savedAt        time.Time
	)
	err := row.Scan(&savedSeconds, &savedGatewayID, &savedModel, &revision, &updatedBy, &savedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return RuntimeSettings{}, ErrConflict
	}
	if err != nil {
		return RuntimeSettings{}, err
	}
	ts := savedAt.UTC()
	return normalizeRuntimeSettings(RuntimeSettings{
		TurnTimeoutMinutes: savedSeconds / 60,
		SmartApprovalModel: smartApprovalModelRefFromColumns(savedGatewayID, savedModel),
		Revision:           revision,
		UpdatedBy:          updatedBy,
		UpdatedAt:          &ts,
	}), nil
}

func smartApprovalColumns(ref *ModelRef) (string, string) {
	if ref == nil {
		return "", ""
	}
	gw := strings.TrimSpace(ref.GatewayID)
	model := strings.TrimSpace(ref.Model)
	if gw == "" || model == "" {
		return "", ""
	}
	return gw, model
}

func smartApprovalModelRefFromColumns(gatewayID, model string) *ModelRef {
	gw := strings.TrimSpace(gatewayID)
	m := strings.TrimSpace(model)
	if gw == "" || m == "" {
		return nil
	}
	return &ModelRef{GatewayID: gw, Model: m}
}
