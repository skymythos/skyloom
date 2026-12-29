package environmentconfig

import (
	"context"
	"slices"
	"strings"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	binding "github.com/SkyMythos-ai/fusion-harness/contracts/valuebinding/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/security/secretstorage"
)

type ManagedVariableVault interface {
	NormalizeHosts(raw []string) ([]string, error)
	UpsertManagedVariable(ctx context.Context, entryID string, scope secretstorage.Scope, name string, value []byte, allowedHosts []string) (string, []string, error)
	DeleteEntry(ctx context.Context, scope secretstorage.Scope, entryID string) error
	ResolveSecretValue(ctx context.Context, scope secretstorage.Scope, entryID string) (string, error)
}

// VaultBinding 描述一条由 secretvault 托管并绑定 allowed_hosts 的环境变量引用，不含任何明文。
type VaultBinding struct {
	Key          string
	EntryID      string
	Scope        secretstorage.Scope
	AllowedHosts []string
}

func envVaultScope(env Environment) secretstorage.Scope {
	scope := secretstorage.Scope{OrgID: "default", Purpose: "environment-variable"}
	if ws := strings.TrimSpace(env.WorkspaceID); ws != "" {
		scope.WorkspaceID = ws
		return scope
	}
	if owner := strings.TrimSpace(env.OwnerUserID); owner != "" {
		scope.OwnerID = owner
		return scope
	}
	scope.OrgID = "platform"
	return scope
}

func (s *Service) normalizeVariableAllowedHosts(raw []string, isSecret bool) ([]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	if !isSecret || s == nil || s.secretVault == nil {
		return nil, ErrInvalid
	}
	hosts, err := s.secretVault.NormalizeHosts(raw)
	if err != nil {
		return nil, ErrInvalid
	}
	return hosts, nil
}

func (s *Service) syncVariableVault(
	ctx context.Context,
	env Environment,
	r SaveVariableRequest,
	previous storedVariable,
	hosts []string,
) (storedVariable, error) {
	scope := envVaultScope(env)
	var plainBytes []byte
	switch {
	case r.Binding.Value != nil:
		plainBytes = []byte(*r.Binding.Value)
	case previous.Binding.Kind == "literal" && previous.Binding.Value != nil:
		plainBytes = []byte(*previous.Binding.Value)
	}
	if len(plainBytes) == 0 && previous.VaultEntryID == "" {
		return storedVariable{}, ErrInvalid
	}
	entryID, entryHosts, err := s.secretVault.UpsertManagedVariable(ctx, previous.VaultEntryID, scope, r.Key, plainBytes, hosts)
	if err != nil {
		return storedVariable{}, err
	}
	return storedVariable{
		Binding:      binding.Value{Kind: "literal", Secret: true},
		Secret:       true,
		AllowedHosts: slices.Clone(entryHosts),
		VaultEntryID: entryID,
	}, nil
}

func (s *Service) detachVariableVault(ctx context.Context, env Environment, entryID string) {
	if s.secretVault == nil || strings.TrimSpace(entryID) == "" {
		return
	}
	_ = s.secretVault.DeleteEntry(ctx, envVaultScope(env), entryID)
}

func (s *Service) resolveVaultSecret(ctx context.Context, envID, entryID string) (string, error) {
	if s.secretVault == nil || strings.TrimSpace(entryID) == "" {
		return "", ErrInvalid
	}
	env, err := s.repository.GetEnvironment(ctx, envID)
	if err != nil {
		return "", err
	}
	return s.secretVault.ResolveSecretValue(ctx, envVaultScope(env), entryID)
}

// ResolveEnvironmentValuesWithVault 区分普通环境变量与绑定 allowed_hosts 的 Vault 受管密钥：
// Vault 受管密钥绝不以明文返回，而以 VaultBinding 引用交付执行层按沙箱签发 fph_ 占位符。
func (s *Service) ResolveEnvironmentValuesWithVault(
	ctx context.Context,
	p iam.Principal,
	environmentID string,
	keys []string,
) (map[string]string, []VaultBinding, []string, error) {
	env, wanted, err := s.prepareResolveEnvironmentValues(ctx, p, environmentID, keys)
	if err != nil || len(wanted) == 0 {
		return map[string]string{}, nil, nil, err
	}
	rows, err := s.variableRows(ctx, env.ID)
	if err != nil {
		return nil, nil, nil, err
	}
	values, _, err := s.decodeVariables(ctx, rows)
	if err != nil {
		return nil, nil, nil, err
	}
	if empID := artifactruntime.EmployeeIDFromContext(ctx); empID != "" && env.WorkspaceID != "" && env.OwnerUserID == "" {
		var unauthorized []string
		values, unauthorized = filterValuesForEmployee(values, empID, wanted)
		if len(unauthorized) > 0 {
			return nil, nil, unauthorized, &EmployeeUnauthorizedKeysError{EmployeeID: empID, Keys: unauthorized}
		}
	}
	return s.splitPlainAndVaultValues(env, wanted, values)
}

func (s *Service) splitPlainAndVaultValues(
	env Environment,
	wanted []string,
	values map[string]storedVariable,
) (map[string]string, []VaultBinding, []string, error) {
	plain := make(map[string]string, len(wanted))
	var vaultBindings []VaultBinding
	var missing []string
	scope := envVaultScope(env)
	for _, key := range wanted {
		val, ok := values[key]
		if ok && val.VaultEntryID != "" && len(val.AllowedHosts) > 0 && s.secretVault != nil {
			vaultBindings = append(vaultBindings, VaultBinding{
				Key:          key,
				EntryID:      val.VaultEntryID,
				Scope:        scope,
				AllowedHosts: slices.Clone(val.AllowedHosts),
			})
			continue
		}
		resolved, res, _ := resolveVariable(key, values)
		if res.Status != "resolved" {
			missing = append(missing, key)
			continue
		}
		plain[key] = resolved
	}
	return plain, vaultBindings, missing, nil
}
