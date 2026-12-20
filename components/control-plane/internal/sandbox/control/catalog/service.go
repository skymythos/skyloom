package sandboxcatalog

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type Service struct {
	repository           Repository
	now                  func() time.Time
	tokenKey             []byte
	mu                   sync.RWMutex
	witness              AllocationWitness
	connectionFactsReady bool
}

func New(repository Repository) (*Service, error) {
	if repository == nil {
		return nil, ErrInvalid
	}
	return &Service{repository: repository, now: time.Now}, nil
}

// SetTokenKey 安装连接 Token 的加密密钥。密钥本身不写入目录。
// 空密钥仍可安装，外部实例随后会因无法封装 Token 而拒绝保存。
func (s *Service) SetTokenKey(key []byte) error {
	if s == nil {
		return ErrInvalid
	}
	s.tokenKey = append([]byte(nil), key...)
	return nil
}

// SetAllocationWitness 安装冻结实例完整性证明。未安装或读取失败时，水位保持 unknown。
func (s *Service) SetAllocationWitness(witness AllocationWitness) error {
	if s == nil {
		return ErrInvalid
	}
	s.mu.Lock()
	s.witness = witness
	s.mu.Unlock()
	return nil
}

func (s *Service) ListDefinitions(ctx context.Context, principal identity.Principal) ([]ProviderDefinition, error) {
	if !principal.HasRole(identity.RoleSystemAdmin) {
		return nil, ErrForbidden
	}
	return s.repository.ListDefinitions(ctx)
}

type SaveDefinitionRequest struct {
	Definition       ProviderDefinition `json:"definition"`
	ExpectedRevision uint64             `json:"expectedRevision"`
}

func (s *Service) SaveDefinition(ctx context.Context, principal identity.Principal, request SaveDefinitionRequest) (ProviderDefinition, error) {
	if !principal.HasRole(identity.RoleSystemAdmin) {
		return ProviderDefinition{}, ErrForbidden
	}
	value := canonicalDefinition(request.Definition)
	value.Revision = 0
	value.UpdatedBy = principal.SubjectID
	value.UpdatedAt = s.now().UTC()
	if value.Validate() != nil {
		return ProviderDefinition{}, ErrInvalid
	}
	return s.repository.SaveDefinition(ctx, value, request.ExpectedRevision)
}

func (s *Service) ListInstances(ctx context.Context, principal identity.Principal) ([]ProviderInstance, error) {
	if !principal.HasRole(identity.RoleSystemAdmin) {
		return nil, ErrForbidden
	}
	return s.listInstances(ctx)
}

// ListInstancesInternal 供进程内运行配置读取目录，不经过管理员鉴权。
func (s *Service) ListInstancesInternal(ctx context.Context) ([]ProviderInstance, error) {
	return s.listInstances(ctx)
}

func (s *Service) listInstances(ctx context.Context) ([]ProviderInstance, error) {
	values, err := s.repository.ListInstances(ctx)
	if err != nil {
		return nil, err
	}
	return s.decorate(ctx, values), nil
}

type SaveInstanceRequest struct {
	Instance              ProviderInstance `json:"instance"`
	ExpectedRevision      uint64           `json:"expectedRevision"`
	ConnectionToken       string           `json:"connectionToken,omitempty"`
	RequireResourceBudget bool             `json:"-"`
}

