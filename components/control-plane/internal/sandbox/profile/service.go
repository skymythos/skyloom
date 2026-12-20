package environmentconfig

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"regexp"

	"slices"
	"sort"
	"strings"
	"time"

	artifacttemplate "github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifacttemplate"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/google/uuid"
)

var keyPattern = regexp.MustCompile(`^[A-Z_][A-Z0-9_]{0,127}$`)

// RuntimeImageValidator 校验工作区环境新选定的平台运行镜像 ID 是否合法且可用于 Agents。
type RuntimeImageValidator func(ctx context.Context, imageID string) error

type Service struct {
	mcpGatewayOptions
	secretVault           ManagedVariableVault
	repository            Repository
	cipher                Cipher
	authorizer            Authorizer
	now                   func() time.Time
	mcpSource             MCPTemplateSource
	catalog               CapabilityCatalog
	usage                 EnvironmentUsage
	runtimeImageValidator RuntimeImageValidator
}

// SetRuntimeImageValidator 注册平台运行镜像目录校验器。
func (s *Service) SetRuntimeImageValidator(fn RuntimeImageValidator) {
	if s != nil {
		s.runtimeImageValidator = fn
	}
}

// SetSecretVault 接入控制面统一密钥保险库，使带 allowed_hosts 的敏感环境变量只落 Vault 而不落普通表明文/密文。
func (s *Service) SetSecretVault(vault ManagedVariableVault) {
	if s != nil {
		s.secretVault = vault
	}
}

func New(repository Repository, cipher Cipher, authorizer Authorizer) (*Service, error) {
	if repository == nil || cipher == nil || authorizer == nil {
		return nil, ErrInvalid
	}
	usage, _ := repository.(EnvironmentUsage)
	return &Service{repository: repository, cipher: cipher, authorizer: authorizer, now: time.Now, usage: usage}, nil
}
func (s *Service) SetMCPTemplateSource(source MCPTemplateSource) error {
	if s == nil || source == nil {
		return ErrInvalid
	}
	s.mcpSource = source
	return nil
}

func (s *Service) template(ctx context.Context, p iam.Principal, a ArtifactRef) (Template, bool, error) {
	if a.Kind == ArtifactMCP && s.mcpSource != nil {
		if value, err := s.mcpSource.GetMCPTemplate(ctx, p, a); err == nil {
			return value, true, nil
		} else if !errors.Is(err, ErrNotFound) {
			return Template{}, false, err
		}
	}
	value, err := s.repository.GetTemplate(ctx, a)
	return value, false, err
}
func (s *Service) release(ctx context.Context, p iam.Principal, a ArtifactRef, version string) (Release, bool, error) {
	if a.Kind == ArtifactMCP && s.mcpSource != nil {
		if value, err := s.mcpSource.GetMCPRelease(ctx, p, a, version); err == nil {
			return value, true, nil
		} else if !errors.Is(err, ErrNotFound) {
			return Release{}, false, err
		}
	}
	if version == "current" {
		value, err := s.savedTemplateRelease(ctx, a)
		return value, false, err
	}
	value, err := s.repository.GetRelease(ctx, a, version)
	return value, false, err
}
func validKind(k ArtifactKind) bool {
	return k == ArtifactAgent || k == ArtifactMCP || k == ArtifactSkill
}
func ref(k ArtifactKind, id, version, workspaceID string) (ArtifactRef, error) {
	a := ArtifactRef{Kind: k, ID: strings.TrimSpace(id), Version: strings.TrimSpace(version), WorkspaceID: strings.TrimSpace(workspaceID)}
	if !validKind(k) || a.ID == "" || a.Version == "" {
		return ArtifactRef{}, ErrInvalid
	}
	return a, nil
}

// scoped stamps the derived Scope so clients can tell a Workspace-owned
// Environment from a legacy platform one without reading workspace_id.
func scoped(v Environment) Environment {
	if v.OwnerUserID != "" {
		v.Scope = ScopePersonal
		return v
	}
	if v.WorkspaceID == "" {
		v.Scope = ScopePlatform
		return v
	}
	v.Scope = ScopeWorkspace
	return v
}

// canReadEnvironment is the visibility rule: every authenticated principal sees
// legacy platform Environments, a Workspace-owned one needs membership of that
// Workspace (platform operations keep full access).
func canReadEnvironment(p iam.Principal, v Environment) bool {
	if p.SubjectID == "" {
		return false
	}
	if v.OwnerUserID != "" {
		return !p.IsService() && p.SubjectID == v.OwnerUserID
	}
	return v.WorkspaceID == "" || p.CanOperatePlatform() || p.CanAccessWorkspace(v.WorkspaceID)
}

