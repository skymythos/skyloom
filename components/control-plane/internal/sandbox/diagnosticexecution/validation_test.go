package diagnosticexecution_test

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	diagnosticexecution "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/diagnosticexecution"
	diagnosticexecutiontest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/diagnosticexecutiontest"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic/codemode"
)

func changeArtifact(t *testing.T, artifact sandboxdiagnostic.ExecutionArtifact, change func(*codemode.Record)) sandboxdiagnostic.ExecutionArtifact {
	t.Helper()
	var record codemode.Record
	if err := json.Unmarshal(artifact.Body, &record); err != nil {
		t.Fatal(err)
	}
	change(&record)
	raw, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	artifact.Body, artifact.Digest = raw, diagnosticexecution.DigestBytes(raw)
	return artifact
}

func TestAcceptRejectsScopeForgeryAndChangedTerminalSource(t *testing.T) {
	service, bodies, request := fixtureService(diagnosticexecutiontest.NewMemoryRepository())
	accepted := fixtureArtifact(t, request, "accepted")
	if _, err := service.Accept(t.Context(), request, accepted); err != nil {
		t.Fatal(err)
	}
	forged := changeArtifact(t, accepted, func(record *codemode.Record) {
		identity := diagnosticexecution.ScopeOf(request)
		identity.Target.ExecutionGeneration++
		raw, _ := json.Marshal(identity)
		record.Identity = string(raw)
	})
	if _, err := service.Accept(t.Context(), request, forged); !errors.Is(err, diagnosticexecution.ErrDenied) {
		t.Fatalf("forged generation accepted: %v", err)
	}
	changed := changeArtifact(t, fixtureArtifact(t, request, "terminal"), func(record *codemode.Record) {
		record.Request.Code = "export default () => 123"
		record.Execution.SourceCode = record.Request.Code
		record.Execution.SourceDigest = codemode.Digest(record.Request.Code)
	})
	if _, err := service.Accept(t.Context(), request, changed); !errors.Is(err, diagnosticexecution.ErrConflict) {
		t.Fatalf("rewritten terminal source accepted: %v", err)
	}
	if len(bodies.values) != 1 {
		t.Fatal("rejected evidence wrote private objects")
	}
}

func TestAcceptRejectsMalformedEvidenceBeforeStorage(t *testing.T) {
	changes := []struct {
		name   string
		change func(*codemode.Record)
	}{
		{"invalid execution id", func(r *codemode.Record) { r.ID = "gggggggggggggggggggggggggggggggg" }},
		{"unsupported version", func(r *codemode.Record) { r.Version = 2 }},
		{"missing runtime", func(r *codemode.Record) { r.RuntimeDigest = "" }},
		{"invalid accepted state", func(r *codemode.Record) { r.State = "completed" }},
		{"unexpected terminal", func(r *codemode.Record) { r.Execution = &codemode.Result{Status: "completed"} }},
	}
	for _, test := range changes {
		t.Run(test.name, func(t *testing.T) {
			service, bodies, request := fixtureService(diagnosticexecutiontest.NewMemoryRepository())
			artifact := changeArtifact(t, fixtureArtifact(t, request, "accepted"), test.change)
			if _, err := service.Accept(t.Context(), request, artifact); !errors.Is(err, diagnosticexecution.ErrInvalid) {
				t.Fatalf("invalid artifact: %v", err)
			}
			if len(bodies.values) != 0 {
				t.Fatal("invalid body stored")
			}
		})
	}
}

func TestAcceptedOnlyIsNotLearnableAndExpiryDeniesRead(t *testing.T) {
	service, _, request := fixtureService(diagnosticexecutiontest.NewMemoryRepository())
	now := time.Now().UTC()
	service.Now = func() time.Time { return now }
	service.Retention = time.Minute
	artifact := fixtureArtifact(t, request, "accepted")
	if _, err := service.Accept(t.Context(), request, artifact); err != nil {
		t.Fatal(err)
	}
	acceptedReceipt, _, readErr := service.Read(t.Context(), diagnosticexecution.ScopeOf(request), artifact.ExecutionID, "accepted")
	if readErr != nil || acceptedReceipt.Outcome != "unknown" {
		t.Fatalf("accepted fabricated outcome: %#v %v", acceptedReceipt, readErr)
	}
	receipts, err := service.ClaimPending(t.Context(), "worker", time.Second, 10)
	if err != nil || len(receipts) != 0 {
		t.Fatalf("accepted considered completed: %#v %v", receipts, err)
	}
	now = now.Add(2 * time.Minute)
	if _, _, err = service.Read(t.Context(), diagnosticexecution.ScopeOf(request), artifact.ExecutionID, "accepted"); !errors.Is(err, diagnosticexecution.ErrDenied) {
		t.Fatalf("expired source readable: %v", err)
	}
	receipts, err = service.List(t.Context(), diagnosticexecution.ScopeOf(request), "", 10)
	if err != nil || len(receipts) != 0 {
		t.Fatalf("expired receipt visible: %#v %v", receipts, err)
	}
	if _, err = service.Accept(t.Context(), request, artifact); !errors.Is(err, diagnosticexecution.ErrDenied) {
		t.Fatalf("expired id reactivated: %v", err)
	}
}
