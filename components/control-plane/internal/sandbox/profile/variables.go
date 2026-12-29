package environmentconfig

import (
	"context"
	"encoding/json"
	"slices"
	"sort"
	"strings"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	binding "github.com/SkyMythos-ai/fusion-harness/contracts/valuebinding/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
)

type previewModeContextKey struct{}

func withPreviewMode(ctx context.Context) context.Context {
	return context.WithValue(ctx, previewModeContextKey{}, true)
}

func isPreviewMode(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	v, _ := ctx.Value(previewModeContextKey{}).(bool)
	return v
}

const variableKind ArtifactKind = "environment-variable"

// VariableResolution 描述实际值与存量引用的可用性，不返回解析得到的明文。
type VariableResolution struct {
	Status      string   `json:"status"`
	Secret      bool     `json:"secret"`
	MissingKeys []string `json:"missingKeys"`
}

// Variable 是变量安全投影；敏感 literal 不返回 value，引用键始终可见。
type Variable struct {
	Key                  string             `json:"key"`
	Binding              binding.Value      `json:"binding"`
	Secret               bool               `json:"secret"`
	AllowedHosts         []string           `json:"allowedHosts,omitempty"`
	AllowedEmployeeIDs   []string           `json:"allowedEmployeeIds,omitempty"`
	EmployeeAllowlistSet bool               `json:"employeeAllowlistSet,omitempty"`
	Configured           bool               `json:"configured"`
	Revision             uint64             `json:"revision"`
	UpdatedAt            time.Time          `json:"updatedAt"`
	Resolution           VariableResolution `json:"resolution"`
	Legacy               bool               `json:"legacy,omitempty"`
}

// SaveVariableRequest 只接受实际值，使用 revision 进行 CAS；省略敏感 literal.value 时保留原值。
type SaveVariableRequest struct {
	EnvironmentID      string        `json:"environmentId"`
	Key                string        `json:"key"`
	Binding            binding.Value `json:"binding"`
	Secret             bool          `json:"secret"`
	AllowedHosts       []string      `json:"allowedHosts,omitempty"`
	AllowedEmployeeIDs []string      `json:"allowedEmployeeIds,omitempty"`
	ExpectedRevision   uint64        `json:"expectedRevision"`
}

