// Package runtimeadmin exposes development-environment, Serverless and Agent
// Runtime Query/Command operations. Terminal remains a bidirectional protocol
// exception and is deliberately not registered here.
package runtimeadmin

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"

	serverless "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/function"
	flowregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow"
	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	taskpolicy "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/policy"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	sandboxaccess "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/access"
	developmentenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/development"
	environmentconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
	sandboxaccessv1 "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/sandboxaccess/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
)

const apiPrefix = "/api/v1/"

// DevelopmentEnvironmentService is intentionally the exact domain seam used
// by this adapter; it prevents HTTP code from depending on rpc.Handler.
type DevelopmentEnvironmentService interface {
	List(context.Context, iam.Principal) ([]developmentenvironment.Environment, error)
	Get(context.Context, iam.Principal) (developmentenvironment.Environment, error)
	Create(context.Context, iam.Principal, developmentenvironment.CreateRequest) (developmentenvironment.Environment, error)
	Delete(context.Context, iam.Principal, string) (developmentenvironment.Environment, error)
	Start(context.Context, iam.Principal, string) (developmentenvironment.Environment, error)
	Stop(context.Context, iam.Principal, string) (developmentenvironment.Environment, error)
	Restore(context.Context, iam.Principal, string) (developmentenvironment.Environment, error)
	Purge(context.Context, iam.Principal, developmentenvironment.PurgeRequest) error
	SetIdlePolicy(context.Context, iam.Principal, string, *int) (developmentenvironment.Environment, error)
	PlanRuntimeUpgrade(context.Context, iam.Principal, string) (developmentenvironment.RuntimeUpgradePlan, error)
	UpgradeRuntimeTo(context.Context, iam.Principal, string, string, string) (developmentenvironment.Environment, error)
	RecheckManagedServices(context.Context, iam.Principal, string) (developmentenvironment.Environment, error)
	ListArtifactInstallations(context.Context, iam.Principal, string) ([]artifactruntime.Installation, error)
	InstallArtifacts(context.Context, iam.Principal, developmentenvironment.InstallArtifactsRequest) (artifactruntime.Installation, error)
}

// ServerlessService is a deliberately narrow application boundary.
type ServerlessService interface {
	ListFunctions(context.Context, iam.Principal, string) ([]serverless.Function, error)
	SaveFunction(context.Context, iam.Principal, serverless.SaveFunctionRequest) (serverless.Function, error)
	DeleteFunction(context.Context, iam.Principal, string, string, uint64) error
	ListTriggers(context.Context, iam.Principal, string) ([]serverless.Trigger, error)
	SaveTrigger(context.Context, iam.Principal, serverless.SaveTriggerRequest) (serverless.Trigger, error)
	DeleteTrigger(context.Context, iam.Principal, string, string, uint64) error
	Invoke(context.Context, iam.Principal, serverless.InvokeRequest) (serverless.Invocation, error)
	InvokeTrigger(context.Context, iam.Principal, string, string, map[string]string) (serverless.Invocation, error)
	ListInvocations(context.Context, iam.Principal, string) ([]serverless.Invocation, error)
}

type RuntimeService interface {
	ListRuntimeInstances(context.Context, string) ([]taskcontract.RuntimeInstance, error)
	GetRuntimeInstance(context.Context, string, string) (taskcontract.RuntimeInstance, error)
}

var _ DevelopmentEnvironmentService = (*developmentenvironment.Service)(nil)
var _ ServerlessService = (*serverless.Service)(nil)

type SandboxAccessIssuer interface {
	IssueLaunch(context.Context, iam.Principal, string, string, sandboxaccessv1.SandboxApp, string, string) (sandboxaccess.Launch, error)
}

type Services struct {
	DevelopmentEnvironments DevelopmentEnvironmentService
	Serverless              ServerlessService
	Runtime                 RuntimeService
	SandboxAccess           SandboxAccessIssuer
}
type Handler struct{ services Services }

func New(services Services) *Handler { return &Handler{services: services} }

type route struct {
	method string
	handle func(http.ResponseWriter, *http.Request)
}

