package developmentenvironment

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentcli"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
)

var (
	ErrArtifactInstallationUnavailable = errors.New("artifact installation runtime is unavailable")
	ErrArtifactInstallationUnsupported = errors.New("artifact installation requires an updated Sandbox runtime")
	ErrArtifactInstallationConflict    = errors.New("artifact installation operation conflicts with an earlier request")
	artifactOperationIDPattern         = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)
)

// InstallArtifactsRequest contains only asset identities. The default environment
// is resolved server-side and no rendered values are exposed to the browser.
type InstallArtifactsRequest struct {
	ID          string                    `json:"id"`
	WorkspaceID string                    `json:"workspaceId"`
	OperationID string                    `json:"operationId"`
	Artifacts   []artifactruntime.Binding `json:"artifacts"`
}

func (service *Service) ListArtifactInstallations(ctx context.Context, principal identity.Principal, id string) ([]artifactruntime.Installation, error) {
	if id == "" {
		return nil, ErrInvalid
	}
	if _, err := service.owned(ctx, principal, id); err != nil {
		return nil, err
	}
	base, generation, err := service.ConversationWorkspaceEndpoint(ctx, principal)
	if err != nil {
		return nil, err
	}
	var response artifactruntime.InstallationList
	if err := service.requestOwnedRuntimeJSON(ctx, principal, base, generation, http.MethodGet, "/internal/v1/artifact-installations", nil, &response); err != nil {
		return nil, err
	}
	if response.Installations == nil {
		return []artifactruntime.Installation{}, nil
	}
	return response.Installations, nil
}

func (service *Service) InstallArtifacts(ctx context.Context, principal identity.Principal, request InstallArtifactsRequest) (artifactruntime.Installation, error) {
	if request.ID == "" || !artifactOperationIDPattern.MatchString(request.OperationID) || len(request.Artifacts) == 0 || len(request.Artifacts) > 32 {
		return artifactruntime.Installation{}, ErrInvalid
	}
	for _, binding := range request.Artifacts {
		if (binding.Kind != "skill" && binding.Kind != "mcp") || binding.ID == "" || binding.Version == "" || (binding.Kind == "mcp" && binding.TemplateVersion == "") {
			return artifactruntime.Installation{}, ErrInvalid
		}
	}
	// Resolve the target from the authenticated owner, never from an arbitrary URL
	// supplied by the request. The Runner reports real installation activity for idle policy.
	if _, err := service.owned(ctx, principal, request.ID); err != nil {
		return artifactruntime.Installation{}, err
	}
	base, generation, err := service.ConversationWorkspaceEndpoint(ctx, principal)
	if err != nil {
		return artifactruntime.Installation{}, err
	}
	selection := &artifactruntime.Selection{EnvironmentID: artifactruntime.DefaultEnvironmentID, Artifacts: append([]artifactruntime.Binding(nil), request.Artifacts...)}
	useID := "personal-install:" + request.ID + ":" + request.OperationID
	var payload artifactruntime.Payload
	if service.resolveArtifactInstallation != nil {
		payload, err = service.resolveArtifactInstallation(ctx, principal, request.WorkspaceID, useID, selection)
	} else {
		_, payload, err = service.resolveArtifactConfigurationForUse(ctx, principal, request.WorkspaceID, useID, selection)
	}
	if err != nil {
		return artifactruntime.Installation{}, err
	}
	if err := agentcli.ValidateInstallationConfiguration(payload); err != nil {
		return artifactruntime.Installation{}, ErrInvalid
	}
	body, err := json.Marshal(artifactruntime.InstallationRequest{OperationID: request.OperationID, Payload: payload})
	if err != nil {
		return artifactruntime.Installation{}, ErrInvalid
	}
	var result artifactruntime.Installation
	if err := service.requestOwnedRuntimeJSON(ctx, principal, base, generation, http.MethodPost, "/internal/v1/artifact-installations/install", body, &result); err != nil {
		return artifactruntime.Installation{}, err
	}
	if result.OperationID != request.OperationID || (result.Status != artifactruntime.InstallationInstalled && result.Status != artifactruntime.InstallationFailed) {
		return artifactruntime.Installation{}, ErrArtifactInstallationUnavailable
	}
	return result, nil
}

// ReconcileStatus 只读查询当前运行中个人云电脑的 SkyBot 能力对账状态，绝不唤醒已停止的云电脑。
func (service *Service) ReconcileStatus(ctx context.Context, principal identity.Principal) (artifactruntime.ReconcileStatus, string, error) {
	base, generation, offlineState := service.resolveReconcileEndpoint(ctx, principal)
	if offlineState != "" {
		return artifactruntime.ReconcileStatus{}, offlineState, nil
	}
	var status artifactruntime.ReconcileStatus
	if err := service.requestOwnedRuntimeJSON(ctx, principal, base, generation, http.MethodGet, "/internal/v1/artifact-installations/reconcile-status", nil, &status); err != nil {
		if errors.Is(err, ErrArtifactInstallationUnsupported) || errors.Is(err, ErrArtifactInstallationUnavailable) {
			return artifactruntime.ReconcileStatus{}, "pending_sandbox", nil
		}
		return artifactruntime.ReconcileStatus{}, "sync_failed", err
	}
	if status.Status == artifactruntime.InstallationFailed {
		return status, "sync_failed", nil
	}
	return status, "", nil
}

