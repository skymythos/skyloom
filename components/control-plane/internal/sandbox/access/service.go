// Package sandboxaccess owns short-lived browser capability issuance and the
// authenticated Sandbox Gateway route resolver.
package sandboxaccess

import (
	"context"
	"crypto/subtle"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"

	remotetask "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/orchestration"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	ideaccess "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/access/ide"
	sandboxaccessv1 "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/sandboxaccess/v1"
	sandboxaccesssemantic "github.com/SkyMythos-ai/fusion-harness/contracts/sandboxaccess/v1"
	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

type RuntimeService interface {
	GetRuntimeInstance(context.Context, string, string) (remotetask.AgentRuntimeInstance, error)
	ResolveSandboxRoute(context.Context, string, string, uint64) (remotetask.SandboxRoute, error)
	ResolveRunnerControlRoute(context.Context, string) (remotetask.SandboxRoute, error)
}

type SubjectAuthorizer interface {
	CanAccessWorkspace(context.Context, string, string) (bool, error)
}

type WorkspaceAccessFunc func(context.Context, string) (identity.Principal, error)

func (fn WorkspaceAccessFunc) CanAccessWorkspace(ctx context.Context, subjectID, workspaceID string) (bool, error) {
	if fn == nil {
		return false, errors.New("subject authorizer is not configured")
	}
	principal, err := fn(ctx, strings.TrimSpace(subjectID))
	if err != nil {
		return false, err
	}
	return principal.CanAccessWorkspace(workspaceID), nil
}

type Config struct {
	Sealer            *sandboxaccesssemantic.Sealer
	Runtime           RuntimeService
	SandboxGatewayURL string
	ResolverToken     string
	Authorizer        SubjectAuthorizer
	TTL               time.Duration
	Now               func() time.Time
}

type Service struct {
	sandboxaccessv1.UnimplementedSandboxAccessServiceServer
	sealer        *sandboxaccesssemantic.Sealer
	runtime       RuntimeService
	gatewayURL    string
	resolverToken string
	authorizer    SubjectAuthorizer
	ttl           time.Duration
	now           func() time.Time
}

var ErrRuntimeUnavailable = errors.New("Sandbox runtime unavailable")
var ErrInvalidTarget = errors.New("invalid Sandbox application target")
var ErrForbidden = errors.New("Sandbox access forbidden")

type Launch struct {
	URL       string    `json:"url"`
	ExpiresAt time.Time `json:"expiresAt"`
}

func New(config Config) (*Service, error) {
	if config.Sealer == nil || config.Runtime == nil || strings.TrimSpace(config.SandboxGatewayURL) == "" || strings.TrimSpace(config.ResolverToken) == "" {
		return nil, errors.New("Sandbox access service requires sealer, runtime, gateway URL, and resolver token")
	}
	parsed, err := url.Parse(config.SandboxGatewayURL)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || parsed.Path != "" && parsed.Path != "/" {
		return nil, errors.New("Sandbox Gateway URL must be an absolute origin")
	}
	if config.TTL <= 0 {
		config.TTL = 5 * time.Minute
	}
	if config.TTL > 15*time.Minute {
		return nil, errors.New("Sandbox access TTL cannot exceed 15 minutes")
	}
	if config.Now == nil {
		config.Now = time.Now
	}
	return &Service{sealer: config.Sealer, runtime: config.Runtime, gatewayURL: strings.TrimRight(config.SandboxGatewayURL, "/"), resolverToken: config.ResolverToken, authorizer: config.Authorizer, ttl: config.TTL, now: config.Now}, nil
}

func (s *Service) IssueLaunch(ctx context.Context, principal identity.Principal, workspaceID, taskID string, app sandboxaccessv1.SandboxApp, workNodeID, rawAttempt string) (Launch, error) {
	return s.issueLaunch(ctx, principal, workspaceID, taskID, app, workNodeID, rawAttempt, 0)
}

// IssueIDELaunch 将已授权 IDE 租约的作用域转换成一次性 Gateway 入口。
// 固定租约的运行代际；若校验后 Runtime 已恢复到新代际，拒绝签发，避免连接错误现场。
func (s *Service) IssueIDELaunch(ctx context.Context, principal identity.Principal, scope ideaccess.Scope) (Launch, error) {
	if scope.RuntimeGeneration <= 0 || scope.Attempt <= 0 || strings.TrimSpace(scope.WorkNodeID) == "" {
		return Launch{}, ErrInvalidTarget
	}
	return s.issueLaunch(ctx, principal, scope.WorkspaceID, scope.TaskID, sandboxaccessv1.SandboxApp_SANDBOX_APP_AGENT, scope.WorkNodeID, strconv.Itoa(scope.Attempt), scope.RuntimeGeneration)
}

func (s *Service) issueLaunch(ctx context.Context, principal identity.Principal, workspaceID, taskID string, app sandboxaccessv1.SandboxApp, workNodeID, rawAttempt string, expectedGeneration int) (Launch, error) {
	if principal.SubjectID == "" || !principal.CanAccessWorkspace(workspaceID) {
		return Launch{}, ErrForbidden
	}
	if sandboxaccesssemantic.AppName(app) == "" {
		return Launch{}, ErrInvalidTarget
	}
	runtime, err := s.runtime.GetRuntimeInstance(ctx, workspaceID, taskID)
	if err != nil || !runtime.Ready || runtime.RuntimeGeneration <= 0 {
		return Launch{}, ErrRuntimeUnavailable
	}
	if expectedGeneration > 0 && runtime.RuntimeGeneration != expectedGeneration {
		return Launch{}, ErrRuntimeUnavailable
	}
	target := ""
	workNodeID, rawAttempt = strings.TrimSpace(workNodeID), strings.TrimSpace(rawAttempt)
	hasTarget := workNodeID != "" || rawAttempt != ""
	if app == sandboxaccessv1.SandboxApp_SANDBOX_APP_SESSION_TERMINAL && !hasTarget {
		return Launch{}, ErrInvalidTarget
	}
	if hasTarget {
		attempt, parseErr := strconv.ParseUint(rawAttempt, 10, 32)
		if (app != sandboxaccessv1.SandboxApp_SANDBOX_APP_AGENT && app != sandboxaccessv1.SandboxApp_SANDBOX_APP_SESSION_TERMINAL) || parseErr != nil {
			return Launch{}, ErrInvalidTarget
		}
		target = sandboxaccesssemantic.AgentTarget(uint64(runtime.RuntimeGeneration), workNodeID, uint32(attempt))
		if target == "" {
			return Launch{}, ErrInvalidTarget
		}
	}
	now := s.now().UTC()
	grant := &sandboxaccessv1.SandboxAccessGrant{GrantId: uuid.NewString(), SubjectId: principal.SubjectID, WorkspaceId: workspaceID, TaskId: taskID, RuntimeGeneration: uint64(runtime.RuntimeGeneration), IssuedAtUnixMillis: now.UnixMilli(), ExpiresAtUnixMillis: now.Add(s.ttl).UnixMilli(), AllowedApps: []sandboxaccessv1.SandboxApp{app}, Target: target}
	token, err := s.sealer.Seal(grant)
	if err != nil {
		return Launch{}, err
	}
	launchURL := s.gatewayURL + "/_auth#token=" + url.QueryEscape(token) + "&app=" + sandboxaccesssemantic.AppName(app)
	if target != "" {
		launchURL += "&target=" + url.QueryEscape(target)
	}
	return Launch{URL: launchURL, ExpiresAt: now.Add(s.ttl)}, nil
}

func (s *Service) ResolveRoute(ctx context.Context, request *sandboxaccessv1.ResolveRouteRequest) (*sandboxaccessv1.ResolveRouteResponse, error) {
	if !s.authorized(ctx) {
		return nil, status.Error(codes.Unauthenticated, "Sandbox Gateway resolver authentication failed")
	}
	grant, app := request.GetGrant(), request.GetApp()
	if grant == nil || !sandboxaccesssemantic.Allows(grant, app) || sandboxaccesssemantic.AppName(app) == "" {
		return nil, status.Error(codes.InvalidArgument, "invalid Sandbox access route request")
	}
	if err := s.authorizeSubject(ctx, grant.GetSubjectId(), grant.GetWorkspaceId()); err != nil {
		return nil, err
	}
	route, err := s.runtime.ResolveSandboxRoute(ctx, grant.GetWorkspaceId(), grant.GetTaskId(), grant.GetRuntimeGeneration())
	if err != nil {
		return nil, status.Error(codes.FailedPrecondition, "Sandbox runtime unavailable")
	}
	return &sandboxaccessv1.ResolveRouteResponse{Upstream: route.Upstream, UpstreamBearer: route.UpstreamBearer, RuntimeGeneration: route.RuntimeGeneration, ExpiresAtUnixMillis: grant.GetExpiresAtUnixMillis()}, nil
}

func (s *Service) ResolveRunnerRoute(ctx context.Context, request *sandboxaccessv1.ResolveRunnerRouteRequest) (*sandboxaccessv1.ResolveRunnerRouteResponse, error) {
	if !s.authorized(ctx) {
		return nil, status.Error(codes.Unauthenticated, "Sandbox Gateway resolver authentication failed")
	}
	routeID := strings.TrimSpace(request.GetRouteId())
	if routeID == "" {
		return nil, status.Error(codes.InvalidArgument, "invalid Runner route request")
	}
	route, err := s.runtime.ResolveRunnerControlRoute(ctx, routeID)
	if err != nil {
		return nil, status.Error(codes.FailedPrecondition, "Sandbox Runner unavailable")
	}
	return &sandboxaccessv1.ResolveRunnerRouteResponse{Upstream: route.Upstream, UpstreamBearer: route.UpstreamBearer, RuntimeGeneration: route.RuntimeGeneration, UpstreamRouteId: route.UpstreamRouteID}, nil
}

func (s *Service) authorizeSubject(ctx context.Context, subjectID, workspaceID string) error {
	if s.authorizer == nil {
		return nil
	}
	allowed, err := s.authorizer.CanAccessWorkspace(ctx, subjectID, workspaceID)
	if err != nil {
		return status.Error(codes.Unavailable, "Sandbox access authorization is unavailable")
	}
	if !allowed {
		return status.Error(codes.PermissionDenied, "Sandbox access is no longer authorized")
	}
	return nil
}

func (s *Service) authorized(ctx context.Context) bool {
	values := metadata.ValueFromIncomingContext(ctx, "authorization")
	if len(values) != 1 {
		return false
	}
	provided := strings.TrimSpace(strings.TrimPrefix(values[0], "Bearer "))
	return len(provided) == len(s.resolverToken) && subtle.ConstantTimeCompare([]byte(provided), []byte(s.resolverToken)) == 1
}

// ParseApp 将公开 API 的应用名映射为 Grant 使用的稳定枚举。
func ParseApp(value string) (sandboxaccessv1.SandboxApp, bool) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "agent":
		return sandboxaccessv1.SandboxApp_SANDBOX_APP_AGENT, true
	case "terminal":
		return sandboxaccessv1.SandboxApp_SANDBOX_APP_TERMINAL, true
	case "session-terminal":
		return sandboxaccessv1.SandboxApp_SANDBOX_APP_SESSION_TERMINAL, true
	default:
		return sandboxaccessv1.SandboxApp_SANDBOX_APP_UNSPECIFIED, false
	}
}
