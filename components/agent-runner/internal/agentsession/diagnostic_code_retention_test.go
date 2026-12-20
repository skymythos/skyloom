package agentsession

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic/codemode"
)

func TestPrepareDiagnosticCodeModePrunesExpiredRecordsBeforeServingTool(t *testing.T) {
	manager, cwd, _ := diagnosticTestManager(t, "codex")
	manager.cfg.DisableDiagnosticCodeMode = false
	request := diagnosticArtifactRequest()
	expired := createDiagnosticArtifactRecord(t, manager, request)
	retained := createDiagnosticArtifactRecord(t, manager, request)
	root := filepath.Join(manager.cfg.Root, "diagnostic-executions")
	path := filepath.Join(root, expired+".json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var record codemode.Record
	if err = json.Unmarshal(raw, &record); err != nil {
		t.Fatal(err)
	}
	record.AcceptedAt = time.Now().Add(-8 * 24 * time.Hour)
	raw, err = json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	for _, phase := range []string{"accepted", "terminal"} {
		if err = os.WriteFile(filepath.Join(root, expired+"."+phase+".ack"), []byte("old acknowledgment"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	request.Model = diagnosticRequest("inspect").Model
	request.Question = "inspect"
	input, _, err := manager.prepareDiagnostic(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	_, cleanup, err := manager.prepareDiagnosticCodeMode(t.Context(), request, input, cwd)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	for _, suffix := range []string{".json", ".accepted.json", ".terminal.json", ".accepted.ack", ".terminal.ack"} {
		if _, err = os.Stat(filepath.Join(root, expired+suffix)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expired artifact survives: suffix=%s err=%v", suffix, err)
		}
	}
	for _, suffix := range []string{".json", ".accepted.json", ".terminal.json"} {
		if _, err = os.Stat(filepath.Join(root, retained+suffix)); err != nil {
			t.Fatalf("current record removed: %s %v", suffix, err)
		}
	}
}

func TestPrepareDiagnosticCodeModeRejectsRetentionFailure(t *testing.T) {
	manager, cwd, _ := diagnosticTestManager(t, "codex")
	manager.cfg.DisableDiagnosticCodeMode = false
	root := filepath.Join(manager.cfg.Root, "diagnostic-executions")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	corrupt := filepath.Join(root, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa.json")
	if err := os.WriteFile(corrupt, []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	request := diagnosticRequest("inspect")
	input, _, err := manager.prepareDiagnostic(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	servers, cleanup, err := manager.prepareDiagnosticCodeMode(t.Context(), request, input, cwd)
	if err == nil || servers != nil || cleanup != nil || err.Error() != "diagnostic code journal retention unavailable" {
		t.Fatalf("retention failure not closed: servers=%v err=%v", servers, err)
	}
	if _, err = os.Stat(corrupt); err != nil {
		t.Fatal("retention failure deleted unreadable record")
	}
}

func TestDiagnosticCodeIdentityFreezesDynamicAndFixedMethodContracts(t *testing.T) {
	t.Parallel()
	request := diagnosticArtifactRequest()
	tools := codemode.Tools{"taskLogs": nil, "readFile": nil, "inspectTask": nil}
	var dynamic diagnosticArtifactIdentity
	if err := json.Unmarshal([]byte(diagnosticCodeMethodIdentity(request, "session", nil, tools)), &dynamic); err != nil {
		t.Fatal(err)
	}
	if string(dynamic.InputSchema) != `{"type":"object"}` || !slices.Equal(dynamic.RequiredTools, []string{"inspectTask", "readFile", "taskLogs"}) {
		t.Fatalf("dynamic contract missing or unsorted: %+v", dynamic)
	}
	script := diagnosticTestFixedMethod()
	script.RequiredTools = []string{"taskLogs", "readFile"}
	script.Revision = "17"
	var fixed diagnosticArtifactIdentity
	if err := json.Unmarshal([]byte(diagnosticCodeMethodIdentity(request, "session", &diagnosticFixedMethod{script: script}, tools)), &fixed); err != nil {
		t.Fatal(err)
	}
	if string(fixed.InputSchema) != string(script.InputSchema) || !slices.Equal(fixed.RequiredTools, script.RequiredTools) || fixed.MethodRevision != "17" || fixed.MethodSourceDigest != script.SourceDigest {
		t.Fatalf("fixed contract changed: %+v", fixed)
	}
}
