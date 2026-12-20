package automation

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	executionrun "github.com/SkyMythos-ai/fusion-harness/contracts/execution/run/v1"
)

func validJournal() RunJournal {
	return RunJournal{Version: RunJournalVersion, Run: executionrun.Run{
		Fence:       executionrun.Fence{RunID: "automation-" + strings.Repeat("a", 32), ExecutionGeneration: 1, RuntimeGeneration: 1, WriterEpoch: 2},
		WorkspaceID: "w", Kind: "agents", PlanDigest: "digest", Status: StatusWaiting, Sequence: 7,
		Attempts:   []executionrun.Attempt{{ID: "attempt", NodeID: "one", Number: 1, Status: "succeeded"}},
		Projection: json.RawMessage(`{"run":{"id":"x"}}`),
	}}
}

// journal 只接受当前版本、完整身份、不在执行的状态，以及没有 running Attempt 的 Run。
func TestRunJournalValidate(t *testing.T) {
	if err := validJournal().Validate(); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*RunJournal){
		"version zero": func(j *RunJournal) { j.Version = 0 },
		"version":      func(j *RunJournal) { j.Version = 3 },
		"run id":       func(j *RunJournal) { j.Run.RunID = "other" },
		"workspace":    func(j *RunJournal) { j.Run.WorkspaceID = "" },
		"kind":         func(j *RunJournal) { j.Run.Kind = "" },
		"plan":         func(j *RunJournal) { j.Run.PlanDigest = "" },
		"running":      func(j *RunJournal) { j.Run.Status = "running" },
		"canceling":    func(j *RunJournal) { j.Run.Status = "canceling" },
		"projection":   func(j *RunJournal) { j.Run.Projection = nil },
		"attempt":      func(j *RunJournal) { j.Run.Attempts[0].Status = "running" },
	} {
		t.Run(name, func(t *testing.T) {
			journal := validJournal()
			change(&journal)
			if err := journal.Validate(); !errors.Is(err, ErrInvalidRunJournal) {
				t.Fatalf("Validate() = %v", err)
			}
		})
	}
	for _, status := range []string{"succeeded", "failed", "canceled"} {
		journal := validJournal()
		journal.Run.Status = status
		if err := journal.Validate(); err != nil {
			t.Fatalf("%s: %v", status, err)
		}
	}
	if RunJournalPath("run") != "/automation/runs/run/journal" {
		t.Fatal(RunJournalPath("run"))
	}
}

// Control Plane 持久保存 journal，所以合同中不能有承载凭据的字段。
func TestRunJournalCarriesNoSecretFields(t *testing.T) {
	forbidden := []string{"token", "secret", "password", "credential", "header", "authorization", "url", "env"}
	seen := map[reflect.Type]bool{}
	var walk func(reflect.Type, string)
	walk = func(kind reflect.Type, path string) {
		for kind.Kind() == reflect.Pointer || kind.Kind() == reflect.Slice || kind.Kind() == reflect.Map {
			kind = kind.Elem()
		}
		if kind.Kind() != reflect.Struct || seen[kind] {
			return
		}
		seen[kind] = true
		for field := range kind.Fields() {
			name := strings.ToLower(field.Name)
			for _, word := range forbidden {
				// 计量 Token 计数是整数，凭据 Token 仍禁止字符串或容器进入 journal。
				if word == "token" && field.Type.Kind() == reflect.Int64 && strings.HasSuffix(name, "tokens") {
					continue
				}
				if strings.Contains(name, word) {
					t.Errorf("%s.%s may carry a credential", path, field.Name)
				}
			}
			walk(field.Type, path+"."+field.Name)
		}
	}
	walk(reflect.TypeFor[RunJournal](), "RunJournal")
	if !seen[reflect.TypeFor[executionrun.Attempt]()] {
		t.Fatal("walk did not reach Attempt")
	}
}