// ReconcileArtifacts 向当前已运行的个人云电脑推送声明式 SkyBot 能力快照，绝不唤醒已停止的云电脑。
func (service *Service) ReconcileArtifacts(ctx context.Context, principal identity.Principal, request artifactruntime.ReconcileRequest) (artifactruntime.ReconcileStatus, string, error) {
	encoded, err := artifactruntime.EncodeReconcileRequest(request)
	if err != nil {
		return artifactruntime.ReconcileStatus{}, "sync_failed", ErrInvalid
	}
	base, generation, offlineState := service.resolveReconcileEndpoint(ctx, principal)
	if offlineState != "" {
		return artifactruntime.ReconcileStatus{}, offlineState, nil
	}
	var status artifactruntime.ReconcileStatus
	if err := service.requestOwnedRuntimeJSON(ctx, principal, base, generation, http.MethodPost, "/internal/v1/artifact-installations/reconcile", encoded, &status); err != nil {
		return artifactruntime.ReconcileStatus{}, mapReconcilePostError(err), classifyReconcileReturnErr(err)
	}
	if status.Status == artifactruntime.InstallationFailed {
		return status, "sync_failed", nil
	}
	return status, "synced", nil
}

func (service *Service) resolveReconcileEndpoint(ctx context.Context, principal identity.Principal) (string, uint64, string) {
	if service == nil || service.repository == nil {
		return "", 0, "no_sandbox"
	}
	base, generation, err := service.ConversationWorkspaceEndpoint(ctx, principal)
	if errors.Is(err, ErrNotFound) {
		return "", 0, "no_sandbox"
	}
	if err != nil {
		return "", 0, "pending_sandbox"
	}
	return base, generation, ""
}

func mapReconcilePostError(err error) string {
	if errors.Is(err, ErrArtifactInstallationConflict) ||
		errors.Is(err, ErrArtifactInstallationUnsupported) ||
		errors.Is(err, ErrArtifactInstallationUnavailable) {
		return "pending_sandbox"
	}
	return "sync_failed"
}

func classifyReconcileReturnErr(err error) error {
	if errors.Is(err, ErrArtifactInstallationUnsupported) || errors.Is(err, ErrArtifactInstallationUnavailable) {
		return nil
	}
	return err
}

func (service *Service) requestOwnedRuntimeJSON(ctx context.Context, principal identity.Principal, baseURL string, generation uint64, method, path string, body []byte, target any) error {
	endpoint, err := url.Parse(baseURL)
	if err != nil || endpoint.Host == "" || generation == 0 {
		return ErrArtifactInstallationUnavailable
	}
	endpoint.Path, endpoint.RawQuery = path, ""
	request, err := http.NewRequestWithContext(ctx, method, endpoint.String(), bytes.NewReader(body))
	if err != nil {
		return ErrArtifactInstallationUnavailable
	}
	request.Header.Set("X-Forwarded-User", principal.SubjectID)
	request.Header.Set("X-Fusion-Runtime-Generation", strconv.FormatUint(generation, 10))
	request.Header.Set("Content-Type", "application/json")
	if service.repository != nil {
		if record, recErr := service.repository.GetPersonalEnvironment(ctx, principal.SubjectID); recErr == nil {
			if tok := service.daemonToken("dev-"+record.ID, generation); tok != "" {
				request.Header.Set("Authorization", "Bearer "+tok)
			}
		}
	}
	client := service.artifactInstallationClient
	if client == nil {
		client = safehttp.CloneWithTimeout(nil, 45*time.Second, true)
	}
	response, err := client.Do(request)
	if err != nil {
		return ErrArtifactInstallationUnavailable
	}
	defer response.Body.Close()
	if err := ownedRuntimeStatus(response.StatusCode); err != nil {
		return err
	}
	// Never echo runtime response errors or bodies: they may contain file contents.
	reader := io.LimitReader(response.Body, 8<<20)
	decoder := json.NewDecoder(reader)
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("%w: invalid runtime result", ErrArtifactInstallationUnavailable)
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return ErrArtifactInstallationUnavailable
	}
	return nil
}

func ownedRuntimeStatus(status int) error {
	switch status {
	case http.StatusOK:
		return nil
	case http.StatusBadRequest:
		return ErrInvalid
	case http.StatusForbidden:
		return ErrForbidden
	case http.StatusConflict:
		return ErrArtifactInstallationConflict
	case http.StatusNotFound, http.StatusMethodNotAllowed:
		return ErrArtifactInstallationUnsupported
	default:
		return ErrArtifactInstallationUnavailable
	}
}