func (s *Service) SaveInstance(ctx context.Context, principal identity.Principal, request SaveInstanceRequest) (ProviderInstance, error) {
	if !principal.HasRole(identity.RoleSystemAdmin) {
		return ProviderInstance{}, ErrForbidden
	}
	value := canonicalInstance(request.Instance)
	value.Revision = 0
	value.UpdatedBy = principal.SubjectID
	value.UpdatedAt = s.now().UTC()
	value.ConnectionTokenConfigured = false
	value.AllocationStatus = ""
	value.AllocatedCPUMillis = 0
	value.AllocatedMemoryMiB = 0
	value.ConnectionStatus = ConnectionRegistered
	value.SupportsPersistentWorkspace = false
	if strings.TrimSpace(value.ID) == "" {
		if request.ExpectedRevision != 0 {
			return ProviderInstance{}, ErrInvalid
		}
		generated, err := newClusterID()
		if err != nil {
			return ProviderInstance{}, err
		}
		value.ID = generated
	}
	if request.ExpectedRevision > 0 {
		current, err := s.repository.GetInstance(ctx, value.ID)
		if err != nil {
			return ProviderInstance{}, err
		}
		if current.Revision != request.ExpectedRevision {
			return ProviderInstance{}, ErrRevisionConflict
		}
		value.CredentialRef = current.CredentialRef
		value.ConnectionTokenCipher = current.ConnectionTokenCipher
		if value.Region == "" {
			value.Region = current.Region
		}
		if validConnectionStatus(current.ConnectionStatus) {
			value.ConnectionStatus = current.ConnectionStatus
		}
	}
	if request.RequireResourceBudget && strings.TrimSpace(value.Name) == "" {
		return ProviderInstance{}, ErrInvalid
	}
	token := strings.TrimSpace(request.ConnectionToken)
	if token != "" {
		sealed, err := sealConnectionToken(s.tokenKey, value.ID, token)
		if err != nil {
			return ProviderInstance{}, ErrInvalid
		}
		value.ConnectionTokenCipher = sealed
	}
	if !builtinEndpoint(value.Endpoint) && value.ConnectionTokenCipher == "" {
		return ProviderInstance{}, ErrInvalid
	}
	if request.RequireResourceBudget && (value.CPUBudgetMillis <= 0 || value.MemoryBudgetMiB <= 0) {
		return ProviderInstance{}, ErrInvalid
	}
	if value.Validate() != nil {
		return ProviderInstance{}, ErrInvalid
	}
	definition, err := s.repository.GetDefinition(ctx, value.ProviderID)
	if err != nil {
		return ProviderInstance{}, ErrInvalid
	}
	if !subset(value.ProtocolVersions, definition.ProtocolVersions) || !featureSubset(value.Features, definition.Features) || !kindSubset(value.ArtifactKinds, definition.ArtifactKinds) || !subset(value.Platforms, definition.Platforms) {
		return ProviderInstance{}, ErrInvalid
	}
	saved, err := s.repository.SaveInstance(ctx, value, request.ExpectedRevision)
	if err != nil {
		return ProviderInstance{}, err
	}
	decorated := s.decorate(ctx, []ProviderInstance{saved})
	return decorated[0], nil
}

// OpenConnectionToken 只给进程内外部 Provider 连接使用。调用方不得记录返回值。
func (s *Service) OpenConnectionToken(ctx context.Context, instanceID string) (string, error) {
	instance, err := s.repository.GetInstance(ctx, strings.TrimSpace(instanceID))
	if err != nil {
		return "", err
	}
	if builtinEndpoint(instance.Endpoint) {
		return "", nil
	}
	if instance.ConnectionTokenCipher == "" {
		return "", ErrInvalid
	}
	token, err := openConnectionToken(s.tokenKey, instance.ID, instance.ConnectionTokenCipher)
	if err != nil {
		return "", ErrInvalid
	}
	return token, nil
}

// NoteConnectionFacts 用本次真实适配器初始化结果覆写连接状态。失败时页面继续看到 unknown。
func (s *Service) NoteConnectionFacts(ctx context.Context, mountedIDs []string) error {
	if err := s.repository.SetConnectionStatuses(ctx, mountedIDs); err != nil {
		s.mu.Lock()
		s.connectionFactsReady = false
		s.mu.Unlock()
		return err
	}
	s.mu.Lock()
	s.connectionFactsReady = true
	s.mu.Unlock()
	return nil
}

// RecordReservation 按唯一实例身份写入冻结资源。重复记录覆盖同一行，不累加。
func (s *Service) RecordReservation(ctx context.Context, instanceID, identity string, cpuMillis, memoryMiB int64) error {
	instanceID, identity = strings.TrimSpace(instanceID), strings.TrimSpace(identity)
	if !validID(instanceID) || identity == "" || cpuMillis < 0 || memoryMiB < 0 {
		return ErrInvalid
	}
	return s.repository.UpsertReservation(ctx, ResourceReservation{ProviderInstanceID: instanceID, Identity: identity, CPUMillis: cpuMillis, MemoryMiB: memoryMiB, Released: false, UpdatedAt: s.now().UTC()})
}

