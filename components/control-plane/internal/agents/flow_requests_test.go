package agentsservice

import (
	"errors"
	"strings"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/openapikey"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

func TestRequestFlowRunReplaysByRequestDigestAcrossPublications(t *testing.T) {
	q := eventQueueFixture(t)
	caller := FlowCaller{Kind: "token", TokenID: "token-a", WorkspaceID: "w", DefinitionID: "first", Owner: "member"}
	first, replayed, err := q.RequestFlowRun(t.Context(), caller, "w", "first", 0, map[string]any{"value": "same"}, "request-a")
	if err != nil || replayed || first.Revision != 1 {
		t.Fatalf("first request = %#v replayed=%v err=%v", first, replayed, err)
	}
	publishNextRevision(t, q, "first")
	replayedReceipt, replayed, err := q.RequestFlowRun(t.Context(), caller, "w", "first", 0, map[string]any{"value": "same"}, "request-a")
	if err != nil || !replayed || replayedReceipt != first {
		t.Fatalf("replay = %#v replayed=%v err=%v", replayedReceipt, replayed, err)
	}
	if _, _, err = q.RequestFlowRun(t.Context(), caller, "w", "first", 0, map[string]any{"value": "different"}, "request-a"); !errors.Is(err, ErrConflict) {
		t.Fatalf("conflicting replay error = %v", err)
	}
}

func TestAPIRunAdmissionAppliesBusyTokenAndPauseChecks(t *testing.T) {
	t.Run("busy skip", func(t *testing.T) {
		q := eventQueueFixture(t)
		publishWithPolicy(t, q, "busy-api", &automation.Policy{MaxConcurrentRuns: 1, WhenBusy: "skip"})
		manualRun(t, q, "busy-api", "active")
		caller, _ := createFlowTokenCaller(t, q, "busy-api")
		receipt := requestAndConsumeAPI(t, q, caller, "busy-api", "api-busy")
		if receipt.Status != "skipped" || receipt.Reason != "skipped_busy" {
			t.Fatalf("busy receipt = %#v", receipt)
		}
	})
	t.Run("revoked token", func(t *testing.T) {
		q := eventQueueFixture(t)
		caller, keySvc := createFlowTokenCaller(t, q, "first")
		if _, _, err := q.RequestFlowRun(t.Context(), caller, "w", "first", 0, map[string]any{"value": "api"}, "api-revoked"); err != nil {
			t.Fatal(err)
		}
		if _, err := keySvc.Revoke(t.Context(), principal(iam.WorkspaceAdmin), "w", caller.TokenID, 1); err != nil {
			t.Fatal(err)
		}
		routeAndConsume(t, q)
		receipt, _, err := q.flowRequest(t.Context(), "w", FlowAPISourcePrefix+caller.TokenID, "api-revoked",
			flowRequestDigest("first", 0, map[string]any{"value": "api"}))
		if err != nil || receipt.Status != "canceled" || receipt.Reason != "token_revoked" {
			t.Fatalf("revoked receipt = %#v err=%v", receipt, err)
		}
	})
	t.Run("paused definition", func(t *testing.T) {
		q := eventQueueFixture(t)
		caller, _ := createFlowTokenCaller(t, q, "first")
		if _, _, err := q.RequestFlowRun(t.Context(), caller, "w", "first", 0, map[string]any{"value": "api"}, "api-paused"); err != nil {
			t.Fatal(err)
		}
		if err := q.Store.SetPaused(t.Context(), "w", "first", true); err != nil {
			t.Fatal(err)
		}
		routeAndConsume(t, q)
		receipt, _, err := q.flowRequest(t.Context(), "w", FlowAPISourcePrefix+caller.TokenID, "api-paused",
			flowRequestDigest("first", 0, map[string]any{"value": "api"}))
		if err != nil {
			t.Fatal(err)
		}
		if receipt.Status != "canceled" || receipt.Reason != "definition_paused" {
			t.Fatalf("paused receipt = %#v", receipt)
		}
	})
}

func TestFlowRunRequestValidationHelpers(t *testing.T) {
	inputErr := inputValidationError(errors.New(`parameter "value~name" is invalid`))
	var validationErr *InputValidationError
	if !errors.As(inputErr, &validationErr) || !errors.Is(inputErr, ErrInvalidInputs) {
		t.Fatalf("inputValidationError = %v", inputErr)
	}
	if inputErr.Error() != "flow run inputs are invalid" || validationErr.Errors[0].Path != "/inputs/value~0name" {
		t.Fatalf("validation error = %#v", validationErr)
	}

	token := FlowCaller{Kind: "token", TokenID: "token", WorkspaceID: "w", DefinitionID: "first", Owner: "member"}
	if _, err := flowRequestSource(token, "w", "second"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("cross-flow error = %v", err)
	}
	if _, err := flowCallerSource(FlowCaller{Kind: "unknown"}, "w"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("unknown caller error = %v", err)
	}
}

func TestRequestFlowRunRejectsCallerAndKey(t *testing.T) {
	queue := &EventQueue{}
	valid := FlowCaller{Kind: "token", TokenID: "token", WorkspaceID: "w", DefinitionID: "first", Owner: "member"}
	tests := []struct {
		name   string
		caller FlowCaller
		key    string
		want   error
	}{
		{"cross flow", FlowCaller{Kind: "token", TokenID: "token", WorkspaceID: "w", DefinitionID: "second", Owner: "member"}, "key", ErrForbidden},
		{"missing owner", FlowCaller{Kind: "token", TokenID: "token", WorkspaceID: "w"}, "key", ErrForbidden},
		{"empty key", valid, "", ErrInvalid},
		{"long key", valid, strings.Repeat("k", 201), ErrInvalid},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, _, err := queue.RequestFlowRun(t.Context(), test.caller, "w", "first", 0, nil, test.key)
			if !errors.Is(err, test.want) {
				t.Fatalf("RequestFlowRun error = %v, want %v", err, test.want)
			}
		})
	}
}

