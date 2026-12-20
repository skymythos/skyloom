package automation

import (
	"fmt"
	"strings"
	"time"
)

const (
	// WaitPreStartApproval pauses execution before starting a node until an authorized human decision arrives.
	WaitPreStartApproval = "pre_start_approval"
	// WaitEmployeeInvocation pauses a DAG node after dispatching an external employee invocation.
	WaitEmployeeInvocation = "employee_invocation"
	// WaitWorkflowTask pauses a DAG node after creating a child workflow task.
	WaitWorkflowTask = "workflow_task"
	// WaitExternalCallback pauses a DAG node until an external webhook/callback arrives.
	WaitExternalCallback = "external_callback"

	// DefaultExternalWaitMinutes is the default suspension expiry (7 days).
	DefaultExternalWaitMinutes = 7 * 24 * 60
	// MaxExternalWaitMinutes caps configurable suspension expiry at 30 days.
	MaxExternalWaitMinutes = 30 * 24 * 60

	maxExternalWaitFieldLen = 256
)

// ExternalWait records a typed non-local wait checkpoint on a WorkNode without holding sandbox compute.
type ExternalWait struct {
	Kind           string    `json:"kind"`
	WaitID         string    `json:"waitId"`
	IdempotencyKey string    `json:"idempotencyKey,omitempty"`
	ExecutionRef   string    `json:"executionRef,omitempty"`
	InvocationID   string    `json:"invocationId,omitempty"`
	RoleReleaseRef string    `json:"roleReleaseRef,omitempty"`
	TaskID         string    `json:"taskId,omitempty"`
	CallbackKey    string    `json:"callbackKey,omitempty"`
	WaitRevision   uint64    `json:"waitRevision,omitempty"`
	RequestedAt    time.Time `json:"requestedAt,omitzero"`
	ExpiresAt      time.Time `json:"expiresAt,omitzero"`
}

// ExternalWaitResolution supplies a fenced completion/decision for a parked ExternalWait upon resume.
type ExternalWaitResolution struct {
	NodeID       string         `json:"nodeId"`
	WaitID       string         `json:"waitId"`
	WaitRevision uint64         `json:"waitRevision,omitempty"`
	Approved     bool           `json:"approved,omitempty"`
	Output       map[string]any `json:"output,omitempty"`
	Failed       bool           `json:"failed,omitempty"`
	Failure      string         `json:"failure,omitempty"`
}

// Validate checks wait kind, bounded non-secret binding fields, and required kind-specific identifiers.
func (w ExternalWait) Validate() error {
	if err := w.validateCommonFields(); err != nil {
		return err
	}
	return w.validateKindBindings()
}

func (w ExternalWait) validateCommonFields() error {
	if strings.TrimSpace(w.WaitID) == "" || len(w.WaitID) > maxExternalWaitFieldLen {
		return fmt.Errorf("%w: waitId is required", ErrInvalidRunJournal)
	}
	for _, field := range []string{w.IdempotencyKey, w.ExecutionRef, w.InvocationID, w.RoleReleaseRef, w.TaskID, w.CallbackKey} {
		if len(field) > maxExternalWaitFieldLen {
			return fmt.Errorf("%w: external wait field exceeds limit", ErrInvalidRunJournal)
		}
	}
	return nil
}

func (w ExternalWait) validateKindBindings() error {
	switch w.Kind {
	case WaitPreStartApproval:
		return nil
	case WaitEmployeeInvocation:
		return requireNonEmptyWaitFields(w.Kind, w.ExecutionRef, w.InvocationID)
	case WaitWorkflowTask:
		return requireNonEmptyWaitFields(w.Kind, w.TaskID, w.IdempotencyKey)
	case WaitExternalCallback:
		return requireNonEmptyWaitFields(w.Kind, w.CallbackKey)
	default:
		return fmt.Errorf("%w: unknown external wait kind %q", ErrInvalidRunJournal, w.Kind)
	}
}

func requireNonEmptyWaitFields(kind string, values ...string) error {
	for _, v := range values {
		if strings.TrimSpace(v) == "" {
			return fmt.Errorf("%w: %s external wait is missing required binding fields", ErrInvalidRunJournal, kind)
		}
	}
	return nil
}

// HasExternalWait reports whether run is waiting on at least one typed ExternalWait node.
func HasExternalWait(run Run) bool {
	for _, node := range run.Nodes {
		if node.Status == StatusWaiting && node.Wait != nil {
			return true
		}
	}
	return false
}

// EffectiveWaitTTL returns the external wait timeout window for policy (defaulting to 7 days).
func EffectiveWaitTTL(p *Policy) time.Duration {
	if p != nil && p.MaxWaitMinutes > 0 {
		return time.Duration(p.MaxWaitMinutes) * time.Minute
	}
	return time.Duration(DefaultExternalWaitMinutes) * time.Minute
}