// DeleteVariableRequest 同时删除同环境旧平台值，避免 typed 覆盖删除后旧值复活。
type DeleteVariableRequest struct {
	EnvironmentID    string `json:"environmentId"`
	Key              string `json:"key"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}

type storedVariable struct {
	Binding              binding.Value `json:"binding"`
	Secret               bool          `json:"secret"`
	AllowedHosts         []string      `json:"allowedHosts,omitempty"`
	AllowedEmployeeIDs   []string      `json:"allowedEmployeeIds,omitempty"`
	EmployeeAllowlistSet bool          `json:"employeeAllowlistSet,omitempty"`
	VaultEntryID         string        `json:"vaultEntryId,omitempty"`
}
type VariableMutation struct {
	Put       *SecretValue
	DeleteKey string
}
type variableRepository interface {
	MutateVariables(context.Context, string, func([]SecretValue) (VariableMutation, error)) error
}

func (s *Service) variableRows(ctx context.Context, e string) ([]SecretValue, error) {
	legacy, err := s.repository.ListValues(ctx, e, "", "", "")
	if err != nil {
		return nil, err
	}
	typed, err := s.repository.ListValues(ctx, e, "", variableKind, "")
	if err != nil {
		return nil, err
	}
	return append(legacy, typed...), nil
}
func (s *Service) decodeVariables(ctx context.Context, rows []SecretValue) (map[string]storedVariable, map[string]SecretValue, error) {
	values := map[string]storedVariable{}
	records := map[string]SecretValue{}
	// typed wins independently of row order. Old strings remain literal and are never interpreted.
	for _, kind := range []ArtifactKind{"", variableKind} {
		for _, row := range rows {
			if row.ArtifactKind != kind {
				continue
			}
			plain, err := s.unwrapValue(ctx, row)
			if err != nil {
				return nil, nil, err
			}
			var value storedVariable
			if kind == "" {
				text := string(plain)
				value = storedVariable{Binding: binding.Value{Kind: "literal", Value: &text}, Secret: true}
			} else if json.Unmarshal(plain, &value) != nil || value.Binding.Validate(value.VaultEntryID != "") != nil {
				return nil, nil, ErrInvalid
			}
			values[row.Key] = value
			records[row.Key] = row
		}
	}
	return values, records, nil
}
func resolveVariable(key string, values map[string]storedVariable) (string, VariableResolution, []string) {
	resolution := VariableResolution{Status: "resolved", MissingKeys: []string{}}
	seen := map[string]bool{}
	path := []string{}
	for {
		if seen[key] {
			resolution.Status = "cycle"
			resolution.MissingKeys = []string{key}
			return "", resolution, path
		}
		seen[key] = true
		path = append(path, key)
		value, ok := values[key]
		if !ok {
			resolution.Status = "missing"
			resolution.MissingKeys = []string{key}
			return "", resolution, path
		}
		resolution.Secret = resolution.Secret || value.Secret || value.Binding.Secret
		if value.Binding.Kind == "literal" {
			if value.VaultEntryID != "" {
				resolution.Secret = true
				return "", resolution, path
			}
			if value.Binding.Value == nil || *value.Binding.Value == "" {
				resolution.Status = "missing"
				resolution.MissingKeys = []string{key}
				return "", resolution, path
			}
			return *value.Binding.Value, resolution, path
		}
		key = value.Binding.Key
	}
}
func projectVariable(key string, values map[string]storedVariable, rows map[string]SecretValue) Variable {
	value := values[key]
	row := rows[key]
	_, resolution, _ := resolveVariable(key, values)
	result := Variable{
		Key:                  key,
		Binding:              value.Binding,
		Secret:               value.Secret || value.Binding.Secret,
		AllowedHosts:         slices.Clone(value.AllowedHosts),
		AllowedEmployeeIDs:   slices.Clone(value.AllowedEmployeeIDs),
		EmployeeAllowlistSet: value.EmployeeAllowlistSet,
		Configured:           true,
		Revision:             row.Revision,
		UpdatedAt:            row.UpdatedAt,
		Resolution:           resolution,
		Legacy:               row.ArtifactKind == "",
	}
	if result.Binding.Kind == "literal" && resolution.Secret {
		result.Binding.Value = nil
	}
	return result
}

// ListVariables 合并新 typed 和旧同环境平台值；个人环境从不回退全局 default。
func (s *Service) ListVariables(ctx context.Context, p iam.Principal, id string) ([]Variable, error) {
	env, err := s.GetEnvironment(ctx, p, strings.TrimSpace(id))
	if err != nil {
		return nil, err
	}
	if !canManageEnvironmentRecord(p, env) {
		return nil, ErrForbidden
	}
	rows, err := s.variableRows(ctx, env.ID)
	if err != nil {
		return nil, err
	}
	return s.projectVariables(ctx, rows)
}

func (s *Service) projectVariables(ctx context.Context, rows []SecretValue) ([]Variable, error) {
	values, records, err := s.decodeVariables(ctx, rows)
	if err != nil {
		return nil, err
	}
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	out := make([]Variable, 0, len(keys))
	for _, key := range keys {
		out = append(out, projectVariable(key, values, records))
	}
	return out, nil
}

// SaveVariable 只写入环境变量实际值；envRef 仅用于能力定义，存量引用仍可读取和显式替换。
func (s *Service) SaveVariable(ctx context.Context, p iam.Principal, r SaveVariableRequest) (Variable, error) {
	env, err := s.GetEnvironment(ctx, p, strings.TrimSpace(r.EnvironmentID))
	if err != nil {
		return Variable{}, err
	}
	if !canManageEnvironmentRecord(p, env) {
		return Variable{}, ErrForbidden
	}
	if !binding.ValidKey(r.Key) || r.Binding.Kind != "literal" || r.Binding.Validate(true) != nil {
		return Variable{}, ErrInvalid
	}
	repo, ok := s.repository.(variableRepository)
	if !ok {
		return Variable{}, ErrUnavailable
	}
	var result Variable
	err = repo.MutateVariables(ctx, env.ID, func(rows []SecretValue) (VariableMutation, error) {
		mutation, projected, err := s.prepareVariableMutation(ctx, p, env, r, rows)
		result = projected
		return mutation, err
	})

	return result, err
}

// DeleteVariable 删除一个变量的 typed 和 legacy 版本，其他变量的引用会变为 missing。
func (s *Service) DeleteVariable(ctx context.Context, p iam.Principal, r DeleteVariableRequest) error {
	env, err := s.GetEnvironment(ctx, p, strings.TrimSpace(r.EnvironmentID))
	if err != nil {
		return err
	}
	if !canManageEnvironmentRecord(p, env) {
		return ErrForbidden
	}
	if !binding.ValidKey(r.Key) {
		return ErrInvalid
	}
	repo, ok := s.repository.(variableRepository)
	if !ok {
		return ErrUnavailable
	}
	var deletedVaultEntryID string
	err = repo.MutateVariables(ctx, env.ID, func(rows []SecretValue) (VariableMutation, error) {
		values, records, err := s.decodeVariables(ctx, rows)
		if err != nil {
			return VariableMutation{}, err
		}
		old, exists := records[r.Key]
		if !exists {
			return VariableMutation{}, ErrNotFound
		}
		if old.Revision != r.ExpectedRevision {
			return VariableMutation{}, ErrRevisionConflict
		}
		deletedVaultEntryID = values[r.Key].VaultEntryID
		return VariableMutation{DeleteKey: r.Key}, nil
	})
	if err == nil && deletedVaultEntryID != "" {
		s.detachVariableVault(ctx, env, deletedVaultEntryID)
	}
	return err
}

// resolveTypedValues 仅遍历实际请求的键及其引用链，未选择能力的缺值不影响执行。
func (s *Service) resolveTypedValues(ctx context.Context, e string, keys []string) (map[string]string, []string, []SecretValue, error) {
	rows, err := s.variableRows(ctx, e)
	if err != nil {
		return nil, nil, nil, err
	}
	values, records, err := s.decodeVariables(ctx, rows)
	if err != nil {
		return nil, nil, nil, err
	}
	var unauthorized []string
	if empID := artifactruntime.EmployeeIDFromContext(ctx); empID != "" && s.isWorkspaceEnvironmentID(ctx, e) {
		values, unauthorized = filterValuesForEmployee(values, empID, keys)
	}
	out, missing, frozen, err := s.resolvedVariableRowsWithVault(ctx, e, keys, values, records)
	if err != nil {
		return nil, nil, nil, err
	}
	if len(unauthorized) > 0 && !isPreviewMode(ctx) {
		return nil, nil, nil, &EmployeeUnauthorizedKeysError{
			EmployeeID: artifactruntime.EmployeeIDFromContext(ctx),
			Keys:       unauthorized,
		}
	}
	return out, missing, frozen, nil
}

func (s *Service) isWorkspaceEnvironmentID(ctx context.Context, envID string) bool {
	if s == nil || s.repository == nil || strings.TrimSpace(envID) == "" {
		return false
	}
	env, err := s.repository.GetEnvironment(ctx, strings.TrimSpace(envID))
	return err == nil && env.WorkspaceID != "" && env.OwnerUserID == ""
}

func filterValuesForEmployee(values map[string]storedVariable, employeeID string, requestedKeys []string) (map[string]storedVariable, []string) {
	empID := strings.TrimSpace(employeeID)
	if empID == "" || len(values) == 0 {
		return values, nil
	}
	deniedSet := map[string]bool{}
	filtered := make(map[string]storedVariable, len(values))
	for k, v := range values {
		if v.EmployeeAllowlistSet && !slices.Contains(v.AllowedEmployeeIDs, empID) {
			deniedSet[k] = true
			continue
		}
		filtered[k] = v
	}
	if len(deniedSet) == 0 {
		return values, nil
	}
	var unauthorized []string
	for _, key := range requestedKeys {
		_, _, path := resolveVariable(key, values)
		for _, ref := range path {
			if deniedSet[ref] {
				unauthorized = append(unauthorized, key)
				break
			}
		}
	}
	sort.Strings(unauthorized)
	return filtered, slices.Compact(unauthorized)
}

func (s *Service) resolvedVariableRowsWithVault(ctx context.Context, envID string, keys []string, values map[string]storedVariable, records map[string]SecretValue) (map[string]string, []string, []SecretValue, error) {
	out, missing, frozen, err := resolvedVariableRows(keys, values, records)
	if err != nil {
		return nil, nil, nil, err
	}
	for _, key := range keys {
		stored, ok := values[key]
		if !ok || stored.VaultEntryID == "" {
			continue
		}
		plain, vErr := s.resolveVaultSecret(ctx, envID, stored.VaultEntryID)
		if vErr != nil {
			delete(out, "platform."+key)
			missing = append(missing, "platform."+key)
			continue
		}
		out["platform."+key] = plain
	}
	return out, missing, frozen, nil
}
func resolvedVariableRows(keys []string, values map[string]storedVariable, records map[string]SecretValue) (map[string]string, []string, []SecretValue, error) {
	out := map[string]string{}
	missing := []string{}
	frozen := map[string]SecretValue{}
	for _, key := range keys {
		value, resolution, path := resolveVariable(key, values)
		if resolution.Status != "resolved" {
			missing = append(missing, "platform."+key)
		} else {
			out["platform."+key] = value
		}
		for _, ref := range path {
			if row, ok := records[ref]; ok {
				frozen[ref] = row
			}
		}
	}
	rows := make([]SecretValue, 0, len(frozen))
	for _, row := range frozen {
		rows = append(rows, row)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Key < rows[j].Key })
	return out, missing, rows, nil
}
