// Package serverless exposes published Flow releases as durable, callable
// workspace functions. Every invocation creates a normal Task, so execution,
// credentials, policy, observability, and audit remain on the existing Task path.
package serverless

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	flowregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow"
	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

var (
	ErrInvalid   = errors.New("invalid serverless request")
	ErrForbidden = errors.New("serverless operation forbidden")
	ErrNotFound  = errors.New("serverless resource not found")
	ErrConflict  = errors.New("serverless revision conflict")

	idPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)
)

type Function struct {
	ID          string    `json:"id"`
	WorkspaceID string    `json:"workspaceId"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	FlowID      string    `json:"flowId"`
	FlowVersion string    `json:"flowVersion"`
	Repository  string    `json:"repository"`
	BaseBranch  string    `json:"baseBranch"`
	GatewayID   string    `json:"gatewayId"`
	Model       string    `json:"model"`
	RuntimeSize string    `json:"runtimeSize"`
	Enabled     bool      `json:"enabled"`
	CreatedBy   string    `json:"createdBy"`
	Revision    uint64    `json:"revision"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

type SaveFunctionRequest struct {
	Function         Function `json:"function"`
	ExpectedRevision uint64   `json:"expectedRevision"`
}

type Trigger struct {
	ID          string    `json:"id"`
	WorkspaceID string    `json:"workspaceId"`
	FunctionID  string    `json:"functionId"`
	Name        string    `json:"name"`
	Type        string    `json:"type"`
	Path        string    `json:"path,omitempty"`
	Enabled     bool      `json:"enabled"`
	CreatedBy   string    `json:"createdBy"`
	Revision    uint64    `json:"revision"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

type SaveTriggerRequest struct {
	Trigger          Trigger `json:"trigger"`
	ExpectedRevision uint64  `json:"expectedRevision"`
}

type Invocation struct {
	ID          string            `json:"id"`
	WorkspaceID string            `json:"workspaceId"`
	FunctionID  string            `json:"functionId"`
	TriggerID   string            `json:"triggerId,omitempty"`
	TaskID      string            `json:"taskId,omitempty"`
	Status      string            `json:"status"`
	Inputs      map[string]string `json:"inputs"`
	Failure     string            `json:"failure,omitempty"`
	CreatedBy   string            `json:"createdBy"`
	CreatedAt   time.Time         `json:"createdAt"`
	UpdatedAt   time.Time         `json:"updatedAt"`
}

type InvokeRequest struct {
	WorkspaceID string            `json:"workspaceId"`
	FunctionID  string            `json:"functionId"`
	TriggerID   string            `json:"triggerId,omitempty"`
	Inputs      map[string]string `json:"inputs"`
}

type Repository interface {
	ListFunctions(context.Context, string) ([]Function, error)
	GetFunction(context.Context, string, string) (Function, error)
	SaveFunction(context.Context, Function, uint64) (Function, error)
	DeleteFunction(context.Context, string, string, uint64) error
	ListTriggers(context.Context, string) ([]Trigger, error)
	GetTrigger(context.Context, string, string) (Trigger, error)
	SaveTrigger(context.Context, Trigger, uint64) (Trigger, error)
	DeleteTrigger(context.Context, string, string, uint64) error
	ListInvocations(context.Context, string) ([]Invocation, error)
	SaveInvocation(context.Context, Invocation) error
	UpdateInvocation(context.Context, Invocation) error
}

type TaskCreator interface {
	Create(context.Context, taskcontract.CreateRequest) (string, error)
}

type FlowResolver interface {
	Get(context.Context, string, string) (flowregistry.Definition, error)
}

type Service struct {
	repository Repository
	tasks      TaskCreator
	flows      FlowResolver
	now        func() time.Time
}

func New(repository Repository, tasks TaskCreator, flows FlowResolver) (*Service, error) {
	if repository == nil || tasks == nil || flows == nil {
		return nil, ErrInvalid
	}
	return &Service{repository: repository, tasks: tasks, flows: flows, now: time.Now}, nil
}

func (s *Service) ListFunctions(ctx context.Context, principal identity.Principal, workspaceID string) ([]Function, error) {
	if !canAccess(principal, workspaceID) {
		return nil, ErrForbidden
	}
	return s.repository.ListFunctions(ctx, workspaceID)
}

func (s *Service) SaveFunction(ctx context.Context, principal identity.Principal, request SaveFunctionRequest) (Function, error) {
	value := request.Function
	value.ID, value.WorkspaceID, value.Name = strings.TrimSpace(value.ID), strings.TrimSpace(value.WorkspaceID), strings.TrimSpace(value.Name)
	value.Description, value.FlowID, value.FlowVersion = strings.TrimSpace(value.Description), strings.TrimSpace(value.FlowID), strings.TrimSpace(value.FlowVersion)
	value.Repository, value.BaseBranch, value.GatewayID, value.Model = strings.TrimSpace(value.Repository), strings.TrimSpace(value.BaseBranch), strings.TrimSpace(value.GatewayID), strings.TrimSpace(value.Model)
	value.RuntimeSize = strings.TrimSpace(value.RuntimeSize)
	if value.RuntimeSize == "" {
		value.RuntimeSize = "standard"
	}
	if !principal.CanWriteWorkspace(value.WorkspaceID) {
		return Function{}, ErrForbidden
	}
	if !idPattern.MatchString(value.ID) || !idPattern.MatchString(value.RuntimeSize) || value.Name == "" || len(value.Name) > 120 || len(value.Description) > 500 || value.FlowID == "" || value.FlowVersion == "" || value.Repository == "" || value.BaseBranch == "" || value.GatewayID == "" || value.Model == "" {
		return Function{}, ErrInvalid
	}
	definition, err := s.flows.Get(ctx, value.WorkspaceID, value.FlowID)
	if err != nil {
		return Function{}, ErrInvalid
	}
	foundRelease := false
	for _, release := range definition.Releases {
		if release.Version == value.FlowVersion {
			foundRelease = true
			break
		}
	}
	if !foundRelease {
		return Function{}, ErrInvalid
	}
	now := s.now().UTC()
	if request.ExpectedRevision == 0 {
		value.CreatedBy, value.CreatedAt = principal.SubjectID, now
	} else {
		current, err := s.repository.GetFunction(ctx, value.WorkspaceID, value.ID)
		if err != nil {
			return Function{}, err
		}
		value.CreatedBy, value.CreatedAt = current.CreatedBy, current.CreatedAt
	}
	value.UpdatedAt = now
	return s.repository.SaveFunction(ctx, value, request.ExpectedRevision)
}

func (s *Service) DeleteFunction(ctx context.Context, principal identity.Principal, workspaceID, functionID string, expectedRevision uint64) error {
	if !principal.CanWriteWorkspace(workspaceID) {
		return ErrForbidden
	}
	return s.repository.DeleteFunction(ctx, workspaceID, functionID, expectedRevision)
}

func (s *Service) ListTriggers(ctx context.Context, principal identity.Principal, workspaceID string) ([]Trigger, error) {
	if !canAccess(principal, workspaceID) {
		return nil, ErrForbidden
	}
	return s.repository.ListTriggers(ctx, workspaceID)
}

func (s *Service) SaveTrigger(ctx context.Context, principal identity.Principal, request SaveTriggerRequest) (Trigger, error) {
	value := request.Trigger
	value.ID, value.WorkspaceID, value.FunctionID, value.Name, value.Type, value.Path = strings.TrimSpace(value.ID), strings.TrimSpace(value.WorkspaceID), strings.TrimSpace(value.FunctionID), strings.TrimSpace(value.Name), strings.TrimSpace(value.Type), strings.TrimSpace(value.Path)
	if !principal.CanWriteWorkspace(value.WorkspaceID) {
		return Trigger{}, ErrForbidden
	}
	if !idPattern.MatchString(value.ID) || !idPattern.MatchString(value.FunctionID) || value.Name == "" || len(value.Name) > 120 || value.Type != "manual" && value.Type != "http" || value.Type == "http" && (!strings.HasPrefix(value.Path, "/") || len(value.Path) > 160) {
		return Trigger{}, ErrInvalid
	}
	if _, err := s.repository.GetFunction(ctx, value.WorkspaceID, value.FunctionID); err != nil {
		return Trigger{}, err
	}
	now := s.now().UTC()
	if request.ExpectedRevision == 0 {
		value.CreatedBy, value.CreatedAt = principal.SubjectID, now
	} else {
		current, getErr := s.repository.GetTrigger(ctx, value.WorkspaceID, value.ID)
		if getErr != nil {
			return Trigger{}, getErr
		}
		value.CreatedBy, value.CreatedAt = current.CreatedBy, current.CreatedAt
	}
	value.UpdatedAt = now
	return s.repository.SaveTrigger(ctx, value, request.ExpectedRevision)
}

func (s *Service) DeleteTrigger(ctx context.Context, principal identity.Principal, workspaceID, triggerID string, expectedRevision uint64) error {
	if !principal.CanWriteWorkspace(workspaceID) {
		return ErrForbidden
	}
	return s.repository.DeleteTrigger(ctx, workspaceID, triggerID, expectedRevision)
}

func (s *Service) Invoke(ctx context.Context, principal identity.Principal, request InvokeRequest) (Invocation, error) {
	request.WorkspaceID, request.FunctionID, request.TriggerID = strings.TrimSpace(request.WorkspaceID), strings.TrimSpace(request.FunctionID), strings.TrimSpace(request.TriggerID)
	if !principal.CanWriteWorkspace(request.WorkspaceID) {
		return Invocation{}, ErrForbidden
	}
	if len(request.Inputs) > 100 {
		return Invocation{}, ErrInvalid
	}
	function, err := s.repository.GetFunction(ctx, request.WorkspaceID, request.FunctionID)
	if err != nil {
		return Invocation{}, err
	}
	if !function.Enabled {
		return Invocation{}, ErrForbidden
	}
	if request.TriggerID != "" {
		trigger, triggerErr := s.repository.GetTrigger(ctx, request.WorkspaceID, request.TriggerID)
		if triggerErr != nil {
			return Invocation{}, triggerErr
		}
		if trigger.FunctionID != function.ID || !trigger.Enabled {
			return Invocation{}, ErrForbidden
		}
	}
	for key, value := range request.Inputs {
		if strings.TrimSpace(key) == "" || len(key) > 120 || len(value) > 32<<10 {
			return Invocation{}, ErrInvalid
		}
	}
	definition, err := s.flows.Get(ctx, function.WorkspaceID, function.FlowID)
	if err != nil {
		return Invocation{}, fmt.Errorf("%w: resolve published Flow release: %v", ErrInvalid, err)
	}
	if err := flowregistry.ValidateReleaseInputs(definition, function.FlowVersion, request.Inputs); err != nil {
		return Invocation{}, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	id, err := randomID("invocation-")
	if err != nil {
		return Invocation{}, err
	}
	now := s.now().UTC()
	invocation := Invocation{ID: id, WorkspaceID: request.WorkspaceID, FunctionID: function.ID, TriggerID: request.TriggerID, Status: "starting", Inputs: cloneInputs(request.Inputs), CreatedBy: principal.SubjectID, CreatedAt: now, UpdatedAt: now}
	if err = s.repository.SaveInvocation(ctx, invocation); err != nil {
		return Invocation{}, err
	}
	taskID, createErr := s.tasks.Create(ctx, taskcontract.CreateRequest{IdempotencyKey: id, WorkspaceID: function.WorkspaceID, Title: function.Name, FlowID: function.FlowID, FlowVersion: function.FlowVersion, Repository: function.Repository, BaseBranch: function.BaseBranch, FlowInputs: cloneInputs(request.Inputs), ModelRef: taskcontract.ModelRef{GatewayID: function.GatewayID, Model: function.Model}, Documents: []taskcontract.TaskDocument{}, WorkItems: []taskcontract.WorkItem{}, CreatedByUserID: principal.SubjectID, RuntimeClass: "serverless", RuntimeSize: function.RuntimeSize, WorkloadID: function.ID})
	invocation.UpdatedAt = s.now().UTC()
	if createErr != nil {
		invocation.Status, invocation.Failure = "failed", createErr.Error()
	} else {
		invocation.Status, invocation.TaskID = "accepted", taskID
	}
	if updateErr := s.repository.UpdateInvocation(ctx, invocation); updateErr != nil {
		return Invocation{}, updateErr
	}
	if createErr != nil {
		return invocation, createErr
	}
	return invocation, nil
}

func (s *Service) InvokeTrigger(ctx context.Context, principal identity.Principal, workspaceID, triggerID string, inputs map[string]string) (Invocation, error) {
	trigger, err := s.repository.GetTrigger(ctx, strings.TrimSpace(workspaceID), strings.TrimSpace(triggerID))
	if err != nil {
		return Invocation{}, err
	}
	if trigger.Type != "http" {
		return Invocation{}, ErrInvalid
	}
	return s.Invoke(ctx, principal, InvokeRequest{WorkspaceID: trigger.WorkspaceID, FunctionID: trigger.FunctionID, TriggerID: trigger.ID, Inputs: inputs})
}

func (s *Service) ListInvocations(ctx context.Context, principal identity.Principal, workspaceID string) ([]Invocation, error) {
	if !canAccess(principal, workspaceID) {
		return nil, ErrForbidden
	}
	return s.repository.ListInvocations(ctx, workspaceID)
}

func canAccess(principal identity.Principal, workspaceID string) bool {
	return principal.SubjectID != "" && principal.CanAccessWorkspace(workspaceID)
}
func cloneInputs(value map[string]string) map[string]string {
	result := make(map[string]string, len(value))
	for key, item := range value {
		result[key] = item
	}
	return result
}
func randomID(prefix string) (string, error) {
	value := make([]byte, 10)
	if _, err := rand.Read(value); err != nil {
		return "", err
	}
	return prefix + hex.EncodeToString(value), nil
}
