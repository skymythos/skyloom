package collaboration

import (
	"context"
	"time"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	agentconversationv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

var (
	ResolveInterfaceURL  = resolveInterfaceURL
	UsesA2AConfiguration = usesA2AConfiguration
	WithSessionHint      = withSessionHint
	SessionHint          = sessionHint
	LocalSession         = localSession
	RestoreSession       = restoreSession
)

type DirectInstructionResolver interface {
	PreviewInstructions(context.Context, identity.Principal, string, string, string) (*agentconversationv1.InstructionSnapshot, error)
}

func NewEmployeeTestService(repo Repository, employees EmployeeResolver, caps ...ManagedCapabilityValidator) *Service {
	s := &Service{repository: repo, employees: employees}
	if len(caps) > 0 {
		s.managedCapabilities = caps[0]
	}
	return s
}

func Now(s *Service) time.Time { return s.now() }

func GetEmployees(s *Service) EmployeeResolver { return s.employees }

func GetRoleMemory(s *Service) RoleMemoryStore { return s.roleMemory }

func NewRoleMemoryAuthorityUnchecked(config RoleMemoryAuthorityConfig) *RoleMemoryAuthority {
	return &RoleMemoryAuthority{config: config}
}

func GetRepository(s *Service) Repository { return s.repository }

func SetRepository(s *Service, r Repository) { s.repository = r }

func GetMarketplace(s *Service) Marketplace { return s.marketplace }

func SetMarketplace(s *Service, m Marketplace) { s.marketplace = m }

func SetInvoker(s *Service, v Invoker) { s.invoker = v }

func SetNow(s *Service, fn func() time.Time) { s.now = fn }

func SetExecutionTargets(s *Service, v ExecutionTargetResolver) { s.executionTargets = v }

func SetValidateExecutionBinding(s *Service, fn func(context.Context, identity.Principal, string, ExecutionBinding) error) {
	s.validateExecutionBinding = fn
}

func SetResolveModelExecutionBinding(s *Service, fn func(context.Context, identity.Principal, string, assetlibrary.ManagedModelRecommendation) (ExecutionBinding, error)) {
	s.resolveModelExecutionBinding = fn
}

func SetConfigurationResolver(s *Service, v RuntimeConfigurationResolver) {
	s.configurationResolver = v
}

func SetDirectInstructions(s *Service, v DirectInstructionResolver) { s.directInstructions = v }

func SetDirectWork(s *Service, v DirectWorkDispatcher) { s.directWork = v }

func SetEmployees(s *Service, v EmployeeResolver) { s.employees = v }

func SetRoleMemory(s *Service, v RoleMemoryStore) { s.roleMemory = v }

func SetRoleOutput(s *Service, v RoleOutputAuthorizer) { s.roleOutput = v }

func SetConversationScopes(s *Service, v ConversationScopeResolver) { s.conversationScopes = v }

func SetManagedCapabilities(s *Service, v ManagedCapabilityValidator) {
	s.managedCapabilities = v
}

func SetResolveDirectActionMode(s *Service, fn func(context.Context, identity.Principal, string, string) (string, error)) {
	s.resolveDirectActionMode = fn
}

func EmployeeLock(ctx context.Context, s *Service, p identity.Principal, workspace, id string) (AgentLock, bool, error) {
	return s.employeeLock(ctx, p, workspace, id)
}

func EmployeeSnapshot(ctx context.Context, s *Service, p identity.Principal, workspace, id, snapshot string) (AgentLock, bool, error) {
	return s.employeeSnapshot(ctx, p, workspace, id, snapshot)
}

func ResolveDirectIdentity(ctx context.Context, s *Service, p identity.Principal, req *DirectDispatchRequest) error {
	return s.resolveDirectIdentity(ctx, p, req)
}

func ValidateManagedLock(ctx context.Context, s *Service, p identity.Principal, session Session) error {
	return s.validateManagedLock(ctx, p, session)
}

func MemberExecutionBinding(ctx context.Context, s *Service, p identity.Principal, workspace string, agent AgentLock, explicit *ExecutionBinding) (*ExecutionBinding, error) {
	return s.memberExecutionBinding(ctx, p, workspace, agent, explicit)
}

func LockAgentRelease(ctx context.Context, s *Service, p identity.Principal, workspaceID string, asset assetlibrary.Asset, requestedVersion string) (AgentLock, error) {
	return s.lockAgentRelease(ctx, p, workspaceID, asset, requestedVersion)
}
