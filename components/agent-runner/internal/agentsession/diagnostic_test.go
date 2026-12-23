package agentsession

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
)

func TestDiagnosticUsesRealDirectoryWithoutChangingParentSession(t *testing.T) {
	manager, cwd, record := diagnosticTestManager(t, "codex")
	manager.cfg.ResolveWorkingDirectory = func(context.Context, string, string) (string, error) { return cwd, nil }
	if result := runRequest(t, manager.Handler(), "parent-turn-1", "first"); !strings.Contains(result, "parent-1") {
		t.Fatalf("parent did not start: %s", result)
	}
	before, err := os.ReadFile(manager.statePath())
	if err != nil {
		t.Fatal(err)
	}
	parent := manager.live[key("ws-1", "conv-1", "")]
	pid, session := parent.command.Process.Pid, parent.sessionID
	report, err := manager.Diagnose(t.Context(), diagnosticRequest("inspect evidence"))
	if err != nil || report.Status != "completed" || !strings.Contains(report.Text, "real target evidence") {
		t.Fatalf("report=%+v err=%v", report, err)
	}
	facts := waitDiagnosticFacts(t, record, false)
	actualCwd, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		t.Fatal(err)
	}
	if facts.Cwd != actualCwd || facts.PID == pid || !strings.Contains(facts.Home, ".agent-sidecars") {
		t.Fatalf("diagnostic isolation facts=%+v parentPID=%d", facts, pid)
	}
	if !reflect.DeepEqual(facts.History, diagnosticRequest("").History) {
		t.Fatalf("diagnostic history changed: %+v", facts.History)
	}
	after, err := os.ReadFile(manager.statePath())
	if err != nil || string(before) != string(after) || parent.sessionID != session || parent.command.Process.Pid != pid {
		t.Fatalf("diagnostic mutated parent session: err=%v", err)
	}
	assertDiagnosticClean(t, manager, facts)
	if result := runRequest(t, manager.Handler(), "parent-turn-2", "second"); !strings.Contains(result, "parent-2") {
		t.Fatalf("parent process was interrupted: %s", result)
	}
	entries, err := os.ReadDir(cwd)
	if err != nil || len(entries) != 1 || entries[0].Name() != "evidence.txt" {
		t.Fatalf("target directory was mutated: %v err=%v", entries, err)
	}
}

func TestDiagnosticClaudeNativeToolsAndFrozenModel(t *testing.T) {
	manager, _, record := diagnosticTestManager(t, "claude")
	request := diagnosticRequest("PERMISSION")
	request.Model.Protocol = "anthropic-messages"
	manager.cfg.DiagnosticRuntimeID = "unavailable-runtime"
	report, err := manager.Diagnose(t.Context(), request)
	if err != nil || report.Status != "completed" {
		t.Fatalf("read-only Claude diagnostic failed: report=%+v err=%v", report, err)
	}
	facts := waitDiagnosticFacts(t, record, false)
	if facts.Model != request.Model.ModelID {
		t.Fatalf("frozen model was not used: model=%q", facts.Model)
	}
	assertDiagnosticClean(t, manager, facts)
}

func TestDiagnosticProjectWithoutParentSession(t *testing.T) {
	manager, _, record := diagnosticTestManager(t, "codex")
	request := diagnosticRequest("inspect project evidence")
	request.Target.Kind = "project"
	request.Target.ID = "project"
	report, err := manager.Diagnose(t.Context(), request)
	if err != nil || report.Status != "completed" || !strings.Contains(report.Text, "real target evidence") {
		t.Fatalf("project diagnostic report=%+v err=%v", report, err)
	}
	assertDiagnosticClean(t, manager, waitDiagnosticFacts(t, record, false))
	request.Target.OwnerID = "other"
	if _, err := manager.Diagnose(t.Context(), request); err == nil {
		t.Fatal("foreign project owner accepted")
	}
}

func TestDiagnosticRejectsUnprovenReadOnlyRuntimes(t *testing.T) {
	for _, id := range []string{"pi", "deepseek"} {
		t.Run(id, func(t *testing.T) {
			manager, _, record := diagnosticTestManager(t, "codex")
			manager.cfg.Commands = map[string][]string{id: manager.cfg.Commands["codex"]}
			manager.cfg.DiagnosticRuntimeID = id
			if _, err := manager.Diagnose(t.Context(), diagnosticRequest("inspect")); err == nil {
				t.Fatal("runtime without proven native read-only policy accepted")
			}
			if _, err := os.Stat(record); !os.IsNotExist(err) {
				t.Fatalf("rejected runtime started fixture: %v", err)
			}
		})
	}
}