// ReleaseReservation 保留账本行并标记释放，使后续汇总显示为已记录的 0，而不是未知。
func (s *Service) ReleaseReservation(ctx context.Context, instanceID, identity string) error {
	instanceID, identity = strings.TrimSpace(instanceID), strings.TrimSpace(identity)
	if !validID(instanceID) || identity == "" {
		return ErrInvalid
	}
	current, err := s.repository.ListReservations(ctx)
	if err != nil {
		return err
	}
	var matched ResourceReservation
	found := false
	for _, row := range current {
		if row.ProviderInstanceID == instanceID && row.Identity == identity {
			matched = row
			found = true
			break
		}
	}
	if !found {
		matched = ResourceReservation{ProviderInstanceID: instanceID, Identity: identity}
	}
	matched.Released = true
	matched.UpdatedAt = s.now().UTC()
	return s.repository.UpsertReservation(ctx, matched)
}

func (s *Service) decorate(ctx context.Context, values []ProviderInstance) []ProviderInstance {
	totals, proven, incomplete := s.allocationFacts(ctx)
	s.mu.RLock()
	factsReady := s.connectionFactsReady
	s.mu.RUnlock()
	for index := range values {
		item := &values[index]
		item.ConnectionTokenConfigured = item.ConnectionTokenCipher != ""
		item.ConnectionTokenCipher = ""
		item.CredentialRef = ""
		item.SupportsPersistentWorkspace = supportsPersistentWorkspace(item.ProviderID, item.Endpoint)
		if !factsReady || !validConnectionStatus(item.ConnectionStatus) {
			item.ConnectionStatus = ConnectionUnknown
		}
		if !proven || incomplete[item.ID] {
			item.AllocationStatus = "unknown"
			item.AllocatedCPUMillis = 0
			item.AllocatedMemoryMiB = 0
			continue
		}
		item.AllocationStatus = "recorded"
		item.AllocatedCPUMillis = totals[item.ID].cpu
		item.AllocatedMemoryMiB = totals[item.ID].memory
	}
	return values
}

// allocationFacts 只在 witness 能证明每个仍占用容量的冻结身份都有账本时标记 recorded。
// 缺行或数量与冻结 witness 不一致时，用可证明的非负冻结 requests 覆盖；数量为负时，
// 已有账本也不能把该集群标成 recorded。
func (s *Service) allocationFacts(ctx context.Context) (map[string]allocationTally, bool, map[string]bool) {
	s.mu.RLock()
	witness := s.witness
	s.mu.RUnlock()
	rows, err := s.repository.ListReservations(ctx)
	if err != nil || witness == nil {
		return nil, false, nil
	}
	active, err := witness.ListActiveAllocations(ctx)
	if err != nil {
		return nil, false, nil
	}
	for _, item := range active {
		if item.Unattributed || strings.TrimSpace(item.ProviderInstanceID) == "" || strings.TrimSpace(item.Identity) == "" {
			return nil, false, nil
		}
	}
	incomplete, changed := s.repairReservations(ctx, rows, active)
	if changed {
		rows, err = s.repository.ListReservations(ctx)
		if err != nil {
			return nil, false, nil
		}
	}
	return tallyReservations(rows), true, incomplete
}

func newClusterID() (string, error) {
	buf := make([]byte, 6)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return "c" + hex.EncodeToString(buf), nil
}

type PublishTemplateRequest struct {
	Template TemplateRelease `json:"template"`
}

func (s *Service) PublishTemplate(ctx context.Context, principal identity.Principal, request PublishTemplateRequest) (TemplateRelease, error) {
	if !principal.HasRole(identity.RoleSystemAdmin) {
		return TemplateRelease{}, ErrForbidden
	}
	value := canonicalTemplate(request.Template)
	value.PublishedBy = principal.SubjectID
	value.PublishedAt = s.now().UTC()
	definition, err := s.repository.GetDefinition(ctx, value.ProviderID)
	if err != nil {
		return TemplateRelease{}, ErrInvalid
	}
	if value.Validate() != nil || !contains(definition.ArtifactKinds, value.Artifact.Kind) || !contains(definition.Platforms, value.Artifact.Platform) || !featureSubset(value.RequiredFeatures, definition.Features) {
		return TemplateRelease{}, ErrInvalid
	}
	return s.repository.PublishTemplate(ctx, value)
}