// canManageEnvironment 区分平台环境的治理权与工作区普通环境的资源写权限。
func canManageEnvironment(p iam.Principal, workspaceID string) bool {
	if workspaceID == "" {
		return p.SubjectID != "" && p.CanOperatePlatform()
	}
	return p.SubjectID != "" && (p.CanOperatePlatform() || p.CanWriteWorkspace(workspaceID))
}

// canResolveValues 只允许环境维护者解析参数；平台环境仍只由平台运维使用。
// 目录可见性不授予 Viewer、其他工作区成员或服务用户读取明文的权限。
func (s *Service) canResolveValues(_ context.Context, p iam.Principal, v Environment) (bool, error) {
	return !p.IsService() && p.SubjectID != "" && canManageEnvironmentRecord(p, v), nil
}

// ListEnvironments returns the Environments one principal may use. An explicit
// workspaceID narrows the list to that Workspace plus the legacy platform ones.
func (s *Service) ListEnvironments(ctx context.Context, p iam.Principal, workspaceID string) ([]Environment, error) {
	if p.SubjectID == "" {
		return nil, ErrForbidden
	}
	workspaceID = strings.TrimSpace(workspaceID)
	if workspaceID != "" && !p.CanOperatePlatform() && !p.CanAccessWorkspace(workspaceID) {
		return nil, ErrForbidden
	}
	all, err := s.environmentRows(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	out := make([]Environment, 0, len(all))
	for _, v := range all {
		if workspaceID != "" && v.WorkspaceID != "" && v.WorkspaceID != workspaceID {
			continue
		}
		if v.OwnerUserID != "" || !canReadEnvironment(p, v) {
			continue
		}
		out = append(out, scoped(v))
	}
	return out, nil
}

// workspaceEnvironments 由能按工作区读取环境的仓库实现。PostgresRepository 实现它。
type workspaceEnvironments interface {
	ListEnvironmentsForWorkspace(ctx context.Context, workspaceID string) ([]Environment, error)
}

// environmentRows 读取一个工作区可见的环境行（含平台级环境）；workspaceID 为空时读取全部。
// 仓库不能按工作区读取时（例如内存仓库），读取全部，由调用方过滤。
func (s *Service) environmentRows(ctx context.Context, workspaceID string) ([]Environment, error) {
	if repo, ok := s.repository.(workspaceEnvironments); ok && workspaceID != "" {
		return repo.ListEnvironmentsForWorkspace(ctx, workspaceID)
	}
	return s.repository.ListEnvironments(ctx)
}
func (s *Service) GetEnvironment(ctx context.Context, p iam.Principal, id string) (Environment, error) {
	if p.SubjectID == "" {
		return Environment{}, ErrForbidden
	}
	v, err := s.repository.GetEnvironment(ctx, strings.TrimSpace(id))
	if err != nil {
		return Environment{}, err
	}
	if !canReadEnvironment(p, v) {
		return Environment{}, ErrForbidden
	}
	return scoped(v), nil
}

func (s *Service) SaveEnvironment(ctx context.Context, p iam.Principal, r SaveEnvironmentRequest) (Environment, error) {
	workspaceID := strings.TrimSpace(r.Environment.WorkspaceID)
	owner := ""
	if r.Environment.Scope == ScopePersonal {
		owner = p.SubjectID
		workspaceID = ""
	}
	var oldRuntimeImageID string
	if strings.TrimSpace(r.Environment.ID) != "" {
		// The owning Workspace is immutable: it decides who may edit the
		// Environment, so a save never moves it to another scope.
		current, err := s.repository.GetEnvironment(ctx, strings.TrimSpace(r.Environment.ID))
		if err != nil {
			return Environment{}, err
		}
		workspaceID = current.WorkspaceID
		owner = current.OwnerUserID
		oldRuntimeImageID = current.RuntimeImageID
		if !canManageEnvironmentRecord(p, current) {
			return Environment{}, ErrForbidden
		}
	}
	if owner != "" {
		if p.SubjectID == "" || p.IsService() || p.SubjectID != owner {
			return Environment{}, ErrForbidden
		}
	} else if !canManageEnvironment(p, workspaceID) {
		return Environment{}, ErrForbidden
	}
	r.Environment.WorkspaceID = workspaceID
	r.Environment.OwnerUserID = owner
	name := strings.TrimSpace(r.Environment.Name)
	desc := strings.TrimSpace(r.Environment.Description)
	instructions := strings.TrimSpace(r.Environment.Instructions)
	if name == "" || len(name) > 80 || len(desc) > 500 || len(instructions) > MaxInstructions {
		return Environment{}, ErrInvalid
	}
	capabilities, err := s.resolveCapabilities(ctx, p, workspaceID, r.Environment.Capabilities)
	if err != nil {
		return Environment{}, err
	}
	if err = s.validateCapabilityNamespaces(ctx, p, workspaceID, capabilities); err != nil {
		return Environment{}, err
	}
	runtimeImageID, err := s.normalizeRuntimeImageID(ctx, oldRuntimeImageID, r.Environment.RuntimeImageID)
	if err != nil {
		return Environment{}, err
	}
	now := s.now().UTC()
	v := r.Environment
	v.Name = name
	v.Description = desc
	v.Instructions = instructions
	v.RuntimeImageID = runtimeImageID
	v.Capabilities = capabilities
	v.CapabilitiesConfigured = r.Environment.Capabilities != nil
	v.UpdatedBy = p.SubjectID
	v.UpdatedAt = now
	v.Revision = r.ExpectedRevision + 1
	if v.ID == "" {
		if owner != "" {
			v.ID = personalEnvironmentID(owner)
		} else {
			v.ID = uuid.NewString()
		}
		if r.ExpectedRevision != 0 {
			return Environment{}, ErrRevisionConflict
		}
		v.CreatedBy = p.SubjectID
		v.CreatedAt = now
	} else {
		old, err := s.repository.GetEnvironment(ctx, v.ID)
		if err != nil {
			return Environment{}, err
		}
		v.CreatedBy = old.CreatedBy
		v.CreatedAt = old.CreatedAt
		if r.Environment.Capabilities == nil {
			v.Capabilities = old.Capabilities
			v.CapabilitiesConfigured = old.CapabilitiesConfigured
		}
	}
	saved, err := s.repository.SaveEnvironment(ctx, v, r.ExpectedRevision)
	if err != nil {
		return Environment{}, err
	}
	return scoped(saved), nil
}

func (s *Service) normalizeRuntimeImageID(ctx context.Context, previous, next string) (string, error) {
	trimmed := strings.TrimSpace(next)
	if len(trimmed) > 128 {
		return "", ErrInvalid
	}
	if trimmed == "" || trimmed == previous || s.runtimeImageValidator == nil {
		return trimmed, nil
	}
	if err := s.runtimeImageValidator(ctx, trimmed); err != nil {
		return "", err
	}
	return trimmed, nil
}

// ResolveEnvironmentCapabilities returns the stored environment so consumers can
// freeze Revision together with the pinned Capabilities and Instructions.
func (s *Service) ResolveEnvironmentCapabilities(ctx context.Context, p iam.Principal, environmentID string) (Environment, error) {
	if p.SubjectID == "" {
		return Environment{}, ErrForbidden
	}
	environmentID = strings.TrimSpace(environmentID)
	if environmentID == "" {
		return Environment{}, ErrInvalid
	}
	v, err := s.repository.GetEnvironment(ctx, environmentID)
	if err != nil {
		return Environment{}, err
	}
	if !canReadEnvironment(p, v) {
		return Environment{}, ErrForbidden
	}
	return scoped(v), nil
}

// ResolveEnvironmentValues reads the named platform values of one Environment
// in clear text. It is the resolution path of a Cowork WorkNode environment
// variable declared as valueFromEnvironment: KEY. Keys that have no value in
// this Environment are returned as missing so the caller can fail admission
// with a structured reason instead of running with an empty variable.
// Reading cleartext is gated by canResolveValues, not by read visibility: an
// ordinary Workspace member may see the Environment but never its values.
func (s *Service) ResolveEnvironmentValues(ctx context.Context, p iam.Principal, environmentID string, keys []string) (map[string]string, []string, error) {
	env, wanted, err := s.prepareResolveEnvironmentValues(ctx, p, environmentID, keys)
	if err != nil || len(wanted) == 0 {
		return map[string]string{}, nil, err
	}
	values, missing, _, err := s.resolveValues(ctx, "", wanted, nil, env.ID, ArtifactRef{})
	if err != nil {
		return nil, nil, err
	}
	result := make(map[string]string, len(values))
	for key, value := range values {
		result[strings.TrimPrefix(key, "platform.")] = value
	}
	for i, key := range missing {
		missing[i] = strings.TrimPrefix(key, "platform.")
	}
	return result, missing, nil
}

func (s *Service) prepareResolveEnvironmentValues(ctx context.Context, p iam.Principal, environmentID string, keys []string) (Environment, []string, error) {
	if strings.TrimSpace(p.SubjectID) == "" {
		return Environment{}, nil, ErrForbidden
	}
	environmentID = strings.TrimSpace(environmentID)
	if environmentID == "" {
		return Environment{}, nil, ErrInvalid
	}
	environment, err := s.repository.GetEnvironment(ctx, environmentID)
	if err != nil {
		return Environment{}, nil, err
	}
	allowed, err := s.canResolveValues(ctx, p, environment)
	if err != nil {
		return Environment{}, nil, err
	}
	if !allowed {
		return Environment{}, nil, ErrForbidden
	}
	wanted := make([]string, 0, len(keys))
	seen := map[string]bool{}
	for _, key := range keys {
		key = strings.TrimSpace(key)
		if !keyPattern.MatchString(key) {
			return Environment{}, nil, ErrInvalid
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		wanted = append(wanted, key)
	}
	return environment, wanted, nil
}

func aad(e, u string, k ArtifactKind, a, key string) []byte {
	if u == "" {
		return legacyPlatformAAD(e, k, a, key)
	}
	return []byte("environment-config\x00" + e + "\x00" + u + "\x00" + string(k) + "\x00" + a + "\x00" + key)
}
func legacyPlatformAAD(e string, k ArtifactKind, a, key string) []byte {
	return []byte("environment-config\x00" + e + "\x00" + string(k) + "\x00" + a + "\x00" + key)
}
func (s *Service) unwrapValue(ctx context.Context, v SecretValue) ([]byte, error) {
	plain, err := s.cipher.Unwrap(ctx, v.KeyVersion, v.Ciphertext, aad(v.EnvironmentID, v.UserID, v.ArtifactKind, v.ArtifactID, v.Key))
	if err == nil || v.UserID != "" || v.ArtifactKind != "" {
		return plain, err
	}
	// Pre-user-scope platform values used the former global AAD. They remain
	// global and can be read during an in-place database upgrade; legacy
	// artifact values deliberately have no fallback because they lack an owner.
	return s.cipher.Unwrap(ctx, v.KeyVersion, v.Ciphertext, legacyPlatformAAD(v.EnvironmentID, v.ArtifactKind, v.ArtifactID, v.Key))
}
func (s *Service) SavePlatformValue(ctx context.Context, p iam.Principal, r SaveValueRequest) (ValueStatus, error) {
	environment, err := s.repository.GetEnvironment(ctx, strings.TrimSpace(r.EnvironmentID))
	if err != nil {
		return ValueStatus{}, err
	}
	if !canManageEnvironmentRecord(p, environment) {
		return ValueStatus{}, ErrForbidden
	}
	r.ArtifactKind = ""
	r.ArtifactID = ""
	return s.saveValue(ctx, p, r)
}
func (s *Service) SaveArtifactValue(ctx context.Context, p iam.Principal, r SaveValueRequest) (ValueStatus, error) {
	if strings.TrimSpace(p.SubjectID) == "" {
		return ValueStatus{}, ErrForbidden
	}
	a, err := ref(r.ArtifactKind, r.ArtifactID, r.ArtifactVersion, r.WorkspaceID)
	if err != nil {
		return ValueStatus{}, err
	}
	if err = s.authorizer.AuthorizeArtifact(ctx, p, a, ActionConfigure); err != nil {
		return ValueStatus{}, ErrForbidden
	}
	a.WorkspaceID = ""
	template, userScoped, err := s.template(ctx, p, a)
	if err != nil {
		return ValueStatus{}, err
	}
	if !slices.Contains(template.OwnKeys, strings.TrimSpace(r.Key)) {
		return ValueStatus{}, ErrInvalid
	}
	return s.saveValueForUser(ctx, p, r, userScoped)
}
func (s *Service) saveValue(ctx context.Context, p iam.Principal, r SaveValueRequest) (ValueStatus, error) {
	return s.saveValueForUser(ctx, p, r, false)
}
func (s *Service) saveValueForUser(ctx context.Context, p iam.Principal, r SaveValueRequest, userScoped bool) (ValueStatus, error) {
	r.EnvironmentID = strings.TrimSpace(r.EnvironmentID)
	r.Key = strings.TrimSpace(r.Key)
	if r.EnvironmentID == "" || !keyPattern.MatchString(r.Key) || r.Value == "" || len(r.Value) > 65536 {
		return ValueStatus{}, ErrInvalid
	}
	environment, err := s.repository.GetEnvironment(ctx, r.EnvironmentID)
	if err != nil {
		return ValueStatus{}, err
	}
	if !canReadEnvironment(p, environment) {
		return ValueStatus{}, ErrForbidden
	}
	userID := ""
	if userScoped {
		userID = p.SubjectID
	}
	wrapped, err := s.cipher.Wrap(ctx, []byte(r.Value), aad(r.EnvironmentID, userID, r.ArtifactKind, r.ArtifactID, r.Key))
	if err != nil {
		return ValueStatus{}, err
	}
	now := s.now().UTC()
	v := SecretValue{EnvironmentID: r.EnvironmentID, UserID: userID, ArtifactKind: r.ArtifactKind, ArtifactID: r.ArtifactID, Key: r.Key, Ciphertext: wrapped, KeyVersion: s.cipher.Version(), Revision: r.ExpectedRevision + 1, UpdatedBy: p.SubjectID, UpdatedAt: now}
	saved, err := s.repository.SaveValue(ctx, v, r.ExpectedRevision)
	if err != nil {
		return ValueStatus{}, err
	}
	return ValueStatus{Key: saved.Key, Configured: true, Revision: saved.Revision, UpdatedAt: saved.UpdatedAt}, nil
}
func statuses(keys []string, values []SecretValue) []ValueStatus {
	by := map[string]SecretValue{}
	for _, v := range values {
		by[v.Key] = v
	}
	out := make([]ValueStatus, 0, len(keys))
	for _, k := range keys {
		v, ok := by[k]
		out = append(out, ValueStatus{Key: k, Configured: ok, Revision: v.Revision, UpdatedAt: v.UpdatedAt})
	}
	return out
}
func (s *Service) ListPlatformValues(ctx context.Context, p iam.Principal, e string) ([]ValueStatus, error) {
	environment, err := s.repository.GetEnvironment(ctx, strings.TrimSpace(e))
	if err != nil {
		return nil, err
	}
	if !canManageEnvironmentRecord(p, environment) {
		return nil, ErrForbidden
	}
	v, err := s.repository.ListValues(ctx, e, "", "", "")
	if err != nil {
		return nil, err
	}
	keys := make([]string, len(v))
	for i := range v {
		keys[i] = v[i].Key
	}
	return statuses(keys, v), nil
}
func (s *Service) ListArtifactValues(ctx context.Context, p iam.Principal, k ArtifactKind, id, version, workspaceID, e string) ([]ValueStatus, error) {
	if strings.TrimSpace(p.SubjectID) == "" {
		return nil, ErrForbidden
	}
	a, err := ref(k, id, version, workspaceID)
	if err != nil {
		return nil, err
	}
	if err = s.authorizer.AuthorizeArtifact(ctx, p, a, ActionConfigure); err != nil {
		return nil, ErrForbidden
	}
	a.WorkspaceID = ""
	t, userScoped, err := s.template(ctx, p, a)
	if err != nil {
		return nil, err
	}
	userID := ""
	if userScoped {
		userID = p.SubjectID
	}
	v, err := s.repository.ListValues(ctx, e, userID, k, id)
	if err != nil {
		return nil, err
	}
	return statuses(t.OwnKeys, v), nil
}
func normalizeKeys(values []string) ([]string, error) {
	seen := map[string]bool{}
	out := make([]string, 0, len(values))
	for _, raw := range values {
		k := strings.TrimSpace(raw)
		if !keyPattern.MatchString(k) || seen[k] {
			return nil, ErrInvalid
		}
		seen[k] = true
		out = append(out, k)
	}
	sort.Strings(out)
	return out, nil
}
func (s *Service) SaveTemplate(ctx context.Context, p iam.Principal, r SaveTemplateRequest) (Template, error) {
	a, err := ref(r.ArtifactKind, r.ArtifactID, r.ArtifactVersion, r.WorkspaceID)
	if err != nil {
		return Template{}, err
	}
	if err = s.authorizer.AuthorizeArtifact(ctx, p, a, ActionManage); err != nil {
		return Template{}, ErrForbidden
	}
	a.WorkspaceID = ""
	r.PlatformKeys = bindingPlatformKeys(r.Content, r.PlatformKeys)
	pk, err := normalizeKeys(r.PlatformKeys)
	if err != nil {
		return Template{}, err
	}
	ok, err := normalizeKeys(r.OwnKeys)
	if err != nil {
		return Template{}, err
	}
	if len(r.Content) == 0 || !json.Valid(r.Content) {
		return Template{}, ErrInvalid
	}
	var content any
	if json.Unmarshal(r.Content, &content) != nil {
		return Template{}, ErrInvalid
	}
	if !validObjectKeys(content) {
		return Template{}, ErrInvalid
	}
	normalized, _ := json.Marshal(content)
	if a.Kind == ArtifactMCP && !legacyMCPOAuthOnly(normalized) {
		return Template{}, ErrInvalid
	}
	if !placeholdersMatch(normalized, pk, ok) {
		return Template{}, ErrInvalid
	}
	if a.Kind == ArtifactAgent && !validAddressVariables(content) {
		return Template{}, ErrInvalid
	}
	now := s.now().UTC()
	v := Template{Artifact: a, Content: normalized, PlatformKeys: pk, OwnKeys: ok, Revision: r.ExpectedRevision + 1, UpdatedBy: p.SubjectID, UpdatedAt: now}
	return s.repository.SaveTemplate(ctx, v, r.ExpectedRevision)
}

// addressVariables is a reserved, value-carrying bridge for a locked Agent
// Card URL template. Canonical same-name mappings prevent a configuration
// template from redirecting credentials to an unrelated literal or variable.
func validAddressVariables(content any) bool {
	object, ok := content.(map[string]any)
	if !ok {
		return false
	}
	raw, exists := object["addressVariables"]
	if !exists {
		return true
	}
	variables, ok := raw.(map[string]any)
	if !ok || len(variables) == 0 || len(variables) > 32 {
		return false
	}
	for name, rawValue := range variables {
		value, ok := rawValue.(string)
		namespace, key, separated := strings.Cut(name, ".")
		if !ok || !separated || (namespace != "platform" && namespace != "artifact") || !keyPattern.MatchString(key) || value != "{{"+name+"}}" {
			return false
		}
	}
	return true
}
func (s *Service) GetTemplate(ctx context.Context, p iam.Principal, k ArtifactKind, id, version, workspaceID string) (Template, error) {
	a, err := ref(k, id, version, workspaceID)
	if err != nil {
		return Template{}, err
	}
	if err = s.authorizer.AuthorizeArtifact(ctx, p, a, ActionRead); err != nil {
		return Template{}, ErrForbidden
	}
	a.WorkspaceID = ""
	template, _, err := s.template(ctx, p, a)
	return template, err
}
func digestRelease(t Template, version string) string {
	body, _ := json.Marshal(struct {
		A    ArtifactRef
		V    string
		C    json.RawMessage
		P, O []string
	}{t.Artifact, version, t.Content, t.PlatformKeys, t.OwnKeys})
	d := sha256.Sum256(body)
	return hex.EncodeToString(d[:])
}
func (s *Service) Publish(ctx context.Context, p iam.Principal, r PublishRequest) (Release, error) {
	a, err := ref(r.ArtifactKind, r.ArtifactID, r.ArtifactVersion, r.WorkspaceID)
	if err != nil || a.Version == "draft" || strings.TrimSpace(r.Version) == "" {
		return Release{}, ErrInvalid
	}
	if err = s.authorizer.AuthorizeArtifact(ctx, p, a, ActionManage); err != nil {
		return Release{}, ErrForbidden
	}
	a.WorkspaceID = ""
	t, err := s.repository.GetTemplate(ctx, a)
	if err != nil {
		return Release{}, err
	}
	if a.Kind == ArtifactMCP && !legacyMCPOAuthOnly(t.Content) {
		return Release{}, ErrInvalid
	}
	if t.Revision != r.ExpectedRevision {
		return Release{}, ErrRevisionConflict
	}
	if a.Kind == ArtifactAgent && !validAgentAddressVariableContent(t.Content) {
		return Release{}, ErrInvalid
	}
	now := s.now().UTC()
	v := Release{Artifact: a, Version: strings.TrimSpace(r.Version), Content: t.Content, PlatformKeys: t.PlatformKeys, OwnKeys: t.OwnKeys, Digest: digestRelease(t, r.Version), PublishedBy: p.SubjectID, PublishedAt: now}
	return s.repository.SaveRelease(ctx, v)
}
func (s *Service) ListReleases(ctx context.Context, p iam.Principal, k ArtifactKind, id, version, workspaceID string) ([]Release, error) {
	a, err := ref(k, id, version, workspaceID)
	if err != nil {
		return nil, err
	}
	if err = s.authorizer.AuthorizeArtifact(ctx, p, a, ActionRead); err != nil {
		return nil, ErrForbidden
	}
	a.WorkspaceID = ""
	if a.Kind == ArtifactMCP && s.mcpSource != nil {
		if values, sourceErr := s.mcpSource.ListMCPReleases(ctx, p, a); sourceErr == nil {
			return values, nil
		} else if !errors.Is(sourceErr, ErrNotFound) {
			return nil, sourceErr
		}
	}
	return s.repository.ListReleases(ctx, a)
}
func (s *Service) Preview(ctx context.Context, p iam.Principal, r ResolveRequest) (Preview, error) {
	if strings.TrimSpace(p.SubjectID) == "" {
		return Preview{}, ErrForbidden
	}
	a, err := ref(r.ArtifactKind, r.ArtifactID, r.ArtifactVersion, r.WorkspaceID)
	if err != nil {
		return Preview{}, err
	}
	if err = s.authorizer.AuthorizeArtifact(ctx, p, a, ActionConfigure); err != nil {
		return Preview{}, ErrForbidden
	}
	if _, err := s.authorizeEnvironmentUse(ctx, p, r.EnvironmentID, r.WorkspaceID); err != nil {
		return Preview{}, err
	}
	a.WorkspaceID = ""
	var t Template
	var userScoped bool
	if r.TemplateVersion == "" {
		t, userScoped, err = s.template(ctx, p, a)
	} else {
		var release Release
		release, userScoped, err = s.release(ctx, p, a, r.TemplateVersion)
		t = Template{Content: release.Content, PlatformKeys: release.PlatformKeys, OwnKeys: release.OwnKeys}
	}
	if err != nil {
		return Preview{}, err
	}
	userID := ""
	if userScoped {
		userID = p.SubjectID
	}
	values, missing, frozen, err := s.resolveValues(ctx, userID, bindingPlatformKeys(t.Content, t.PlatformKeys), t.OwnKeys, r.EnvironmentID, a)
	if err != nil {
		return Preview{}, err
	}
	_ = frozen
	masked := map[string]string{}
	for k := range values {
		masked[k] = "••••••••"
	}
	rendered, err := render(t.Content, masked)
	return Preview{RenderedContent: rendered, MissingKeys: missing, Ready: len(missing) == 0}, err
}
func (s *Service) ResolveForUse(ctx context.Context, p iam.Principal, r ResolveRequest) (UseSnapshot, error) {
	a, err := ref(r.ArtifactKind, r.ArtifactID, r.ArtifactVersion, r.WorkspaceID)
	if err != nil || r.TemplateVersion == "" || r.EnvironmentID == "" {
		return UseSnapshot{}, ErrInvalid
	}
	if strings.TrimSpace(p.SubjectID) == "" {
		return UseSnapshot{}, ErrForbidden
	}
	// 资产授权不包含环境授权；新解析和缓存重放都不能跨越任务工作区读取环境凭据。
	environment, err := s.GetEnvironment(ctx, p, r.EnvironmentID)
	if err != nil {
		return UseSnapshot{}, err
	}
	if r.WorkspaceID != "" && environment.WorkspaceID != "" && environment.WorkspaceID != r.WorkspaceID {
		return UseSnapshot{}, ErrForbidden
	}
	if err = s.authorizer.AuthorizeArtifact(ctx, p, a, ActionUse); err != nil {
		return UseSnapshot{}, ErrForbidden
	}
	a.WorkspaceID = ""
	use := strings.TrimSpace(r.UseID)
	if use == "" {
		use = uuid.NewString()
	}
	currentTemplate := r.TemplateVersion == "current"
	if old, e := s.repository.GetSnapshotByUseID(ctx, p.SubjectID, use); e == nil {
		if old.Artifact != a || old.EnvironmentID != r.EnvironmentID || !currentTemplate && old.TemplateVersion != r.TemplateVersion {
			return UseSnapshot{}, ErrRevisionConflict
		}
		return s.materializeSnapshot(ctx, p, old)
	} else if !errors.Is(e, ErrNotFound) {
		return UseSnapshot{}, e
	}
	rel, userScoped, err := s.release(ctx, p, a, r.TemplateVersion)
	if err != nil {
		return UseSnapshot{}, err
	}
	if currentTemplate {
		// 选择器可以引用 current；执行快照另存精确模板版本，重放不会跟随之后的编辑。
		r.TemplateVersion = rel.Version
	}
	if a.Kind == ArtifactAgent && !validAgentAddressVariableContent(rel.Content) {
		return UseSnapshot{}, ErrInvalid
	}
	userID := ""
	if userScoped {
		userID = p.SubjectID
	}
	values, missing, frozen, err := s.resolveValuesWithLegacy(ctx, userID, bindingPlatformKeys(rel.Content, rel.PlatformKeys), rel.OwnKeys, r.EnvironmentID, r.LegacyEnvironmentID, a)
	if err != nil {
		return UseSnapshot{}, err
	}
	if len(missing) > 0 {
		return UseSnapshot{}, &MissingKeysError{Keys: missing}
	}
	rendered, err := render(rel.Content, values)
	if err != nil {
		return UseSnapshot{}, err
	}
	d := sha256.Sum256(append(append([]byte(rel.Digest), 0), rendered...))
	snap := UseSnapshot{ID: uuid.NewString(), UseID: use, Artifact: a, TemplateVersion: rel.Version, EnvironmentID: r.EnvironmentID, RenderedContent: rendered, Values: values, FrozenValues: frozen, Digest: hex.EncodeToString(d[:]), CreatedBy: p.SubjectID, CreatedAt: s.now().UTC()}
	saved, err := s.repository.SaveSnapshot(ctx, snap)
	if err != nil {
		return UseSnapshot{}, err
	}
	if saved.Artifact != a || saved.EnvironmentID != r.EnvironmentID || saved.TemplateVersion != r.TemplateVersion {
		return UseSnapshot{}, ErrRevisionConflict
	}
	return s.materializeSnapshot(ctx, p, saved)
}
func (s *Service) materializeSnapshot(ctx context.Context, p iam.Principal, v UseSnapshot) (UseSnapshot, error) {
	rel, _, err := s.release(ctx, p, v.Artifact, v.TemplateVersion)
	if err != nil {
		return UseSnapshot{}, err
	}
	if v.Artifact.Kind == ArtifactAgent && !validAgentAddressVariableContent(rel.Content) {
		return UseSnapshot{}, ErrInvalid
	}
	values, err := s.snapshotValues(ctx, v.FrozenValues)
	if err != nil {
		return UseSnapshot{}, err
	}
	v.RenderedContent, err = render(rel.Content, values)
	masked := make(map[string]string, len(values))
	for key := range values {
		masked[key] = "••••••••"
	}
	v.MaskedRenderedContent, err = render(rel.Content, masked)
	v.Values = values
	return v, err
}

func validAgentAddressVariableContent(content json.RawMessage) bool {
	var decoded any
	return json.Unmarshal(content, &decoded) == nil && validAddressVariables(decoded)
}
func (s *Service) resolveValues(ctx context.Context, userID string, pk, ok []string, e string, a ArtifactRef) (map[string]string, []string, []SecretValue, error) {
	return s.resolveValuesWithLegacy(ctx, userID, pk, ok, e, "", a)
}

func (s *Service) resolveValuesWithLegacy(ctx context.Context, userID string, pk, ok []string, e, legacyEnvironment string, a ArtifactRef) (map[string]string, []string, []SecretValue, error) {
	legacy := e
	if legacyEnvironment != "" {
		legacy = legacyEnvironment
	}
	frozen, missing, err := s.repository.LoadValues(ctx, legacy, userID, a, nil, ok)
	if err != nil {
		return nil, nil, nil, err
	}
	values := map[string]string{}
	for _, v := range frozen {
		plain, err := s.unwrapValue(ctx, v)
		if err != nil {
			return nil, nil, nil, err
		}
		values["artifact."+v.Key] = string(plain)
	}
	variables, absent, records, err := s.resolveTypedValues(ctx, e, pk)
	if err != nil {
		return nil, nil, nil, err
	}
	maps.Copy(values, variables)
	return values, append(missing, absent...), append(frozen, records...), nil
}

func validObjectKeys(value any) bool {
	switch item := value.(type) {
	case map[string]any:
		for key, nested := range item {
			if strings.Contains(key, "{{") || !validObjectKeys(nested) {
				return false
			}
		}
	case []any:
		for _, nested := range item {
			if !validObjectKeys(nested) {
				return false
			}
		}
	}
	return true
}

func placeholdersMatch(content []byte, platform, own []string) bool {
	want := map[string]bool{}
	for _, k := range platform {
		want["platform."+k] = true
	}
	for _, k := range own {
		want["artifact."+k] = true
	}
	refs, err := artifacttemplate.BindingReferencesJSON(content)
	if err != nil {
		return false
	}
	found := map[string]bool{}
	for _, name := range refs {
		if key, ok := strings.CutPrefix(name, "env."); ok {
			name = "platform." + key
		}
		if name == "." {
			continue
		}
		if !want[name] {
			return false
		}
		found[name] = true
	}
	if len(found) != len(want) {
		return false
	}
	for k := range want {
		if !found[k] {
			return false
		}
	}
	return true
}
func render(content json.RawMessage, values map[string]string) (json.RawMessage, error) {
	context := map[string]map[string]string{"platform": {}, "artifact": {}}
	for name, value := range values {
		namespace, key, ok := strings.Cut(name, ".")
		if !ok || context[namespace] == nil {
			return nil, ErrInvalid
		}
		context[namespace][key] = value
	}
	encoded, err := json.Marshal(context)
	if err != nil {
		return nil, ErrInvalid
	}
	env := map[string]string{}
	for name, value := range values {
		if key, ok := strings.CutPrefix(name, "platform."); ok {
			env[key] = value
		}
	}
	rendered, err := artifacttemplate.JSONWithBindings(content, encoded, env)
	if err != nil {
		return nil, ErrInvalid
	}
	return compileParameterBindings(rendered)
}