func TestDiagnosticCancelsNativeTurnAndCleansTemporaryHome(t *testing.T) {
	manager, _, record := diagnosticTestManager(t, "codex")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := manager.Diagnose(ctx, diagnosticRequest("BLOCK"))
		done <- err
	}()
	facts := waitDiagnosticFacts(t, record, false)
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancellation not propagated: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("diagnostic cancellation did not stop the process")
	}
	assertDiagnosticClean(t, manager, facts)
}

func TestDiagnosticRedactsSecretAcrossChunksAndUntrustedHistory(t *testing.T) {
	manager, _, record := diagnosticTestManager(t, "codex")
	request := diagnosticRequest("SECRET")
	request.History = append(request.History, sandboxdiagnostic.Message{Role: "user", Text: "prior leaked secret"})
	report, err := manager.Diagnose(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(report)
	if err != nil || strings.Contains(string(encoded), request.Model.APIKey) || !strings.Contains(string(encoded), "[REDACTED]") {
		t.Fatalf("diagnostic credential redaction failed: err=%v report=%s", err, encoded)
	}
	facts := waitDiagnosticFacts(t, record, false)
	if strings.Contains(facts.History[len(facts.History)-1].Text, request.Model.APIKey) {
		t.Fatal("known model credential reached diagnostic prompt")
	}
	assertDiagnosticClean(t, manager, facts)
}

func TestDiagnosticRejectsStaleGenerationAndUnsafeDirectoryBeforeStartup(t *testing.T) {
	for _, name := range []string{"generation", "owner", "missing resolver", "resolver failure", "empty", "relative", "unclean", "missing", "file", "symlink", "model", "protocol", "history", "canceled", "closed"} {
		t.Run(name, func(t *testing.T) {
			manager, cwd, record := diagnosticTestManager(t, "codex")
			request := diagnosticRequest("inspect")
			resolved := cwd
			resolverCalls := 0
			manager.cfg.ResolveDiagnosticDirectory = func(context.Context, sandboxdiagnostic.Target) (string, error) {
				resolverCalls++
				if name == "resolver failure" {
					return cwd, errors.New("secret")
				}
				return resolved, nil
			}
			ctx := configureInvalidDiagnostic(t, name, manager, &request, cwd, &resolved)
			report, err := manager.Diagnose(ctx, request)
			if err == nil || report.Status == "completed" || strings.Contains(err.Error(), "secret") {
				t.Fatalf("invalid diagnostic accepted or leaked error: report=%+v err=%v", report, err)
			}
			if name == "generation" && resolverCalls != 0 {
				t.Fatal("stale generation reached directory resolver")
			}
			if _, err := os.Stat(record); !os.IsNotExist(err) {
				t.Fatalf("rejected diagnostic started fixture: %v", err)
			}
			entries, err := os.ReadDir(filepath.Join(manager.cfg.Root, ".agent-sidecars"))
			if err != nil || len(entries) != 0 {
				t.Fatalf("rejected diagnostic left temporary state: %v err=%v", entries, err)
			}
		})
	}
}

func configureInvalidDiagnostic(t *testing.T, name string, manager *Manager, request *sandboxdiagnostic.Request, cwd string, resolved *string) context.Context {
	t.Helper()
	ctx := t.Context()
	switch name {
	case "generation":
		request.Target.Generation--
	case "owner":
		request.Target.OwnerID = "other-owner"
	case "missing resolver":
		manager.cfg.ResolveDiagnosticDirectory = nil
	case "empty":
		*resolved = ""
	case "relative":
		*resolved = "relative"
	case "unclean":
		*resolved = cwd + "/../" + filepath.Base(cwd)
	case "missing":
		*resolved = filepath.Join(cwd, "missing")
	case "file":
		*resolved = filepath.Join(cwd, "evidence.txt")
	case "symlink":
		*resolved = filepath.Join(t.TempDir(), "target")
		if err := os.Symlink(cwd, *resolved); err != nil {
			t.Fatal(err)
		}
	case "model":
		request.Model = nil
	case "protocol":
		request.Model.Protocol = "anthropic-messages"
	case "history":
		request.History[0].Role = "system"
	case "canceled":
		var cancel context.CancelFunc
		ctx, cancel = context.WithCancel(ctx)
		cancel()
	case "closed":
		if err := manager.Close(); err != nil {
			t.Fatal(err)
		}
	}
	return ctx
}