func (s *Service) GetPolicy(ctx context.Context, principal identity.Principal, workspaceID string) (WorkspacePolicy, error) {
	if !principal.CanAccessWorkspace(workspaceID) && !principal.HasRole(identity.RoleSystemAdmin) {
		return WorkspacePolicy{}, ErrForbidden
	}
	return s.repository.GetPolicy(ctx, workspaceID)
}

type SavePolicyRequest struct {
	Policy           WorkspacePolicy `json:"policy"`
	ExpectedRevision uint64          `json:"expectedRevision"`
}

func (s *Service) SavePolicy(ctx context.Context, principal identity.Principal, request SavePolicyRequest) (WorkspacePolicy, error) {
	if !canManageWorkspace(principal, request.Policy.WorkspaceID) {
		return WorkspacePolicy{}, ErrForbidden
	}
	value := canonicalPolicy(request.Policy)
	value.Revision = 0
	value.UpdatedBy = principal.SubjectID
	value.UpdatedAt = s.now().UTC()
	if value.Validate() != nil {
		return WorkspacePolicy{}, ErrInvalid
	}
	for _, id := range value.AllowedInstances {
		if _, err := s.repository.GetInstance(ctx, id); err != nil {
			return WorkspacePolicy{}, ErrInvalid
		}
	}
	for _, ref := range value.AllowedTemplates {
		if _, err := s.repository.GetTemplate(ctx, ref); err != nil {
			return WorkspacePolicy{}, ErrInvalid
		}
	}
	return s.repository.SavePolicy(ctx, value, request.ExpectedRevision)
}

// Resolve is the Task Preflight matcher. It has no user-level authorization
// because the caller already owns the authenticated Task creation boundary;
// WorkspacePolicy is still mandatory and remains the authority for candidates.
func (s *Service) Resolve(ctx context.Context, request MatchRequest) (Selection, error) {
	return s.resolve(ctx, request, false)
}

// ResolveConfiguredRuntime matches an immutable template derived by the server
// from the authorized effective Runtime configuration. That configuration owns
// the image choice; a stale catalog template allow-list must not pin it to a
// previous deployment. All instance and capability constraints still apply.
// This is deliberately separate from Resolve: HTTP catalog requests must never
// select this authority through a client-supplied field.
func (s *Service) ResolveConfiguredRuntime(ctx context.Context, request MatchRequest, template TemplateRef) (Selection, error) {
	if !validTemplateRef(template) {
		return Selection{}, ErrInvalid
	}
	request.Template = template
	return s.resolve(ctx, request, true)
}

