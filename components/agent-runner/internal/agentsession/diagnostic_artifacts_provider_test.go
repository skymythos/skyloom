package agentsession

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic/codemode"
)

func TestDiagnosticArtifactProviderRetainsSnapshotsAndPersistsACKAfterSession(t *testing.T) {
	manager, _, _ := diagnosticTestManager(t, "codex")
	request := diagnosticArtifactRequest()
	id := createDiagnosticArtifactRecord(t, manager, request)
	provider := manager.DiagnosticArtifacts()
	page, err := provider.List(t.Context(), request, "")
	if err != nil || len(page.Artifacts) != 2 {
		t.Fatalf("page=%+v err=%v", page, err)
	}
	accepted, terminal := page.Artifacts[0], page.Artifacts[1]
	if accepted.ExecutionID != id || accepted.Phase != "accepted" || terminal.Phase != "terminal" {
		t.Fatalf("invalid immutable phases: %+v", page)
	}
	for _, ref := range page.Artifacts {
		assertDiagnosticArtifactSnapshot(t, provider, request, ref)
	}
	if err := provider.Acknowledge(t.Context(), request, terminal, sandboxdiagnostic.Receipt{Digest: terminal.Digest}); err == nil {
		t.Fatal("terminal ACK preceded accepted ACK")
	}
	for range 2 {
		if err := provider.Acknowledge(t.Context(), request, accepted, sandboxdiagnostic.Receipt{Digest: accepted.Digest}); err != nil {
			t.Fatal(err)
		}
	}
	page, err = provider.List(t.Context(), request, "")
	if err != nil || len(page.Artifacts) != 1 || page.Artifacts[0] != terminal {
		t.Fatalf("accepted ACK not durable: %+v %v", page, err)
	}
	if err := provider.Acknowledge(t.Context(), request, terminal, sandboxdiagnostic.Receipt{Digest: terminal.Digest}); err != nil {
		t.Fatal(err)
	}
	page, err = manager.DiagnosticArtifacts().List(t.Context(), request, "")
	if err != nil || len(page.Artifacts) != 0 {
		t.Fatalf("ACK replay after provider recreation: %+v %v", page, err)
	}
}

