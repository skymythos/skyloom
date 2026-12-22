package remotetask

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	taskpolicy "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/policy"
	executioncore "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/skybotpersonal"
	resource "github.com/SkyMythos-ai/fusion-harness/contracts/skybotpersonal/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
)

// PersonalTaskExecutor has no cloud fallback and accepts only an explicitly frozen model.
type PersonalTaskExecutor interface {
	CheckModel(context.Context, string, string, string, string) error
	Run(context.Context, string, skybotpersonal.Inference) (string, error)
}

// SetPersonalTaskExecutor is called during composition, before serving requests.
func (m *Manager) SetPersonalTaskExecutor(executor PersonalTaskExecutor) error {
	if m == nil || executor == nil {
		return errors.New("a task manager and personal task executor are required")
	}
	m.personalExecutor = executor
	return nil
}

func isPersonalTask(record persistedRecord) bool { return record.Request.ModelSource == "subscription" }

func validatePersonalTask(r taskcontract.CreateRequest) error {
	if !validPersonalTaskText(r) {
		return fmt.Errorf("%w: personal task requires title, text, workspace and idempotency key", executioncore.ErrInvalidIntent)
	}
	if !validPersonalTaskRuntime(r.RuntimeID, r.ModelRef.Model) {
		return fmt.Errorf("%w: unsupported personal runtime", executioncore.ErrInvalidIntent)
	}
	if r.ProjectID+r.FlowID+r.FlowVersion+r.GitConnectorID+r.Repository+r.BaseBranch+r.RuntimeClass+r.RuntimeSize+r.WorkloadID+r.LarkConnectionID+r.ModelRef.GatewayID != "" || r.ExecutionTarget != (taskcontract.ExecutionTarget{}) || r.LocalCLI != nil {
		return fmt.Errorf("%w: personal subscription tasks only support text input", executioncore.ErrInvalidIntent)
	}
	if len(r.FlowInputs)+len(r.Documents)+len(r.WorkItems)+len(r.KnowledgeBaseIDs)+len(r.ConnectorSelections) > 0 || r.ArtifactConfiguration != nil {
		return fmt.Errorf("%w: personal subscription tasks do not support cloud context or tools", executioncore.ErrInvalidIntent)
	}
	return nil
}

func validPersonalTaskRuntime(runtime, model string) bool {
	if strings.HasPrefix(model, "native:") {
		selected, ok := resource.NativeRuntime(model)
		return ok && runtime == selected
	}
	return agentruntime.SupportsPersonalSubscription(runtime)
}

// CreatePersonal is an explicit browser-only application port; Create rejects subscriptions.
func (m *Manager) CreatePersonal(ctx context.Context, r taskcontract.CreateRequest) (string, error) {
	if err := validatePersonalTask(r); err != nil {
		return "", err
	}
	request := CreateRequest{WorkspaceID: r.WorkspaceID, Title: r.Title, CreatedByUserID: r.CreatedByUserID, ModelSource: "subscription", IdempotencyKey: r.IdempotencyKey}
	authorized, err := m.authorizePersonalTask(ctx, request)
	if err != nil {
		return "", err
	}
	idHash := sha256.Sum256([]byte(r.WorkspaceID + "\x00" + r.CreatedByUserID + "\x00" + r.IdempotencyKey))
	taskID := "task-personal-" + hex.EncodeToString(idHash[:16])
	payload, _ := json.Marshal(r)
	fingerprint := sha256.Sum256(payload)
	digest := hex.EncodeToString(fingerprint[:])
	if existing, err := m.repository.Get(ctx, taskID); err == nil {
		return personalReplay(existing, digest)
	} else if !errors.Is(err, errRecordNotFound) {
		return "", err
	}
	if err = m.personalExecutor.CheckModel(authorized, r.CreatedByUserID, "skybot-task", r.RuntimeID, r.ModelRef.Model); err != nil {
		return "", err
	}
	record := m.newPersonalRecord(taskID, digest, request, r)
	saved, err := m.repository.Create(ctx, record)
	if errors.Is(err, errRecordConflict) {
		existing, readErr := m.repository.Get(ctx, taskID)
		if readErr != nil {
			return "", readErr
		}
		return personalReplay(existing, digest)
	}
	if err != nil {
		return "", err
	}
	m.cacheCreationRecord(saved)
	safego.Go(&m.wg, "personal-task-run", func() { m.runPersonalTask(context.WithoutCancel(authorized), saved) })
	return taskID, nil
}

func personalReplay(record persistedRecord, digest string) (string, error) {
	if record.Creation.RequestSHA256 != digest {
		return "", errors.Join(errCreationIdempotencyConflict, taskcontract.ErrTaskCreationConflict)
	}
	return record.TaskID, nil
}

func (m *Manager) newPersonalRecord(id, digest string, request CreateRequest, r taskcontract.CreateRequest) persistedRecord {
	now := m.now().UTC()
	model := ModelSelection{Source: "subscription", ProviderID: "openai-codex", ModelID: r.ModelRef.Model}
	if runtime, ok := resource.NativeRuntime(r.ModelRef.Model); ok {
		model.ProviderID = runtime
	}
	snapshot := TaskSnapshot{TaskID: id, WorkspaceID: r.WorkspaceID, CreatedByUserID: r.CreatedByUserID, Title: r.Title, Status: TaskRunning, Model: model, RuntimeGeneration: 1, ExecutionGeneration: 1, PersonalSubscription: &taskcontract.PersonalSubscription{RuntimeID: r.RuntimeID, Model: r.ModelRef.Model, Prompt: r.RequirementText}}
	return persistedRecord{TaskID: id, WorkspaceID: r.WorkspaceID, SandboxID: id, Request: request, Model: model, RuntimeGeneration: 1, ActiveExecutionGeneration: 1, PersonalDeadline: now.Add(5 * time.Minute), ListSnapshot: &snapshot, Creation: CreationState{RunID: id, IdempotencyKey: r.IdempotencyKey, RequestSHA256: digest, Status: CreationSucceeded, Step: CreationDone, AcceptedAt: now, UpdatedAt: now}}
}

func validPersonalTaskText(r taskcontract.CreateRequest) bool {
	if r.ModelSource != "subscription" || len(r.RequirementText) > 64000 {
		return false
	}
	for _, value := range []string{r.WorkspaceID, r.CreatedByUserID, r.Title, r.RequirementText, r.IdempotencyKey} {
		if strings.TrimSpace(value) == "" {
			return false
		}
	}
	return true
}
func (m *Manager) authorizePersonalTask(ctx context.Context, r CreateRequest) (context.Context, error) {
	if m.personalExecutor == nil || m.authorizeCreation == nil {
		return nil, taskpolicy.ErrUnavailable
	}
	authorized, err := m.authorizeCreation(ctx, r)
	if err != nil {
		return nil, err
	}
	if authorized == nil {
		return nil, taskpolicy.ErrUnavailable
	}
	p, ok := iam.PrincipalFromContext(authorized)
	if !ok || p.SubjectID != r.CreatedByUserID || !p.CanWriteWorkspace(r.WorkspaceID) || p.IsService() {
		return nil, taskpolicy.ErrForbidden
	}
	return authorized, nil
}

func authorizeTaskDelete(ctx context.Context, workspaceID string, record persistedRecord) error {
	if iam.DeleteScopeFor(ctx, workspaceID) == iam.DeleteScopeOwn {
		if p, ok := iam.PrincipalFromContext(ctx); ok && record.Request.CreatedByUserID != p.SubjectID {
			return taskpolicy.ErrForbidden
		}
	}
	return nil
}