func (s *Service) resolve(ctx context.Context, request MatchRequest, configuredRuntime bool) (Selection, error) {
	if !validID(request.WorkspaceID) || request.Platform != "" && !platformPattern.MatchString(request.Platform) || !validFeatures(request.RequiredFeatures) {
		return Selection{}, ErrInvalid
	}
	policy, err := s.repository.GetPolicy(ctx, request.WorkspaceID)
	if err != nil {
		return Selection{}, err
	}
	ref := request.Template
	if ref.ID == "" {
		ref = policy.DefaultTemplate
	}
	if !validTemplateRef(ref) || !configuredRuntime && !containsTemplate(policy.AllowedTemplates, ref) {
		return Selection{}, ErrNoMatch
	}
	template, err := s.repository.GetTemplate(ctx, ref)
	if err != nil {
		return Selection{}, ErrNoMatch
	}
	platform := strings.TrimSpace(request.Platform)
	if platform == "" {
		platform = template.Artifact.Platform
	}
	if !contains(template.Platforms, platform) || template.Artifact.Platform != platform {
		return Selection{}, ErrNoMatch
	}
	required := mergeFeatures(policy.RequiredFeatures, template.RequiredFeatures, request.RequiredFeatures)
	instanceID := strings.TrimSpace(request.InstanceID)
	// 平台运行配置点名的集群不受 Workspace 允许列表限制。Workspace 身份授权仍在创建入口。
	platformChosen := configuredRuntime && instanceID != ""
	if instanceID != "" && !platformChosen && !contains(policy.AllowedInstances, instanceID) {
		return Selection{}, ErrNoMatch
	}
	instances, err := s.repository.ListInstances(ctx)
	if err != nil {
		return Selection{}, err
	}
	candidates := make([]ProviderInstance, 0, len(instances))
	for _, instance := range instances {
		if (!platformChosen && !contains(policy.AllowedInstances, instance.ID)) || instance.State != InstanceEnabled || instance.Capacity == CapacityExhausted || instance.ProviderID != template.ProviderID || !contains(instance.Platforms, platform) || !contains(instance.ArtifactKinds, template.Artifact.Kind) || !featureSubset(required, instance.Features) {
			continue
		}
		if instanceID != "" && instance.ID != instanceID {
			continue
		}
		candidates = append(candidates, instance)
	}
	if len(candidates) == 0 {
		return Selection{}, ErrNoMatch
	}
	sort.Slice(candidates, func(i, j int) bool {
		left, right := candidateRank(candidates[i], policy), candidateRank(candidates[j], policy)
		if left != right {
			return left < right
		}
		return candidates[i].ID < candidates[j].ID
	})
	selected := candidates[0]
	definition, err := s.repository.GetDefinition(ctx, selected.ProviderID)
	if err != nil {
		return Selection{}, err
	}
	protocol := ProtocolVersion
	mode := RunnerAccessDirect
	if contains(selected.RunnerAccessModes, RunnerAccessRelay) {
		mode = RunnerAccessRelay
	}
	reasons := []string{"workspace-policy", "template-release", "platform:" + platform, "artifact:" + string(template.Artifact.Kind), "capacity:" + string(selected.Capacity)}
	if configuredRuntime {
		reasons = append(reasons, "configured-runtime-template")
	}
	if request.InstanceID != "" {
		reasons = append(reasons, "task-explicit-instance")
	} else if selected.ID == policy.DefaultInstanceID {
		reasons = append(reasons, "workspace-default-instance")
	}
	return Selection{ProviderID: selected.ProviderID, ProviderRevision: definition.Revision, InstanceID: selected.ID, InstanceRevision: selected.Revision, ProtocolVersion: protocol, Template: ref, Artifact: template.Artifact, RunnerAccessMode: mode, Capacity: selected.Capacity, PolicyRevision: policy.Revision, Reasons: reasons}, nil
}

