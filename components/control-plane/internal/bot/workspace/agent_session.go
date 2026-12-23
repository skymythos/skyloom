package conversationworkspace

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime/sessionstream"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

// RunAgentSession binds the owner and generation for one native Agent turn.
// The private transport carries session control, never file tools.
func (s *Service) RunAgentSession(ctx context.Context, principal iam.Principal, value agentbotv1.RunRequest, emit func(agentbotv1.Event) error) error {
	if err := authorize(principal, value.WorkspaceID, value.ConversationID); err != nil {
		return err
	}
	if emit == nil || value.TurnID == "" || value.TimeoutSeconds < 0 || value.TimeoutSeconds > 3600 {
		return ErrInvalid
	}
	if value.TimeoutSeconds > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(value.TimeoutSeconds)*time.Second)
		defer cancel()
	}
	access, err := s.scopedRuntime(ctx, principal, workspaceRuntimeRequest(value.WorkspaceID, value.ConversationID))
	defer access.release()
	if err != nil {
		return err
	}
	// Replace caller-supplied Git identities only after the runtime scope is known.
	credentials, err := s.resolveAgentGitCredentials(ctx, principal, access)
	if err != nil {
		return err
	}
	value.GitCredentials = credentials
	if access.GroupID != "" {
		value.LarkCLI = nil
	}
	if s.agentSessionModels == nil {
		return ErrUnavailable
	}
	bridgedModel, closeModel, err := s.agentSessionModels.Open(ctx, value.WorkspaceID, value.ConversationID, value.TurnID, value.Model)
	if err != nil {
		return ErrUnavailable
	}
	defer closeModel()
	value.Model = bridgedModel
	if value.SmartApprovalModel != nil {
		bridgedSmart, closeSmart, smartErr := s.agentSessionModels.Open(ctx, value.WorkspaceID, value.ConversationID, value.TurnID+":smart-approval", *value.SmartApprovalModel)
		if smartErr != nil || closeSmart == nil {
			slog.Warn("open smart approval model bridge failed, falling back to session model",
				"workspaceId", value.WorkspaceID, "conversationId", value.ConversationID, "turnId", value.TurnID, "error", smartErr)
			value.SmartApprovalModel = nil
		} else {
			defer closeSmart()
			value.SmartApprovalModel = &bridgedSmart
		}
	}
	value.RuntimeGeneration = access.Generation
	request, err := agentRequest(ctx, principal, access.RuntimeEndpoint, agentbotv1.RunPath, value)
	if err != nil {
		return err
	}
	client := *s.client
	client.Timeout = 0 // 原生 Turn 跟随调用方取消；零值不添加整轮截止。
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	response, err := client.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return ErrUnavailable
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return agentHTTPError(response.StatusCode)
	}
	err = sessionstream.Read(ctx, response.Body, func(event agentbotv1.Event) error {
		event, err := redactAgentGitEvent(event, credentials)
		if err != nil {
			return err
		}
		return emit(event)
	})
	if errors.Is(err, sessionstream.ErrInvalidStream) {
		// The rejection reason and the sequence reached travel with the error
		// so the Turn boundary can log why the stream stopped; the message is
		// a fixed vocabulary and carries no frame content.
		return fmt.Errorf("%w: %s", ErrUnavailable, err)
	}
	return err
}

