package state

import (
	"encoding/json"
	"errors"
	"testing"

	run "github.com/SkyMythos-ai/fusion-harness/contracts/execution/run/v1"
)

func exportedRun() run.Run {
	return run.Run{Fence: run.Fence{RunID: "run", ExecutionGeneration: 2, RuntimeGeneration: 1, WriterEpoch: 3}, WorkspaceID: "workspace", Kind: "agents", PlanDigest: "digest", Status: "waiting", Sequence: 11,
		Attempts:   []run.Attempt{{RunID: "run", ID: "a", NodeID: "one", Number: 1, Generation: 1, Status: "succeeded", Output: json.RawMessage(`{"x":1}`)}},
		Commands:   map[string]uint64{"command": 2},
		Projection: json.RawMessage(`{"run":{"id":"run"}}`)}
}

func openStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// 导入保留 Sequence 和命令，并使 WriterEpoch 加 1；导出者的旧 fence 不能再写入。
func TestImportRunPreservesSequenceAndTakesOwnership(t *testing.T) {
	s := openStore(t)
	exported := exportedRun()
	imported, err := s.ImportRun(t.Context(), exported)
	if err != nil {
		t.Fatal(err)
	}
	if imported.Sequence != exported.Sequence+1 || imported.WriterEpoch != exported.WriterEpoch+1 || imported.ExecutionGeneration != 2 || imported.Commands["command"] != 2 || len(imported.Attempts) != 1 {
		t.Fatalf("imported = %#v", imported)
	}
	stored, err := s.GetRun(t.Context(), "run")
	if err != nil || stored.Fence != imported.Fence || string(stored.Projection) != string(exported.Projection) {
		t.Fatalf("stored = %#v, %v", stored, err)
	}
	if _, err = s.CheckpointRun(t.Context(), exported.Fence, "failed", "run.failed", nil); !errors.Is(err, ErrStaleWriter) {
		t.Fatalf("old writer: %v", err)
	}
	events, err := s.JournalEvents(t.Context(), "run", 0)
	if err != nil || len(events) != 1 || events[0].Sequence != exported.Sequence+1 || events[0].Type != "writer.acquired" {
		t.Fatalf("events = %#v, %v", events, err)
	}
	// 重复导入同一 journal 不再写入。
	again, err := s.ImportRun(t.Context(), exported)
	if err != nil || again.Fence != imported.Fence || again.Sequence != imported.Sequence {
		t.Fatalf("repeat = %#v, %v", again, err)
	}
}

// 本地 journal 不更旧时拒绝导入；本地更旧时导入替换它，并删除冲突的事件序号。
func TestImportRunRefusesOlderJournal(t *testing.T) {
	s := openStore(t)
	exported := exportedRun()
	if _, err := s.ImportRun(t.Context(), exported); err != nil {
		t.Fatal(err)
	}
	older := exportedRun()
	older.Sequence = 5
	if _, err := s.ImportRun(t.Context(), older); !errors.Is(err, ErrStaleImport) {
		t.Fatalf("older sequence: %v", err)
	}
	older = exportedRun()
	older.ExecutionGeneration = 1
	older.Sequence = 40
	if _, err := s.ImportRun(t.Context(), older); !errors.Is(err, ErrStaleImport) {
		t.Fatalf("older generation: %v", err)
	}
	same := exportedRun()
	same.Sequence = 12
	same.Status = "failed"
	if _, err := s.ImportRun(t.Context(), same); !errors.Is(err, ErrStaleImport) {
		t.Fatalf("equal sequence: %v", err)
	}
	newer := exportedRun()
	newer.ExecutionGeneration = 3
	newer.Sequence = 12
	newer.Status = "failed"
	imported, err := s.ImportRun(t.Context(), newer)
	if err != nil || imported.ExecutionGeneration != 3 || imported.Sequence != 13 || imported.Status != "failed" {
		t.Fatalf("newer = %#v, %v", imported, err)
	}
	other := exportedRun()
	other.ExecutionGeneration = 4
	other.PlanDigest = "other"
	if _, err = s.ImportRun(t.Context(), other); !errors.Is(err, ErrRunConflict) {
		t.Fatalf("plan conflict: %v", err)
	}
}

// 仍有写入者的 journal 和身份不完整的 journal 不能导入。
func TestImportRunRefusesActiveJournal(t *testing.T) {
	s := openStore(t)
	for name, change := range map[string]func(*run.Run){
		"running":   func(v *run.Run) { v.Status = "running" },
		"canceling": func(v *run.Run) { v.Status = "canceling" },
		"attempt":   func(v *run.Run) { v.Attempts[0].Status = "running" },
	} {
		value := exportedRun()
		change(&value)
		if _, err := s.ImportRun(t.Context(), value); !errors.Is(err, ErrUnsafeRecovery) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	value := exportedRun()
	value.WorkspaceID = ""
	if _, err := s.ImportRun(t.Context(), value); !errors.Is(err, ErrRunConflict) {
		t.Fatalf("identity: %v", err)
	}
	if _, err := s.GetRun(t.Context(), "run"); !errors.Is(err, ErrExecutionNotFound) {
		t.Fatalf("refused import wrote a row: %v", err)
	}
}
