package diagnosticexecution_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	diagnosticexecution "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/diagnosticexecution"
	diagnosticexecutiontest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/diagnosticexecutiontest"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic/codemode"
)

func persistExecution(t *testing.T, service *diagnosticexecution.Service, request sandboxdiagnostic.Request, id string) diagnosticexecution.Receipt {
	t.Helper()
	for _, phase := range []string{"accepted", "terminal"} {
		artifact := changeArtifact(t, fixtureArtifact(t, request, phase), func(record *codemode.Record) { record.ID = id })
		artifact.ExecutionID = id
		if _, err := service.Accept(t.Context(), request, artifact); err != nil {
			t.Fatal(err)
		}
	}
	receipt, _, err := service.Read(t.Context(), diagnosticexecution.ScopeOf(request), id, "terminal")
	if err != nil {
		t.Fatal(err)
	}
	return receipt
}

func originQuery(request sandboxdiagnostic.Request) diagnosticexecution.OriginQuery {
	return diagnosticexecution.OriginQuery{UserID: request.UserID, WorkspaceID: request.Target.WorkspaceID, ConversationID: request.Origin.ConversationID, TurnID: request.Origin.TurnID, Limit: 10}
}

func TestPostgresOriginLookupPagesAllDelegationsAndRechecksScope(t *testing.T) {
	repository, _ := postgresFixture(t)
	testOriginLookup(t, repository)
}

func TestMemoryOriginLookupPagesAllDelegationsAndRechecksScope(t *testing.T) {
	testOriginLookup(t, diagnosticexecutiontest.NewMemoryRepository())
}

func testOriginLookup(t *testing.T, repository diagnosticexecution.Repository) {
	t.Helper()
	service, _, request := fixtureService(repository)
	first := persistExecution(t, service, request, "11111111111111111111111111111111")
	other := request
	other.DelegationID = "other-delegation"
	second := persistExecution(t, service, other, "22222222222222222222222222222222")
	query := originQuery(request)
	query.Limit = 1
	page, err := service.ForOriginPage(t.Context(), query)
	if err != nil || len(page.Receipts) != 1 || page.NextCursor == "" {
		t.Fatalf("first page: %#v %v", page, err)
	}
	query.Cursor = page.NextCursor
	next, err := service.ForOriginPage(t.Context(), query)
	if err != nil || len(next.Receipts) != 1 || next.Receipts[0].ID == page.Receipts[0].ID {
		t.Fatalf("next page: %#v %v", next, err)
	}
	query = originQuery(request)
	query.DelegationID, query.ExecutionID = request.DelegationID, first.ExecutionID
	found, err := service.Find(t.Context(), query)
	if err != nil || found.ID != first.ID {
		t.Fatalf("source lookup: %#v %v", found, err)
	}
	query.DelegationID = other.DelegationID
	if _, err = service.Find(t.Context(), query); !errors.Is(err, diagnosticexecution.ErrNotFound) {
		t.Fatalf("cross delegation: %v", err)
	}
	query = originQuery(request)
	query.UserID = "other-user"
	if values, err := service.ForOrigin(t.Context(), query); err != nil || len(values) != 0 {
		t.Fatalf("other owner visible: %#v %v", values, err)
	}
	deniedDelegation := page.Receipts[0].Scope.DelegationID
	service.Authorize = func(_ context.Context, scope diagnosticexecution.Scope) error {
		if scope.DelegationID == deniedDelegation {
			return diagnosticexecution.ErrDenied
		}
		return nil
	}
	query = originQuery(request)
	query.Limit = 1
	filtered, err := service.ForOriginPage(t.Context(), query)
	if err != nil || len(filtered.Receipts) != 0 || filtered.NextCursor == "" {
		t.Fatalf("filtered page lost progress: %#v %v", filtered, err)
	}
	query.Cursor = filtered.NextCursor
	visible, err := service.ForOriginPage(t.Context(), query)
	if err != nil || len(visible.Receipts) != 1 || visible.Receipts[0].Scope.DelegationID == deniedDelegation {
		t.Fatalf("legal source unreachable: %#v %v", visible, err)
	}
	query.Cursor = visible.NextCursor
	last, err := service.ForOriginPage(t.Context(), query)
	if err != nil || len(last.Receipts) != 0 || last.NextCursor != "" {
		t.Fatalf("scan did not terminate: %#v %v", last, err)
	}
	if first.ID == second.ID {
		t.Fatal("distinct delegations collided")
	}
}

func TestOriginLookupRejectsInsufficientOrOversizedFilters(t *testing.T) {
	service, _, request := fixtureService(diagnosticexecutiontest.NewMemoryRepository())
	query := originQuery(request)
	query.UserID = ""
	if _, err := service.ForOrigin(t.Context(), query); !errors.Is(err, diagnosticexecution.ErrInvalid) {
		t.Fatalf("missing owner: %v", err)
	}
	query = originQuery(request)
	query.ProjectID = strings.Repeat("p", 513)
	if _, err := service.ForOrigin(t.Context(), query); !errors.Is(err, diagnosticexecution.ErrInvalid) {
		t.Fatalf("oversized project: %v", err)
	}
	query = originQuery(request)
	if _, err := service.Find(t.Context(), query); !errors.Is(err, diagnosticexecution.ErrInvalid) {
		t.Fatalf("underspecified source: %v", err)
	}
}

func TestOriginIdentityPreservesExtraMethodFields(t *testing.T) {
	service, _, request := fixtureService(diagnosticexecutiontest.NewMemoryRepository())
	artifact := changeArtifact(t, fixtureArtifact(t, request, "accepted"), func(record *codemode.Record) {
		identity := map[string]any{}
		_ = json.Unmarshal([]byte(record.Identity), &identity)
		identity["methodId"], identity["methodRevision"] = "method", "3"
		raw, _ := json.Marshal(identity)
		record.Identity = string(raw)
	})
	if _, err := service.Accept(t.Context(), request, artifact); err != nil {
		t.Fatalf("trusted scope rejected method binding: %v", err)
	}
}
