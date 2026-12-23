package conversationworkspace

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	workspaceedit "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/edit/v1"
)

func (service *Service) GetEditControl(ctx context.Context, principal iam.Principal, value workspaceedit.ControlRequest) (workspaceedit.Control, error) {
	if err := validateControlRequest(principal, value); err != nil {
		return workspaceedit.Control{}, err
	}
	query := controlQuery(value)
	var result workspaceedit.Control
	_, err := service.request(ctx, principal, http.MethodGet, "/internal/v1/session-workspaces/edit-control", query, nil, &result)
	return result, err
}

func (service *Service) AcquireEditControl(ctx context.Context, principal iam.Principal, value workspaceedit.ControlRequest) (workspaceedit.Control, error) {
	return service.writeEditControl(ctx, principal, "/internal/v1/session-workspaces/edit-control/acquire", value)
}

func (service *Service) RenewEditControl(ctx context.Context, principal iam.Principal, value workspaceedit.ControlRequest) (workspaceedit.Control, error) {
	return service.writeEditControl(ctx, principal, "/internal/v1/session-workspaces/edit-control/renew", value)
}

func (service *Service) ReleaseEditControl(ctx context.Context, principal iam.Principal, value workspaceedit.ControlRequest) (workspaceedit.Control, error) {
	return service.writeEditControl(ctx, principal, "/internal/v1/session-workspaces/edit-control/release", value)
}

func (service *Service) writeEditControl(ctx context.Context, principal iam.Principal, endpoint string, value workspaceedit.ControlRequest) (workspaceedit.Control, error) {
	if err := validateControlRequest(principal, value); err != nil {
		return workspaceedit.Control{}, err
	}
	body, err := json.Marshal(value)
	if err != nil {
		return workspaceedit.Control{}, ErrInvalid
	}
	var result workspaceedit.Control
	_, err = service.request(ctx, principal, http.MethodPost, endpoint, nil, bytes.NewReader(body), &result)
	return result, err
}

func (service *Service) GetFileEditStatus(ctx context.Context, principal iam.Principal, value workspaceedit.StatusRequest) (workspaceedit.FileEditResult, error) {
	if err := validateStatusRequest(principal, value); err != nil {
		return workspaceedit.FileEditResult{}, err
	}
	query := url.Values{
		"workspaceId": {value.WorkspaceID}, "conversationId": {value.ConversationID},
		"clientId": {value.ClientID}, "scope": {value.Scope}, "requestId": {value.RequestID},
	}
	var result workspaceedit.FileEditResult
	_, err := service.request(ctx, principal, http.MethodGet, "/internal/v1/session-workspaces/file-edit-status", query, nil, &result)
	if err != nil {
		return workspaceedit.FileEditResult{}, err
	}
	if result.Phase == "" {
		return workspaceedit.FileEditResult{}, ErrUnavailable
	}
	return result, nil
}

func (service *Service) ReconcileFileEdit(ctx context.Context, principal iam.Principal, value workspaceedit.ReconcileRequest) (workspaceedit.FileEditResult, error) {
	if err := validateStatusRequest(principal, value.StatusRequest); err != nil {
		return workspaceedit.FileEditResult{}, err
	}
	if value.Resolution != "" && value.Resolution != "adopt_current" {
		return workspaceedit.FileEditResult{}, ErrInvalid
	}
	body, err := json.Marshal(value)
	if err != nil {
		return workspaceedit.FileEditResult{}, ErrInvalid
	}
	var result workspaceedit.FileEditResult
	_, err = service.request(ctx, principal, http.MethodPost, "/internal/v1/session-workspaces/file-edit-reconcile", nil, bytes.NewReader(body), &result)
	if err != nil {
		return workspaceedit.FileEditResult{}, err
	}
	if result.Phase == "" {
		return workspaceedit.FileEditResult{}, ErrUnavailable
	}
	return result, nil
}

func validateControlRequest(principal iam.Principal, value workspaceedit.ControlRequest) error {
	if err := authorize(principal, value.WorkspaceID, value.ConversationID); err != nil {
		return err
	}
	if !validIdentifier(value.ClientID) || (value.GrantID != "" && !validIdentifier(value.GrantID)) {
		return ErrInvalid
	}
	return nil
}

func validateStatusRequest(principal iam.Principal, value workspaceedit.StatusRequest) error {
	if err := authorize(principal, value.WorkspaceID, value.ConversationID); err != nil {
		return err
	}
	if !validIdentifier(value.ClientID) || !validIdentifier(value.RequestID) || !validScope(Scope(value.Scope)) {
		return ErrInvalid
	}
	return nil
}

func controlQuery(value workspaceedit.ControlRequest) url.Values {
	query := url.Values{
		"workspaceId": {value.WorkspaceID}, "conversationId": {value.ConversationID}, "clientId": {value.ClientID},
	}
	if value.GrantID != "" {
		query.Set("grantId", value.GrantID)
	}
	if value.Fence != 0 {
		query.Set("fence", strconv.FormatUint(value.Fence, 10))
	}
	return query
}
