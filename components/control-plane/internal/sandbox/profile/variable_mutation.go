package environmentconfig

import (
	"context"
	"encoding/json"
	"slices"
	"sort"
	"strings"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func (s *Service) prepareVariableMutation(ctx context.Context, p iam.Principal, env Environment, r SaveVariableRequest, rows []SecretValue) (VariableMutation, Variable, error) {
	values, records, err := s.decodeVariables(ctx, rows)
	if err != nil {
		return VariableMutation{}, Variable{}, err
	}
	if err = validateVariableRevision(r, records); err != nil {
		return VariableMutation{}, Variable{}, err
	}
	hosts, err := s.normalizeVariableAllowedHosts(r.AllowedHosts, r.Secret)
	if err != nil {
		return VariableMutation{}, Variable{}, err
	}
	allowedEmployees, allowlistSet, err := normalizeVariableEmployeeAllowlist(r.AllowedEmployeeIDs, values[r.Key])
	if err != nil {
		return VariableMutation{}, Variable{}, err
	}
	next, err := s.buildNextVariableValue(ctx, env, r, values, hosts)
	if err != nil {
		return VariableMutation{}, Variable{}, err
	}
	next.AllowedEmployeeIDs = allowedEmployees
	next.EmployeeAllowlistSet = allowlistSet
	values[r.Key] = next
	row, err := s.encryptVariable(ctx, p, env, r, next)
	if err != nil {
		return VariableMutation{}, Variable{}, err
	}
	records[r.Key] = row
	return VariableMutation{Put: &row}, projectVariable(r.Key, values, records), nil
}
func validateVariableRevision(r SaveVariableRequest, records map[string]SecretValue) error {
	old, exists := records[r.Key]
	if !exists && r.ExpectedRevision != 0 || exists && old.Revision != r.ExpectedRevision {
		return ErrRevisionConflict
	}
	return nil
}
func (s *Service) buildNextVariableValue(ctx context.Context, env Environment, r SaveVariableRequest, values map[string]storedVariable, hosts []string) (storedVariable, error) {
	previous := values[r.Key]
	if s.secretVault != nil && len(hosts) > 0 {
		return s.syncVariableVault(ctx, env, r, previous, hosts)
	}
	next, err := s.nextPlainVariableValue(ctx, env, r, previous, hosts)
	if err != nil {
		return storedVariable{}, err
	}
	if previous.VaultEntryID != "" && len(hosts) == 0 {
		s.detachVariableVault(ctx, env, previous.VaultEntryID)
	}
	return next, nil
}
func (s *Service) nextPlainVariableValue(ctx context.Context, env Environment, r SaveVariableRequest, previous storedVariable, hosts []string) (storedVariable, error) {
	next := storedVariable{Binding: r.Binding, Secret: r.Secret, AllowedHosts: hosts}
	if next.Binding.Kind != "literal" || next.Binding.Value != nil {
		return next, nil
	}
	if previous.VaultEntryID != "" && s.secretVault != nil {
		plain, err := s.secretVault.ResolveSecretValue(ctx, envVaultScope(env), previous.VaultEntryID)
		if err != nil {
			return storedVariable{}, err
		}
		next.Binding.Value = &plain
		return next, nil
	}
	if previous.Binding.Kind != "literal" || !previous.Secret && !previous.Binding.Secret {
		return storedVariable{}, ErrInvalid
	}
	next.Binding.Value = previous.Binding.Value
	return next, nil
}
func (s *Service) encryptVariable(ctx context.Context, p iam.Principal, env Environment, r SaveVariableRequest, value storedVariable) (SecretValue, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return SecretValue{}, err
	}
	row := SecretValue{EnvironmentID: env.ID, ArtifactKind: variableKind, Key: r.Key, KeyVersion: s.cipher.Version(), Revision: r.ExpectedRevision + 1, UpdatedBy: p.SubjectID, UpdatedAt: s.now().UTC()}
	row.Ciphertext, err = s.cipher.Wrap(ctx, raw, aad(env.ID, "", variableKind, "", r.Key))
	return row, err
}

func normalizeVariableEmployeeAllowlist(raw []string, previous storedVariable) ([]string, bool, error) {
	if raw == nil {
		return slices.Clone(previous.AllowedEmployeeIDs), previous.EmployeeAllowlistSet, nil
	}
	if len(raw) > 256 {
		return nil, false, ErrInvalid
	}
	out := make([]string, 0, len(raw))
	for _, id := range raw {
		trimmed := strings.TrimSpace(id)
		if trimmed == "" || len(trimmed) > 256 || strings.ContainsAny(trimmed, "\x00\r\n") {
			return nil, false, ErrInvalid
		}
		out = append(out, trimmed)
	}
	sort.Strings(out)
	return slices.Compact(out), true, nil
}