// Bootstrap installs a deployment-owned built-in Provider baseline without
// overwriting administrator changes. It is idempotent and CAS-safe.
func (s *Service) Bootstrap(ctx context.Context, definition ProviderDefinition, instance ProviderInstance, template TemplateRelease, workspaceIDs []string) error {
	bootstrap := identity.Principal{SubjectID: "bootstrap", Roles: []identity.Role{identity.RoleSystemAdmin}}
	if _, err := s.repository.GetDefinition(ctx, definition.ID); errors.Is(err, ErrNotFound) {
		if _, err = s.SaveDefinition(ctx, bootstrap, SaveDefinitionRequest{Definition: definition}); err != nil && !errors.Is(err, ErrRevisionConflict) {
			return err
		}
	} else if err != nil {
		return err
	}
	if _, err := s.repository.GetInstance(ctx, instance.ID); errors.Is(err, ErrNotFound) {
		if _, err = s.SaveInstance(ctx, bootstrap, SaveInstanceRequest{Instance: instance}); err != nil && !errors.Is(err, ErrRevisionConflict) {
			return err
		}
	} else if err != nil {
		return err
	}
	ref := TemplateRef{ID: template.ID, Version: template.Version}
	if current, err := s.repository.GetTemplate(ctx, ref); errors.Is(err, ErrNotFound) {
		if _, err = s.PublishTemplate(ctx, bootstrap, PublishTemplateRequest{Template: template}); err != nil && !errors.Is(err, ErrReleaseExists) {
			return err
		}
	} else if err != nil {
		return err
	} else if !sameTemplateBaseline(current, template) {
		return fmt.Errorf("%w: template %s@%s already belongs to a different immutable baseline", ErrReleaseExists, ref.ID, ref.Version)
	}
	for _, workspaceID := range workspaceIDs {
		policy := WorkspacePolicy{WorkspaceID: workspaceID, AllowedInstances: []string{instance.ID}, AllowedTemplates: []TemplateRef{ref}, DefaultInstanceID: instance.ID, DefaultTemplate: ref, RequiredFeatures: append([]Feature(nil), template.RequiredFeatures...)}
		if err := s.reconcileBootstrapPolicy(ctx, bootstrap, policy); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) reconcileBootstrapPolicy(ctx context.Context, bootstrap identity.Principal, desired WorkspacePolicy) error {
	for range 2 {
		current, err := s.repository.GetPolicy(ctx, desired.WorkspaceID)
		if errors.Is(err, ErrNotFound) {
			if _, err = s.SavePolicy(ctx, bootstrap, SavePolicyRequest{Policy: desired}); errors.Is(err, ErrRevisionConflict) {
				continue
			}
			return err
		}
		if err != nil {
			return err
		}
		if current.UpdatedBy != bootstrap.SubjectID || samePolicyBaseline(current, desired) {
			return nil
		}
		if _, err = s.SavePolicy(ctx, bootstrap, SavePolicyRequest{Policy: desired, ExpectedRevision: current.Revision}); errors.Is(err, ErrRevisionConflict) {
			continue
		}
		return err
	}
	return ErrRevisionConflict
}

func sameTemplateBaseline(left, right TemplateRelease) bool {
	left, right = canonicalTemplate(left), canonicalTemplate(right)
	return left.ID == right.ID && left.Version == right.Version && left.ProviderID == right.ProviderID && left.Artifact == right.Artifact && slices.Equal(left.Platforms, right.Platforms) && slices.Equal(left.RequiredFeatures, right.RequiredFeatures)
}

func samePolicyBaseline(left, right WorkspacePolicy) bool {
	left, right = canonicalPolicy(left), canonicalPolicy(right)
	return left.WorkspaceID == right.WorkspaceID && slices.Equal(left.AllowedInstances, right.AllowedInstances) && slices.Equal(left.AllowedTemplates, right.AllowedTemplates) && left.DefaultInstanceID == right.DefaultInstanceID && left.DefaultTemplate == right.DefaultTemplate && slices.Equal(left.RequiredFeatures, right.RequiredFeatures)
}

func canManageWorkspace(principal identity.Principal, workspaceID string) bool {
	if principal.HasRole(identity.RoleSystemAdmin) {
		return true
	}
	for _, membership := range principal.Memberships {
		if membership.WorkspaceID == workspaceID && membership.Role == identity.WorkspaceAdmin {
			return true
		}
	}
	return principal.HasRole(identity.RoleWorkspaceAdmin) && principal.CanAccessWorkspace(workspaceID)
}
func subset(values, allowed []string) bool {
	for _, value := range values {
		if !contains(allowed, value) {
			return false
		}
	}
	return true
}
func kindSubset(values, allowed []ArtifactKind) bool {
	for _, value := range values {
		if !contains(allowed, value) {
			return false
		}
	}
	return true
}
func featureSubset(required, supported []Feature) bool {
	for _, requirement := range required {
		ok := false
		for _, feature := range supported {
			if feature.Name == requirement.Name && feature.Version >= requirement.Version {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	return true
}
func mergeFeatures(groups ...[]Feature) []Feature {
	versions := map[string]uint32{}
	for _, group := range groups {
		for _, feature := range group {
			if feature.Version > versions[feature.Name] {
				versions[feature.Name] = feature.Version
			}
		}
	}
	result := make([]Feature, 0, len(versions))
	for name, version := range versions {
		result = append(result, Feature{Name: name, Version: version})
	}
	return canonicalFeatures(result)
}
func candidateRank(instance ProviderInstance, policy WorkspacePolicy) int {
	rank := 10
	if instance.ID == policy.DefaultInstanceID {
		rank -= 5
	}
	if instance.Capacity == CapacityAvailable {
		rank -= 2
	}
	if instance.Capacity == CapacityUnknown {
		rank += 1
	}
	return rank
}