func createDiagnosticArtifactRecord(t *testing.T, manager *Manager, request sandboxdiagnostic.Request) string {
	t.Helper()
	journal, err := codemode.NewJournal(filepath.Join(manager.cfg.Root, "diagnostic-executions"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = journal.Close() }()
	id, result, err := journal.Execute(t.Context(), diagnosticCodeMethodIdentity(request, "native-session", nil, nil), codemode.Runner{},
		codemode.Request{Code: `export default async function() { return {evidence: true}; }`, Input: json.RawMessage(`{}`)}, nil)
	if err != nil || result.Status != "completed" {
		t.Fatalf("record setup: %+v %v", result, err)
	}
	return id
}

func assertDiagnosticArtifactSnapshot(t *testing.T, provider sandboxdiagnostic.ArtifactProvider, request sandboxdiagnostic.Request, ref sandboxdiagnostic.ArtifactRef) {
	t.Helper()
	var body []byte
	for len(body) < ref.Size {
		chunk, err := provider.Read(t.Context(), request, ref, len(body), 13)
		if err != nil || len(chunk.Data) == 0 || chunk.EOF != (len(body)+len(chunk.Data) == ref.Size) {
			t.Fatalf("chunk=%+v err=%v", chunk, err)
		}
		body = append(body, chunk.Data...)
	}
	if codemode.Digest(string(body)) != ref.Digest {
		t.Fatal("snapshot digest changed during chunk reads")
	}
	var record codemode.Record
	if err := json.Unmarshal(body, &record); err != nil {
		t.Fatal(err)
	}
	if ref.Phase == "accepted" && (record.State != "accepted" || record.Execution != nil) {
		t.Fatal("terminal overwrote accepted phase")
	}
	if ref.Phase == "terminal" && (record.State != "completed" || record.Execution == nil) {
		t.Fatal("terminal snapshot missing execution")
	}
}

func TestDiagnosticArtifactProviderRejectsScopeAndReferenceTampering(t *testing.T) {
	manager, _, _ := diagnosticTestManager(t, "codex")
	request := diagnosticArtifactRequest()
	createDiagnosticArtifactRecord(t, manager, request)
	provider := manager.DiagnosticArtifacts()
	page, err := provider.List(t.Context(), request, "")
	if err != nil || len(page.Artifacts) != 2 {
		t.Fatalf("page=%+v err=%v", page, err)
	}
	ref := page.Artifacts[0]
	wrong := diagnosticArtifactRequest()
	wrong.Origin.TurnID = "turn-other"
	if page, err := provider.List(t.Context(), wrong, ""); err != nil || len(page.Artifacts) != 0 {
		t.Fatal("different origin listed records")
	}
	if _, err := provider.Read(t.Context(), wrong, ref, 0, 16); err == nil {
		t.Fatal("different origin read body")
	}
	if err := provider.Acknowledge(t.Context(), wrong, ref, sandboxdiagnostic.Receipt{Digest: ref.Digest}); err == nil {
		t.Fatal("different origin wrote ACK")
	}
	for _, change := range []func(*sandboxdiagnostic.ArtifactRef){
		func(r *sandboxdiagnostic.ArtifactRef) { r.Digest = codemode.Digest("other") },
		func(r *sandboxdiagnostic.ArtifactRef) { r.Size++ },
		func(r *sandboxdiagnostic.ArtifactRef) { r.ExecutionID = "../escape" },
		func(r *sandboxdiagnostic.ArtifactRef) { r.Phase = "../escape" },
	} {
		modified := ref
		change(&modified)
		if _, err := provider.Read(t.Context(), request, modified, 0, 16); err == nil {
			t.Fatal("tampered reference read body")
		}
		if err := provider.Acknowledge(t.Context(), request, modified, sandboxdiagnostic.Receipt{Digest: modified.Digest}); err == nil {
			t.Fatal("tampered reference wrote ACK")
		}
	}
	for _, bounds := range [][2]int{{-1, 16}, {ref.Size, 16}, {0, 0}, {0, sandboxdiagnostic.MaxArtifactChunkBytes + 1}} {
		if _, err := provider.Read(t.Context(), request, ref, bounds[0], bounds[1]); err == nil {
			t.Fatal("invalid chunk bounds accepted")
		}
	}
	if err := provider.Acknowledge(t.Context(), request, ref, sandboxdiagnostic.Receipt{Digest: codemode.Digest("wrong")}); err == nil {
		t.Fatal("wrong receipt ACK accepted")
	}
	if _, err := provider.List(t.Context(), request, string(bytes.Repeat([]byte{'a'}, 129))); err == nil {
		t.Fatal("oversized cursor accepted")
	}
}

func TestDiagnosticArtifactPaginationRemainsStableWhenPriorItemsAreAcknowledged(t *testing.T) {
	t.Parallel()
	refs := make([]sandboxdiagnostic.ArtifactRef, 0, 35)
	for i := 34; i >= 0; i-- {
		refs = append(refs, sandboxdiagnostic.ArtifactRef{ExecutionID: fmt.Sprintf("%032x", i), Phase: "accepted"})
	}
	page := diagnosticArtifactPage(refs, "")
	if len(page.Artifacts) != 32 || page.NextCursor == "" {
		t.Fatalf("unbounded page: %+v", page)
	}
	remaining := make([]sandboxdiagnostic.ArtifactRef, 0, 3)
	for i := 32; i < 35; i++ {
		remaining = append(remaining, sandboxdiagnostic.ArtifactRef{ExecutionID: fmt.Sprintf("%032x", i), Phase: "accepted"})
	}
	next := diagnosticArtifactPage(remaining, page.NextCursor)
	if len(next.Artifacts) != 3 || next.NextCursor != "" || next.Artifacts[0].ExecutionID != fmt.Sprintf("%032x", 32) {
		t.Fatalf("ACK caused pagination loss: %+v", next)
	}
}