// RunAgentSidecar runs one read-only native session for the owner's current
// environment. It returns only the terminal response and never exposes
// the transient native session as a durable Conversation or Turn.
func (s *Service) RunAgentSidecar(ctx context.Context, principal iam.Principal, value agentbotv1.SidecarRunRequest) (agentbotv1.Event, error) {
	if err := authorize(principal, value.WorkspaceID, value.ConversationID); err != nil {
		return agentbotv1.Event{}, err
	}
	if value.RequestID == "" || value.RuntimeID == "" || value.Prompt == "" || value.TimeoutSeconds < 1 || value.TimeoutSeconds > 3600 {
		return agentbotv1.Event{}, ErrInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(value.TimeoutSeconds)*time.Second)
	defer cancel()
	access, err := s.scopedRuntime(ctx, principal, workspaceRuntimeRequest(value.WorkspaceID, value.ConversationID))
	defer access.release()
	if err != nil {
		return agentbotv1.Event{}, ErrUnavailable
	}
	if s.agentSessionModels == nil {
		return agentbotv1.Event{}, ErrUnavailable
	}
	bridgedModel, closeModel, err := s.agentSessionModels.Open(ctx, value.WorkspaceID, value.ConversationID, value.RequestID, value.Model)
	if err != nil || closeModel == nil {
		return agentbotv1.Event{}, ErrUnavailable
	}
	defer closeModel()
	value.Model, value.RuntimeGeneration = bridgedModel, access.Generation
	request, err := agentRequest(ctx, principal, access.RuntimeEndpoint, agentbotv1.SidecarRunPath, value)
	if err != nil {
		return agentbotv1.Event{}, err
	}
	client := *s.client
	client.Timeout = 0
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	response, err := client.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return agentbotv1.Event{}, ctx.Err()
		}
		return agentbotv1.Event{}, ErrUnavailable
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		if response.StatusCode == http.StatusConflict || response.StatusCode == http.StatusNotFound {
			return agentbotv1.Event{}, ErrSidecarStart
		}
		return agentbotv1.Event{}, agentHTTPError(response.StatusCode)
	}
	scanner := bufio.NewScanner(response.Body)
	scanner.Buffer(make([]byte, 4096), 256<<10)
	var sequence uint64
	var terminal agentbotv1.Event
	var uiArtifacts []json.RawMessage
	var total int
	for scanner.Scan() {
		total += len(scanner.Bytes())
		if total > 32<<20 || terminal.Kind != "" {
			return agentbotv1.Event{}, ErrUnavailable
		}
		var event agentbotv1.Event
		if json.Unmarshal(scanner.Bytes(), &event) != nil || event.Sequence != sequence+1 || !validAgentEvent(event) || event.Kind == "permission" {
			return agentbotv1.Event{}, ErrUnavailable
		}
		sequence = event.Sequence
		if event.Kind == "tool" && event.Status == "completed" && len(uiArtifacts) < 8 {
			var data struct {
				UIArtifact json.RawMessage `json:"uiArtifact"`
			}
			if json.Unmarshal(event.Data, &data) == nil && len(data.UIArtifact) > 0 && len(data.UIArtifact) <= 64<<10 && event.ToolID != "" && len(event.ToolID) <= 128 {
				encoded, _ := json.Marshal(map[string]any{"toolCallId": event.ToolID, "candidate": data.UIArtifact})
				uiArtifacts = append(uiArtifacts, encoded)
			}
		}
		if event.Kind == "completed" || event.Kind == "failed" {
			terminal = event
		}
	}
	if ctx.Err() != nil {
		return agentbotv1.Event{}, ctx.Err()
	}
	if scanner.Err() != nil || terminal.Kind == "" {
		return agentbotv1.Event{}, ErrUnavailable
	}
	if terminal.Kind == "failed" {
		switch terminal.ErrorCode {
		case "sidecar_capacity":
			return agentbotv1.Event{}, ErrSidecarCapacity
		case "sidecar_start_failed":
			return agentbotv1.Event{}, ErrSidecarStart
		case "sidecar_read_only_unsupported":
			return agentbotv1.Event{}, ErrSidecarReadOnlyUnsupported
		case "cancelled":
			return agentbotv1.Event{}, context.Canceled
		default:
			return agentbotv1.Event{}, ErrUnavailable
		}
	}
	terminal.Data, _ = json.Marshal(map[string]any{"uiArtifacts": uiArtifacts})
	return terminal, nil
}

func (s *Service) RespondAgentSessionPermission(ctx context.Context, principal iam.Principal, value agentbotv1.PermissionResponse) error {
	if err := authorize(principal, value.WorkspaceID, value.ConversationID); err != nil {
		return err
	}
	if value.TurnID == "" || value.RequestID == "" || value.OptionID == "" {
		return ErrInvalid
	}
	access, err := s.scopedRuntime(ctx, principal, workspaceRuntimeRequest(value.WorkspaceID, value.ConversationID))
	defer access.release()
	if err != nil {
		return err
	}
	value.RuntimeGeneration = access.Generation
	request, err := agentRequest(ctx, principal, access.RuntimeEndpoint, agentbotv1.PermissionPath, value)
	if err != nil {
		return err
	}
	client := *s.client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	response, err := client.Do(request)
	if err != nil {
		return ErrUnavailable
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return agentHTTPError(response.StatusCode)
	}
	return nil
}

func agentRequest(ctx context.Context, principal iam.Principal, endpoint RuntimeEndpoint, route string, value any) (*http.Request, error) {
	base, err := url.Parse(strings.TrimSpace(endpoint.BaseURL))
	if err != nil || base.User != nil || (base.Scheme != "http" && base.Scheme != "https") || base.Host == "" || endpoint.Generation == 0 {
		return nil, ErrUnavailable
	}
	base.Path, base.RawPath, base.RawQuery, base.Fragment = route, "", "", ""
	body, err := json.Marshal(value)
	if err != nil {
		return nil, ErrInvalid
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, base.String(), bytes.NewReader(body))
	if err != nil {
		return nil, ErrInvalid
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-Forwarded-User", principal.SubjectID)
	request.Header.Set("X-Fusion-Runtime-Generation", strconv.FormatUint(endpoint.Generation, 10))
	if endpoint.GroupID != "" {
		request.Header.Set("X-Fusion-Group-Id", endpoint.GroupID)
	}
	return request, nil
}

func agentHTTPError(status int) error {
	switch status {
	case http.StatusBadRequest:
		return ErrInvalid
	case http.StatusForbidden, http.StatusUnauthorized:
		return ErrForbidden
	case http.StatusConflict:
		return ErrConflict
	case http.StatusNotFound:
		return fmt.Errorf("%w: agent session runtime requires upgrade", ErrUnavailable)
	default:
		return ErrUnavailable
	}
}

func validAgentEvent(event agentbotv1.Event) bool { return sessionstream.ValidEvent(event) }
