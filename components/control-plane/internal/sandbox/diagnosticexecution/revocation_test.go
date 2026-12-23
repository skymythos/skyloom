package diagnosticexecution_test

import (
	"errors"
	diagnosticexecution "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/diagnosticexecution"
	diagnosticexecutiontest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/diagnosticexecutiontest"
	"testing"
)

func TestPrivateBodyReadDetectsConcurrentReceiptRevocation(t *testing.T) {
	service, bodies, request := fixtureService(diagnosticexecutiontest.NewMemoryRepository())
	artifact := fixtureArtifact(t, request, "accepted")
	if _, err := service.Accept(t.Context(), request, artifact); err != nil {
		t.Fatal(err)
	}
	bodies.onGet = func() {
		if err := service.Repository.Revoke(t.Context(), diagnosticexecution.ScopeOf(request)); err != nil {
			t.Error(err)
		}
	}
	if _, body, err := service.Read(t.Context(), diagnosticexecution.ScopeOf(request), artifact.ExecutionID, "accepted"); !errors.Is(err, diagnosticexecution.ErrDenied) || body != nil {
		t.Fatalf("concurrent receipt revocation leaked body: %v", err)
	}
}