func (h *Handler) routes() map[string]route {
	return map[string]route{
		apiPrefix + "development-environment/resource-upgrade-plan":   {http.MethodGet, h.resourceUpgradePlan},
		apiPrefix + "development-environment/resource-upgrade":        {http.MethodPost, h.upgradeResources},
		apiPrefix + "development-environment/browser-feature":         {http.MethodGet, h.browserFeature},
		apiPrefix + "development-environment/browser-feature-control": {http.MethodPost, h.controlBrowserFeature},
		apiPrefix + "development-environment/metrics":                 {http.MethodGet, h.developmentEnvironmentMetrics},
		apiPrefix + "development-environment/list":                    {http.MethodGet, h.listEnvironments}, apiPrefix + "development-environment/get": {http.MethodGet, h.getEnvironment}, apiPrefix + "development-environment/create": {http.MethodPost, h.createEnvironment}, apiPrefix + "development-environment/delete": {http.MethodPost, h.deleteEnvironment}, apiPrefix + "development-environment/start": {http.MethodPost, h.startEnvironment}, apiPrefix + "development-environment/stop": {http.MethodPost, h.stopEnvironment}, apiPrefix + "development-environment/restore": {http.MethodPost, h.restoreEnvironment}, apiPrefix + "development-environment/purge": {http.MethodPost, h.purgeEnvironment}, apiPrefix + "development-environment/idle-policy": {http.MethodPost, h.setIdlePolicy}, apiPrefix + "development-environment/upgrade-plan": {http.MethodGet, h.runtimeUpgradePlan}, apiPrefix + "development-environment/upgrade": {http.MethodPost, h.upgradeRuntime}, apiPrefix + "development-environment/service-health-recheck": {http.MethodPost, h.recheckManagedServices}, apiPrefix + "development-environment/artifact-installations": {http.MethodGet, h.listArtifactInstallations}, apiPrefix + "development-environment/artifact-install": {http.MethodPost, h.installArtifacts},
		apiPrefix + "serverless/function-list": {http.MethodGet, h.listFunctions}, apiPrefix + "serverless/function-save": {http.MethodPost, h.saveFunction}, apiPrefix + "serverless/function-delete": {http.MethodPost, h.deleteFunction}, apiPrefix + "serverless/trigger-list": {http.MethodGet, h.listTriggers}, apiPrefix + "serverless/trigger-save": {http.MethodPost, h.saveTrigger}, apiPrefix + "serverless/trigger-delete": {http.MethodPost, h.deleteTrigger}, apiPrefix + "serverless/invoke": {http.MethodPost, h.invoke}, apiPrefix + "serverless/invocation-list": {http.MethodGet, h.listInvocations}, apiPrefix + "serverless/trigger-invoke": {http.MethodPost, h.invokeTrigger},
		apiPrefix + "agent-runtime/list": {http.MethodGet, h.listRuntimes}, apiPrefix + "agent-runtime/catalog": {http.MethodGet, h.runtimeCatalog}, apiPrefix + "agent-runtime/get": {http.MethodGet, h.getRuntime}, apiPrefix + "sandbox-access/issue": {http.MethodPost, h.issueSandboxAccess},
	}
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if h == nil {
		fail(w, r, http.StatusServiceUnavailable, "runtime_admin.unavailable", "Runtime administration is unavailable.")
		return
	}
	route, found := h.routes()[r.URL.Path]
	if !found {
		fail(w, r, http.StatusNotFound, "request.not_found", "The requested operation was not found.")
		return
	}
	if r.Method != route.method {
		w.Header().Set("Allow", route.method)
		fail(w, r, http.StatusMethodNotAllowed, "request.method_not_allowed", "This operation does not support that HTTP method.")
		return
	}
	route.handle(w, r)
}
func fail(w http.ResponseWriter, r *http.Request, status int, code, info string) {
	response.Failure(w, r, response.Fault{Status: status, Code: code, Info: info})
}
func invalid(w http.ResponseWriter, r *http.Request) {
	fail(w, r, http.StatusBadRequest, "request.invalid", "The request does not match the operation contract.")
}
func body(w http.ResponseWriter, r *http.Request, target any) bool {
	if err := decode.JSONBody(r, target, decode.DefaultBodyLimit); err != nil {
		invalid(w, r)
		return false
	}
	return true
}
func query(w http.ResponseWriter, r *http.Request, fields ...decode.Field) (decode.Values, bool) {
	values, err := decode.Query(r, decode.Spec{Fields: fields})
	if err != nil {
		invalid(w, r)
		return decode.Values{}, false
	}
	return values, true
}
func noQuery(w http.ResponseWriter, r *http.Request) bool {
	_, ok := query(w, r)
	return ok
}
func principal(w http.ResponseWriter, r *http.Request) (iam.Principal, bool) {
	value, err := authz.Principal(r.Context())
	if err != nil {
		fail(w, r, http.StatusUnauthorized, "auth.unauthenticated", "Authentication is required.")
		return iam.Principal{}, false
	}
	return value, true
}
func workspace(w http.ResponseWriter, r *http.Request, workspaceID string) (iam.Principal, bool) {
	value, err := authz.RequireWorkspace(r.Context(), strings.TrimSpace(workspaceID))
	if err != nil {
		if errors.Is(err, authz.ErrUnauthenticated) {
			fail(w, r, http.StatusUnauthorized, "auth.unauthenticated", "Authentication is required.")
		} else {
			fail(w, r, http.StatusForbidden, "auth.forbidden", "The authenticated user cannot access this Workspace.")
		}
		return iam.Principal{}, false
	}
	return value, true
}
func page(values decode.Values) (decode.Page, error) { return values.Pagination() }
func paginate[T any](items []T, p decode.Page) []T {
	return response.Paginate(items, p.Page, p.Size)
}
func developmentFailure(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, developmentenvironment.ErrInvalid), errors.Is(err, developmentenvironment.ErrPersonalEnvironmentInvalid):
		fail(w, r, 400, "development_environment.invalid", "The Development Environment request is invalid.")
	case errors.Is(err, environmentconfig.ErrForbidden):
		fail(w, r, http.StatusForbidden, "environment_config.forbidden", "You cannot use this artifact environment configuration.")
	case errors.Is(err, environmentconfig.ErrMissingKeys):
		fail(w, r, http.StatusUnprocessableEntity, "environment_config.missing_keys", "The selected environment is missing required artifact variables.")
	case errors.Is(err, environmentconfig.ErrNotFound), errors.Is(err, environmentconfig.ErrInvalid):
		fail(w, r, http.StatusBadRequest, "environment_config.invalid", "Select an available environment and published artifact template.")
	case errors.Is(err, environmentconfig.ErrRevisionConflict):
		fail(w, r, http.StatusConflict, "environment_config.conflict", "The frozen environment configuration does not match this use.")
	case errors.Is(err, developmentenvironment.ErrForbidden):
		fail(w, r, 403, "development_environment.forbidden", "The operation is not permitted.")
	case errors.Is(err, developmentenvironment.ErrNotFound):
		fail(w, r, 404, "development_environment.not_found", "The Development Environment resource was not found.")
	case errors.Is(err, developmentenvironment.ErrPersonalEnvironmentRevisionConflict):
		fail(w, r, 409, "development_environment.revision_conflict", "The resource changed; refresh and retry.")
	case errors.Is(err, developmentenvironment.ErrLimit), errors.Is(err, developmentenvironment.ErrPersonalEnvironmentExists):
		fail(w, r, 409, "development_environment.already_exists", "A personal Development Environment already exists for this user.")
	case errors.Is(err, developmentenvironment.ErrLifecycle):
		fail(w, r, 409, "development_environment.lifecycle_unavailable", "The requested lifecycle operation is unavailable.")
	case errors.Is(err, developmentenvironment.ErrBusy):
		fail(w, r, http.StatusConflict, "development_environment.busy", "The Development Environment must be stopped before this operation.")
	case errors.Is(err, developmentenvironment.ErrResourceUpgradePlanChanged):
		fail(w, r, http.StatusConflict, "development_environment.resource_upgrade_plan_changed", "The resource upgrade plan changed; refresh and confirm the target again.")
	case errors.Is(err, developmentenvironment.ErrRuntimeUpgradePlanChanged):
		fail(w, r, http.StatusConflict, "development_environment.upgrade_plan_changed", "The runtime upgrade plan changed; refresh and confirm the target again.")
	case errors.Is(err, developmentenvironment.ErrArtifactInstallationUnsupported):
		fail(w, r, http.StatusUnprocessableEntity, "development_environment.artifact_installation_unsupported", "Update the Development Environment runtime before installing artifacts.")
	case errors.Is(err, developmentenvironment.ErrArtifactInstallationConflict):
		fail(w, r, http.StatusConflict, "development_environment.artifact_installation_conflict", "An artifact installation with this operation ID is already in progress or differs from the prior request.")
	case errors.Is(err, developmentenvironment.ErrArtifactInstallationUnavailable):
		fail(w, r, http.StatusServiceUnavailable, "development_environment.artifact_installation_unavailable", "Artifact installation is temporarily unavailable.")
	default:
		slog.Warn("development environment request failed", "method", r.Method, "path", r.URL.Path, "error", err)
		fail(w, r, 500, "development_environment.failed", "The Development Environment operation failed.")
	}
}
func serverlessFailure(w http.ResponseWriter, r *http.Request, err error) {
	var input *flowregistry.InputValidationError
	switch {
	case errors.Is(err, taskpolicy.ErrOrganizationInactive):
		fail(w, r, http.StatusForbidden, "organization.inactive", "The Workspace Organization is inactive.")
	case errors.Is(err, taskpolicy.ErrForbidden):
		fail(w, r, http.StatusForbidden, "serverless.forbidden", "The operation is not permitted.")
	case errors.Is(err, taskpolicy.ErrDisabled):
		fail(w, r, http.StatusForbidden, "task.model_disabled", "The selected model is disabled by Workspace policy.")
	case errors.Is(err, taskpolicy.ErrTokenExhausted):
		fail(w, r, http.StatusTooManyRequests, "task.model_token_quota_exhausted", "The Workspace monthly model Token quota is exhausted.")
	case errors.Is(err, taskpolicy.ErrCostExhausted):
		fail(w, r, http.StatusTooManyRequests, "task.model_cost_quota_exhausted", "The Workspace monthly model cost quota is exhausted.")
	case errors.Is(err, taskpolicy.ErrUnavailable):
		fail(w, r, http.StatusServiceUnavailable, "task.model_policy_unavailable", "Workspace model policy is unavailable.")
	case errors.As(err, &input), errors.Is(err, serverless.ErrInvalid):
		fail(w, r, 400, "serverless.invalid", "The Serverless request is invalid.")
	case errors.Is(err, serverless.ErrForbidden):
		fail(w, r, 403, "serverless.forbidden", "The operation is not permitted.")
	case errors.Is(err, serverless.ErrNotFound):
		fail(w, r, 404, "serverless.not_found", "The Serverless resource was not found.")
	case errors.Is(err, serverless.ErrConflict):
		fail(w, r, 409, "serverless.revision_conflict", "The resource changed; refresh and retry.")
	default:
		fail(w, r, 500, "serverless.failed", "The Serverless operation failed.")
	}
}

