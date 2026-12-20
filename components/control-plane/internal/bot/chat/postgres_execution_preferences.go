package workspaceagent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
)

const executionPreferencesColumns = `default_runtime_id,default_model_gateway_id,default_model,runtime_models,revision`

func scanExecutionPreferences(row scanner) (ExecutionPreferences, error) {
	var out ExecutionPreferences
	var gatewayID, model string
	var runtimeModelsRaw []byte
	if err := row.Scan(&out.DefaultRuntimeID, &gatewayID, &model, &runtimeModelsRaw, &out.Revision); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ExecutionPreferences{}, nil
		}
		return ExecutionPreferences{}, err
	}
	if gatewayID != "" && model != "" {
		out.DefaultModelRef = &ModelRef{GatewayID: gatewayID, Model: model}
	}
	if len(runtimeModelsRaw) > 0 && string(runtimeModelsRaw) != "null" && string(runtimeModelsRaw) != "{}" {
		decoded := map[string]ModelRef{}
		if err := json.Unmarshal(runtimeModelsRaw, &decoded); err != nil {
			return ExecutionPreferences{}, err
		}
		if len(decoded) > 0 {
			out.RuntimeModels = decoded
		}
	}
	return out, nil
}

// GetUserExecutionPreferences 读取指定用户在工作区的执行偏好；不存在记录时返回 Revision=0 的零值。
func (r *PostgresRepository) GetUserExecutionPreferences(ctx context.Context, userID, workspaceID string) (ExecutionPreferences, error) {
	userID, workspaceID = strings.TrimSpace(userID), strings.TrimSpace(workspaceID)
	if userID == "" || workspaceID == "" {
		return ExecutionPreferences{}, ErrInvalid
	}
	row := r.pool.QueryRow(ctx, `SELECT `+executionPreferencesColumns+` FROM workspace_agent_user_execution_preferences WHERE user_id=$1 AND workspace_id=$2`, userID, workspaceID)
	return scanExecutionPreferences(row)
}

// UpdateUserExecutionPreferences 以单条原子 upsert 合并默认 CLI 与按 CLI 索引的模型偏好，返回递增 revision 后的最新快照。
func (r *PostgresRepository) UpdateUserExecutionPreferences(ctx context.Context, userID string, request UpdateExecutionPreferencesRequest) (ExecutionPreferences, error) {
	normalizedUserID, normalized, err := normalizeUpdateExecutionPreferencesRequest(userID, request)
	if err != nil {
		return ExecutionPreferences{}, err
	}
	var gatewayID, model, runtimeKey string
	initialMap := "{}"
	modelJSON := "null"
	clearDefaultModel := normalized.ClearRuntimeModel && normalized.RuntimeID != ProjectMainPreferenceKey
	updateDefaultModel := normalized.ModelRef != nil && normalized.RuntimeID != ProjectMainPreferenceKey
	if normalized.ClearRuntimeModel {
		runtimeKey = normalized.RuntimeID
	}
	if normalized.ModelRef != nil {
		gatewayID = normalized.ModelRef.GatewayID
		model = normalized.ModelRef.Model
		runtimeKey = normalized.RuntimeID
		encodedModel, marshalErr := json.Marshal(normalized.ModelRef)
		if marshalErr != nil {
			return ExecutionPreferences{}, marshalErr
		}
		modelJSON = string(encodedModel)
		encodedMap, mapErr := json.Marshal(map[string]ModelRef{runtimeKey: *normalized.ModelRef})
		if mapErr != nil {
			return ExecutionPreferences{}, mapErr
		}
		initialMap = string(encodedMap)
	}
	row := r.pool.QueryRow(ctx, `
INSERT INTO workspace_agent_user_execution_preferences (
	user_id, workspace_id, default_runtime_id, default_model_gateway_id, default_model, runtime_models, revision, updated_at
) VALUES (
	$1, $2, $3, $4, $5, $6::jsonb, 1, now()
)
ON CONFLICT (user_id, workspace_id) DO UPDATE SET
	default_runtime_id = CASE WHEN $9::boolean THEN '' WHEN $3 <> '' THEN $3 ELSE workspace_agent_user_execution_preferences.default_runtime_id END,
	default_model_gateway_id = CASE WHEN $10::boolean THEN '' WHEN ($4 <> '' AND $5 <> '') AND ($11::boolean OR workspace_agent_user_execution_preferences.default_model_gateway_id = '') THEN $4 ELSE workspace_agent_user_execution_preferences.default_model_gateway_id END,
	default_model = CASE WHEN $10::boolean THEN '' WHEN ($4 <> '' AND $5 <> '') AND ($11::boolean OR workspace_agent_user_execution_preferences.default_model_gateway_id = '') THEN $5 ELSE workspace_agent_user_execution_preferences.default_model END,
	runtime_models = CASE WHEN $12::boolean THEN COALESCE(workspace_agent_user_execution_preferences.runtime_models, '{}'::jsonb) - $7 WHEN $7 <> '' AND $8 <> 'null' THEN jsonb_set(COALESCE(workspace_agent_user_execution_preferences.runtime_models, '{}'::jsonb), ARRAY[$7], $8::jsonb, true) ELSE workspace_agent_user_execution_preferences.runtime_models END,
	revision = workspace_agent_user_execution_preferences.revision + 1,
	updated_at = now()
RETURNING `+executionPreferencesColumns,
		normalizedUserID, normalized.WorkspaceID, normalized.DefaultRuntimeID, gatewayID, model, initialMap, runtimeKey, modelJSON, normalized.ClearDefaultRuntime, clearDefaultModel, updateDefaultModel, normalized.ClearRuntimeModel,
	)
	return scanExecutionPreferences(row)
}