func TestRequestFlowRunRejectsUnavailableFlowAndInputs(t *testing.T) {
	t.Run("missing flow", func(t *testing.T) {
		queue := eventQueueFixture(t)
		caller := FlowCaller{Kind: "token", TokenID: "token", WorkspaceID: "w", Owner: "member"}
		_, _, err := queue.RequestFlowRun(t.Context(), caller, "w", "missing", 0, nil, "missing")
		if !errors.Is(err, ErrNotFound) {
			t.Fatalf("RequestFlowRun error = %v", err)
		}
	})
	t.Run("paused flow", func(t *testing.T) {
		queue := eventQueueFixture(t)
		if err := queue.Store.SetPaused(t.Context(), "w", "first", true); err != nil {
			t.Fatal(err)
		}
		caller := FlowCaller{Kind: "token", TokenID: "token", WorkspaceID: "w", DefinitionID: "first", Owner: "member"}
		_, _, err := queue.RequestFlowRun(t.Context(), caller, "w", "first", 0, nil, "paused")
		if !errors.Is(err, ErrFlowPaused) {
			t.Fatalf("RequestFlowRun error = %v", err)
		}
	})
	t.Run("missing revision", func(t *testing.T) {
		queue := eventQueueFixture(t)
		caller := FlowCaller{Kind: "token", TokenID: "token", WorkspaceID: "w", DefinitionID: "first", Owner: "member"}
		_, _, err := queue.RequestFlowRun(t.Context(), caller, "w", "first", 99, nil, "revision")
		if !errors.Is(err, ErrNotFound) {
			t.Fatalf("RequestFlowRun error = %v", err)
		}
	})
	t.Run("invalid inputs", func(t *testing.T) {
		queue := eventQueueFixture(t)
		caller := FlowCaller{Kind: "token", TokenID: "token", WorkspaceID: "w", DefinitionID: "first", Owner: "member"}
		_, _, err := queue.RequestFlowRun(t.Context(), caller, "w", "first", 0, map[string]any{"value": 3}, "inputs")
		if _, ok := errors.AsType[*InputValidationError](err); !ok {
			t.Fatalf("RequestFlowRun error = %v", err)
		}
	})
}

func TestFlowRunReceiptRejectsCallerAndMissingRequest(t *testing.T) {
	queue := eventQueueFixture(t)
	if _, err := queue.FlowRunReceipt(t.Context(), FlowCaller{Kind: "token"}, "w", "missing"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("invalid caller error = %v", err)
	}
	caller := FlowCaller{Kind: "token", TokenID: "token", WorkspaceID: "w", Owner: "member"}
	if _, err := queue.FlowRunReceipt(t.Context(), caller, "w", "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing receipt error = %v", err)
	}
}

func publishNextRevision(t *testing.T, q *EventQueue, id string) {
	t.Helper()
	def, err := q.Store.GetDefinition(t.Context(), "w", id)
	if err != nil {
		t.Fatal(err)
	}
	def.Revision = 2
	if _, err = q.Store.SaveDefinition(t.Context(), def, 1); err != nil {
		t.Fatal(err)
	}
	revision, err := automation.Freeze(def, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = q.Store.Publish(t.Context(), revision); err != nil {
		t.Fatal(err)
	}
}

func createFlowTokenCaller(t *testing.T, q *EventQueue, definition string) (FlowCaller, openapikey.Service) {
	t.Helper()
	days := 30
	svc := openapikey.Service{Store: openapikey.PostgresStore{Pool: q.Store.Pool}, TouchSync: true}
	grant := openapikey.Grant{Scope: openapikey.ScopeAutomationRunsCreate, ResourceType: openapikey.ResourceWorkspace}
	if definition != "" {
		grant = openapikey.Grant{Scope: openapikey.ScopeAutomationRunsCreate, ResourceType: openapikey.ResourceAutomationFlow, ResourceIDs: []string{definition}}
	}
	created, err := svc.Create(t.Context(), principal(iam.WorkspaceAdmin), openapikey.CreateInput{
		WorkspaceID: "w", Name: "test", ExpiresInDays: &days, Grants: []openapikey.Grant{grant},
	})
	if err != nil {
		t.Fatal(err)
	}
	return FlowCaller{Kind: "token", TokenID: created.Key.ID, WorkspaceID: "w", DefinitionID: definition, Owner: "member"}, svc
}

func requestAndConsumeAPI(t *testing.T, q *EventQueue, caller FlowCaller, definition, key string) FlowRunReceipt {
	t.Helper()
	if _, _, err := q.RequestFlowRun(t.Context(), caller, "w", definition, 0, map[string]any{"value": "api"}, key); err != nil {
		t.Fatal(err)
	}
	routeAndConsume(t, q)
	receipt, _, err := q.flowRequest(t.Context(), "w", FlowAPISourcePrefix+caller.TokenID, key,
		flowRequestDigest(definition, 0, map[string]any{"value": "api"}))
	if err != nil {
		t.Fatal(err)
	}
	return receipt
}

func routeAndConsume(t *testing.T, q *EventQueue) {
	t.Helper()
	routeAll(t, q)
	if worked, err := q.ConsumeOne(t.Context()); err != nil || !worked {
		t.Fatalf("ConsumeOne = %v, %v", worked, err)
	}
}