func (h *Handler) listEnvironments(w http.ResponseWriter, r *http.Request) {
	values, ok := query(w, r, decode.Field{Name: "page"}, decode.Field{Name: "size"})
	if !ok {
		return
	}
	pg, err := page(values)
	if err != nil {
		invalid(w, r)
		return
	}
	p, ok := principal(w, r)
	if !ok {
		return
	}
	if h.services.DevelopmentEnvironments == nil {
		fail(w, r, 503, "development_environment.unavailable", "Development Environment service is unavailable.")
		return
	}
	items, err := h.services.DevelopmentEnvironments.List(r.Context(), p)
	if err != nil {
		developmentFailure(w, r, err)
		return
	}
	response.List(w, r, 200, paginate(items, pg), len(items))
}
func (h *Handler) getEnvironment(w http.ResponseWriter, r *http.Request) {
	if !noQuery(w, r) {
		return
	}
	p, ok := principal(w, r)
	if !ok {
		return
	}
	if h.services.DevelopmentEnvironments == nil {
		fail(w, r, 503, "development_environment.unavailable", "Development Environment service is unavailable.")
		return
	}
	value, err := h.services.DevelopmentEnvironments.Get(r.Context(), p)
	if err != nil {
		developmentFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}
func (h *Handler) createEnvironment(w http.ResponseWriter, r *http.Request) {
	if !noQuery(w, r) {
		return
	}
	var req struct {
		developmentenvironment.CreateRequest
		IdleTimeoutMinutes json.RawMessage `json:"idleTimeoutMinutes"`
	}
	if !body(w, r, &req) {
		return
	}
	// 显式 null 表示永不停止；省略字段才沿用领域服务的默认阈值。
	if len(req.IdleTimeoutMinutes) > 0 {
		minutes, err := (idlePolicyRequest{IdleTimeoutMinutes: req.IdleTimeoutMinutes}).timeoutMinutes()
		if err != nil {
			invalid(w, r)
			return
		}
		req.CreateRequest.IdleTimeoutMinutes = minutes
		if minutes == nil {
			req.NeverStop = true
		}
	}
	p, ok := principal(w, r)
	if !ok {
		return
	}
	if h.services.DevelopmentEnvironments == nil {
		fail(w, r, 503, "development_environment.unavailable", "Development Environment service is unavailable.")
		return
	}
	value, err := h.services.DevelopmentEnvironments.Create(r.Context(), p, req.CreateRequest)
	if err != nil {
		developmentFailure(w, r, err)
		return
	}
	response.Created(w, r, value)
}

func (h *Handler) listArtifactInstallations(w http.ResponseWriter, r *http.Request) {
	values, ok := query(w, r, decode.Field{Name: "id", Required: true})
	if !ok {
		return
	}
	p, ok := principal(w, r)
	if !ok {
		return
	}
	if h.services.DevelopmentEnvironments == nil {
		fail(w, r, http.StatusServiceUnavailable, "development_environment.unavailable", "Development Environment service is unavailable.")
		return
	}
	installations, err := h.services.DevelopmentEnvironments.ListArtifactInstallations(r.Context(), p, values.String("id"))
	if err != nil {
		developmentFailure(w, r, err)
		return
	}
	response.OK(w, r, artifactruntime.InstallationList{Installations: installations})
}

func (h *Handler) installArtifacts(w http.ResponseWriter, r *http.Request) {
	if !noQuery(w, r) {
		return
	}
	var request developmentenvironment.InstallArtifactsRequest
	if !body(w, r, &request) {
		return
	}
	p, ok := principal(w, r)
	if !ok {
		return
	}
	if h.services.DevelopmentEnvironments == nil {
		fail(w, r, http.StatusServiceUnavailable, "development_environment.unavailable", "Development Environment service is unavailable.")
		return
	}
	installation, err := h.services.DevelopmentEnvironments.InstallArtifacts(r.Context(), p, request)
	if err != nil {
		developmentFailure(w, r, err)
		return
	}
	response.OK(w, r, installation)
}

type environmentRef struct {
	ID string `json:"id"`
}

func environmentID(w http.ResponseWriter, r *http.Request, id string) bool {
	if strings.TrimSpace(id) == "" {
		invalid(w, r)
		return false
	}
	return true
}

func (h *Handler) deleteEnvironment(w http.ResponseWriter, r *http.Request) {
	if !noQuery(w, r) {
		return
	}
	var req environmentRef
	if !body(w, r, &req) {
		return
	}
	if !environmentID(w, r, req.ID) {
		return
	}
	p, ok := principal(w, r)
	if !ok {
		return
	}
	if h.services.DevelopmentEnvironments == nil {
		fail(w, r, 503, "development_environment.unavailable", "Development Environment service is unavailable.")
		return
	}
	value, err := h.services.DevelopmentEnvironments.Delete(r.Context(), p, req.ID)
	if err != nil {
		developmentFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}
func (h *Handler) startEnvironment(w http.ResponseWriter, r *http.Request) {
	h.controlEnvironment(w, r, true)
}
func (h *Handler) stopEnvironment(w http.ResponseWriter, r *http.Request) {
	h.controlEnvironment(w, r, false)
}
func (h *Handler) controlEnvironment(w http.ResponseWriter, r *http.Request, start bool) {
	if !noQuery(w, r) {
		return
	}
	var req environmentRef
	if !body(w, r, &req) {
		return
	}
	if !environmentID(w, r, req.ID) {
		return
	}
	p, ok := principal(w, r)
	if !ok {
		return
	}
	if h.services.DevelopmentEnvironments == nil {
		fail(w, r, 503, "development_environment.unavailable", "Development Environment service is unavailable.")
		return
	}
	var value developmentenvironment.Environment
	var err error
	if start {
		value, err = h.services.DevelopmentEnvironments.Start(r.Context(), p, req.ID)
	} else {
		value, err = h.services.DevelopmentEnvironments.Stop(r.Context(), p, req.ID)
	}
	if err != nil {
		developmentFailure(w, r, err)
		return
	}
	response.Accepted(w, r, value)
}

func (h *Handler) restoreEnvironment(w http.ResponseWriter, r *http.Request) {
	if !noQuery(w, r) {
		return
	}
	var req environmentRef
	if !body(w, r, &req) {
		return
	}
	if !environmentID(w, r, req.ID) {
		return
	}
	p, ok := principal(w, r)
	if !ok {
		return
	}
	if h.services.DevelopmentEnvironments == nil {
		fail(w, r, 503, "development_environment.unavailable", "Development Environment service is unavailable.")
		return
	}
	value, err := h.services.DevelopmentEnvironments.Restore(r.Context(), p, req.ID)
	if err != nil {
		developmentFailure(w, r, err)
		return
	}
	response.Accepted(w, r, value)
}

func (h *Handler) purgeEnvironment(w http.ResponseWriter, r *http.Request) {
	if !noQuery(w, r) {
		return
	}
	var req developmentenvironment.PurgeRequest
	if !body(w, r, &req) {
		return
	}
	if !environmentID(w, r, req.ID) {
		return
	}
	if strings.TrimSpace(req.Confirmation) == "" {
		invalid(w, r)
		return
	}
	p, ok := principal(w, r)
	if !ok {
		return
	}
	if h.services.DevelopmentEnvironments == nil {
		fail(w, r, 503, "development_environment.unavailable", "Development Environment service is unavailable.")
		return
	}
	if err := h.services.DevelopmentEnvironments.Purge(r.Context(), p, req); err != nil {
		developmentFailure(w, r, err)
		return
	}
	response.OK(w, r, map[string]bool{"purged": true})
}

type idlePolicyRequest struct {
	ID                 string          `json:"id"`
	IdleTimeoutMinutes json.RawMessage `json:"idleTimeoutMinutes"`
}

func (request idlePolicyRequest) timeoutMinutes() (*int, error) {
	if len(request.IdleTimeoutMinutes) == 0 {
		return nil, errors.New("idleTimeoutMinutes is required")
	}
	if string(request.IdleTimeoutMinutes) == "null" {
		return nil, nil
	}
	var minutes int
	if err := json.Unmarshal(request.IdleTimeoutMinutes, &minutes); err != nil {
		return nil, err
	}
	return &minutes, nil
}

func (h *Handler) runtimeUpgradePlan(w http.ResponseWriter, r *http.Request) {
	if !noQuery(w, r) {
		return
	}
	p, ok := principal(w, r)
	if !ok {
		return
	}
	if h.services.DevelopmentEnvironments == nil {
		fail(w, r, http.StatusServiceUnavailable, "development_environment.unavailable", "Development Environment service is unavailable.")
		return
	}
	value, err := h.services.DevelopmentEnvironments.PlanRuntimeUpgrade(r.Context(), p, "")
	if err != nil {
		developmentFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

type runtimeUpgradeRequest struct {
	ID             string `json:"id"`
	TargetImage    string `json:"targetImage"`
	TargetRevision string `json:"targetRevision"`
}

func (h *Handler) upgradeRuntime(w http.ResponseWriter, r *http.Request) {
	if !noQuery(w, r) {
		return
	}
	var request runtimeUpgradeRequest
	if !body(w, r, &request) || !environmentID(w, r, request.ID) {
		return
	}
	if strings.TrimSpace(request.TargetImage) == "" || strings.TrimSpace(request.TargetRevision) == "" {
		invalid(w, r)
		return
	}
	p, ok := principal(w, r)
	if !ok {
		return
	}
	if h.services.DevelopmentEnvironments == nil {
		fail(w, r, http.StatusServiceUnavailable, "development_environment.unavailable", "Development Environment service is unavailable.")
		return
	}
	value, err := h.services.DevelopmentEnvironments.UpgradeRuntimeTo(r.Context(), p, request.ID, request.TargetImage, request.TargetRevision)
	if err != nil {
		developmentFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

func (h *Handler) setIdlePolicy(w http.ResponseWriter, r *http.Request) {
	if !noQuery(w, r) {
		return
	}
	var req idlePolicyRequest
	if !body(w, r, &req) {
		return
	}
	if !environmentID(w, r, req.ID) {
		return
	}
	minutes, err := req.timeoutMinutes()
	if err != nil {
		invalid(w, r)
		return
	}
	p, ok := principal(w, r)
	if !ok {
		return
	}
	if h.services.DevelopmentEnvironments == nil {
		fail(w, r, 503, "development_environment.unavailable", "Development Environment service is unavailable.")
		return
	}
	value, err := h.services.DevelopmentEnvironments.SetIdlePolicy(r.Context(), p, req.ID, minutes)
	if err != nil {
		developmentFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

func (h *Handler) recheckManagedServices(w http.ResponseWriter, r *http.Request) {
	if !noQuery(w, r) {
		return
	}
	var req environmentRef
	if !body(w, r, &req) || !environmentID(w, r, req.ID) {
		return
	}
	p, ok := principal(w, r)
	if !ok {
		return
	}
	if h.services.DevelopmentEnvironments == nil {
		fail(w, r, 503, "development_environment.unavailable", "Development Environment service is unavailable.")
		return
	}
	value, err := h.services.DevelopmentEnvironments.RecheckManagedServices(r.Context(), p, req.ID)
	if err != nil {
		developmentFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

func (h *Handler) listFunctions(w http.ResponseWriter, r *http.Request) {
	values, ok := query(w, r, decode.Field{Name: "workspaceId", Required: true}, decode.Field{Name: "page"}, decode.Field{Name: "size"})
	if !ok {
		return
	}
	pg, err := page(values)
	if err != nil {
		invalid(w, r)
		return
	}
	p, ok := workspace(w, r, values.String("workspaceId"))
	if !ok {
		return
	}
	if h.services.Serverless == nil {
		fail(w, r, 503, "serverless.unavailable", "Serverless service is unavailable.")
		return
	}
	items, err := h.services.Serverless.ListFunctions(r.Context(), p, values.String("workspaceId"))
	if err != nil {
		serverlessFailure(w, r, err)
		return
	}
	response.List(w, r, 200, paginate(items, pg), len(items))
}
func (h *Handler) saveFunction(w http.ResponseWriter, r *http.Request) {
	var req serverless.SaveFunctionRequest
	if !body(w, r, &req) {
		return
	}
	p, ok := workspace(w, r, req.Function.WorkspaceID)
	if !ok {
		return
	}
	if h.services.Serverless == nil {
		fail(w, r, 503, "serverless.unavailable", "Serverless service is unavailable.")
		return
	}
	value, err := h.services.Serverless.SaveFunction(r.Context(), p, req)
	if err != nil {
		serverlessFailure(w, r, err)
		return
	}
	if req.ExpectedRevision == 0 {
		response.Created(w, r, value)
	} else {
		response.OK(w, r, value)
	}
}

type functionRef struct {
	WorkspaceID      string `json:"workspaceId"`
	FunctionID       string `json:"functionId"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}

func (h *Handler) deleteFunction(w http.ResponseWriter, r *http.Request) {
	var req functionRef
	if !body(w, r, &req) {
		return
	}
	p, ok := workspace(w, r, req.WorkspaceID)
	if !ok {
		return
	}
	if h.services.Serverless == nil {
		fail(w, r, 503, "serverless.unavailable", "Serverless service is unavailable.")
		return
	}
	if err := h.services.Serverless.DeleteFunction(r.Context(), p, req.WorkspaceID, req.FunctionID, req.ExpectedRevision); err != nil {
		serverlessFailure(w, r, err)
		return
	}
	response.OK(w, r, map[string]bool{"deleted": true})
}
func (h *Handler) listTriggers(w http.ResponseWriter, r *http.Request) {
	values, ok := query(w, r, decode.Field{Name: "workspaceId", Required: true}, decode.Field{Name: "page"}, decode.Field{Name: "size"})
	if !ok {
		return
	}
	pg, err := page(values)
	if err != nil {
		invalid(w, r)
		return
	}
	p, ok := workspace(w, r, values.String("workspaceId"))
	if !ok {
		return
	}
	if h.services.Serverless == nil {
		fail(w, r, 503, "serverless.unavailable", "Serverless service is unavailable.")
		return
	}
	items, err := h.services.Serverless.ListTriggers(r.Context(), p, values.String("workspaceId"))
	if err != nil {
		serverlessFailure(w, r, err)
		return
	}
	response.List(w, r, 200, paginate(items, pg), len(items))
}
func (h *Handler) saveTrigger(w http.ResponseWriter, r *http.Request) {
	var req serverless.SaveTriggerRequest
	if !body(w, r, &req) {
		return
	}
	p, ok := workspace(w, r, req.Trigger.WorkspaceID)
	if !ok {
		return
	}
	if h.services.Serverless == nil {
		fail(w, r, 503, "serverless.unavailable", "Serverless service is unavailable.")
		return
	}
	value, err := h.services.Serverless.SaveTrigger(r.Context(), p, req)
	if err != nil {
		serverlessFailure(w, r, err)
		return
	}
	if req.ExpectedRevision == 0 {
		response.Created(w, r, value)
	} else {
		response.OK(w, r, value)
	}
}

type triggerRef struct {
	WorkspaceID      string `json:"workspaceId"`
	TriggerID        string `json:"triggerId"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}

func (h *Handler) deleteTrigger(w http.ResponseWriter, r *http.Request) {
	var req triggerRef
	if !body(w, r, &req) {
		return
	}
	p, ok := workspace(w, r, req.WorkspaceID)
	if !ok {
		return
	}
	if h.services.Serverless == nil {
		fail(w, r, 503, "serverless.unavailable", "Serverless service is unavailable.")
		return
	}
	if err := h.services.Serverless.DeleteTrigger(r.Context(), p, req.WorkspaceID, req.TriggerID, req.ExpectedRevision); err != nil {
		serverlessFailure(w, r, err)
		return
	}
	response.OK(w, r, map[string]bool{"deleted": true})
}
func (h *Handler) invoke(w http.ResponseWriter, r *http.Request) {
	var req serverless.InvokeRequest
	if !body(w, r, &req) {
		return
	}
	p, ok := workspace(w, r, req.WorkspaceID)
	if !ok {
		return
	}
	if h.services.Serverless == nil {
		fail(w, r, 503, "serverless.unavailable", "Serverless service is unavailable.")
		return
	}
	value, err := h.services.Serverless.Invoke(r.Context(), p, req)
	if err != nil {
		serverlessFailure(w, r, err)
		return
	}
	response.Accepted(w, r, value)
}
func (h *Handler) listInvocations(w http.ResponseWriter, r *http.Request) {
	values, ok := query(w, r, decode.Field{Name: "workspaceId", Required: true}, decode.Field{Name: "page"}, decode.Field{Name: "size"})
	if !ok {
		return
	}
	pg, err := page(values)
	if err != nil {
		invalid(w, r)
		return
	}
	p, ok := workspace(w, r, values.String("workspaceId"))
	if !ok {
		return
	}
	if h.services.Serverless == nil {
		fail(w, r, 503, "serverless.unavailable", "Serverless service is unavailable.")
		return
	}
	items, err := h.services.Serverless.ListInvocations(r.Context(), p, values.String("workspaceId"))
	if err != nil {
		serverlessFailure(w, r, err)
		return
	}
	response.List(w, r, 200, paginate(items, pg), len(items))
}

type invokeTriggerRequest struct {
	WorkspaceID string            `json:"workspaceId"`
	TriggerID   string            `json:"triggerId"`
	Inputs      map[string]string `json:"inputs"`
}

func (h *Handler) invokeTrigger(w http.ResponseWriter, r *http.Request) {
	var req invokeTriggerRequest
	if !body(w, r, &req) {
		return
	}
	p, ok := workspace(w, r, req.WorkspaceID)
	if !ok {
		return
	}
	if h.services.Serverless == nil {
		fail(w, r, 503, "serverless.unavailable", "Serverless service is unavailable.")
		return
	}
	value, err := h.services.Serverless.InvokeTrigger(r.Context(), p, req.WorkspaceID, req.TriggerID, req.Inputs)
	if err != nil {
		serverlessFailure(w, r, err)
		return
	}
	response.Accepted(w, r, value)
}

func (h *Handler) listRuntimes(w http.ResponseWriter, r *http.Request) {
	values, ok := query(w, r, decode.Field{Name: "workspaceId", Required: true}, decode.Field{Name: "page"}, decode.Field{Name: "size"})
	if !ok {
		return
	}
	pg, err := page(values)
	if err != nil {
		invalid(w, r)
		return
	}
	if _, ok = workspace(w, r, values.String("workspaceId")); !ok {
		return
	}
	if h.services.Runtime == nil {
		fail(w, r, 503, "agent_runtime.unavailable", "Agent runtime service is unavailable.")
		return
	}
	items, err := h.services.Runtime.ListRuntimeInstances(r.Context(), values.String("workspaceId"))
	if err != nil {
		fail(w, r, 500, "agent_runtime.list_failed", "Agent runtimes could not be listed.")
		return
	}
	response.List(w, r, 200, paginate(items, pg), len(items))
}
func (h *Handler) runtimeCatalog(w http.ResponseWriter, r *http.Request) {
	values, ok := query(w, r, decode.Field{Name: "workspaceId"})
	if !ok {
		return
	}
	if _, ok = principal(w, r); !ok {
		return
	}
	if values.String("workspaceId") != "" {
		if _, ok = workspace(w, r, values.String("workspaceId")); !ok {
			return
		}
	}
	type runtimeOption struct {
		agentruntime.Descriptor
		RequiresTokenCapacities bool `json:"requiresTokenCapacities"`
	}
	catalog := agentruntime.Catalog()
	items := make([]runtimeOption, 0, len(catalog))
	for _, runtime := range catalog {
		items = append(items, runtimeOption{Descriptor: runtime, RequiresTokenCapacities: agentruntime.RequiresTokenCapacities(runtime.RuntimeID)})
	}
	response.List(w, r, 200, items, len(items))
}
func (h *Handler) getRuntime(w http.ResponseWriter, r *http.Request) {
	values, ok := query(w, r, decode.Field{Name: "workspaceId", Required: true}, decode.Field{Name: "taskId", Required: true})
	if !ok {
		return
	}
	if _, ok = workspace(w, r, values.String("workspaceId")); !ok {
		return
	}
	if h.services.Runtime == nil {
		fail(w, r, 503, "agent_runtime.unavailable", "Agent runtime service is unavailable.")
		return
	}
	value, err := h.services.Runtime.GetRuntimeInstance(r.Context(), values.String("workspaceId"), values.String("taskId"))
	if errors.Is(err, taskcontract.ErrTaskNotFound) {
		fail(w, r, 404, "agent_runtime.not_found", "The Agent runtime was not found.")
		return
	}
	if err != nil {
		fail(w, r, 500, "agent_runtime.get_failed", "The Agent runtime could not be read.")
		return
	}
	response.OK(w, r, value)
}

type sandboxAccessRequest struct {
	WorkspaceID string `json:"workspaceId"`
	TaskID      string `json:"taskId"`
	App         string `json:"app"`
	WorkNodeID  string `json:"workNodeId,omitempty"`
	Attempt     string `json:"attempt,omitempty"`
}

func (h *Handler) issueSandboxAccess(w http.ResponseWriter, r *http.Request) {
	var req sandboxAccessRequest
	if !body(w, r, &req) {
		return
	}
	if _, ok := workspace(w, r, req.WorkspaceID); !ok {
		return
	}
	if h.services.SandboxAccess == nil {
		fail(w, r, 503, "sandbox_access.unavailable", "Sandbox access is unavailable.")
		return
	}
	if strings.TrimSpace(req.TaskID) == "" || strings.TrimSpace(req.App) == "" {
		invalid(w, r)
		return
	}
	app, ok := sandboxaccess.ParseApp(req.App)
	if !ok {
		invalid(w, r)
		return
	}
	principal, _ := iam.PrincipalFromContext(r.Context())
	launch, err := h.services.SandboxAccess.IssueLaunch(r.Context(), principal, req.WorkspaceID, req.TaskID, app, req.WorkNodeID, req.Attempt)
	if err != nil {
		status, code := http.StatusInternalServerError, "sandbox_access.failed"
		switch {
		case errors.Is(err, sandboxaccess.ErrInvalidTarget):
			status, code = http.StatusBadRequest, "sandbox_access.invalid"
		case errors.Is(err, sandboxaccess.ErrForbidden):
			status, code = http.StatusForbidden, "sandbox_access.forbidden"
		case errors.Is(err, sandboxaccess.ErrRuntimeUnavailable):
			status, code = http.StatusConflict, "sandbox_access.unavailable"
		}
		fail(w, r, status, code, "Sandbox access could not be issued.")
		return
	}
	response.OK(w, r, launch)
}
