package codemode

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFileToolsReadBoundedAndRejectPathEscapes(t *testing.T) {
	root := t.TempDir()
	mustWrite := func(name, value string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite("evidence.log", "真实证据: "+strings.Repeat("a", 80))
	mustWrite(".env", "PRIVATE")
	mustWrite("credentials.json", "PRIVATE")
	if err := os.Mkdir(filepath.Join(root, "logs"), 0700); err != nil {
		t.Fatal(err)
	}
	mustWrite("logs/output.log", "diagnostic")
	for _, link := range []struct{ name, target string }{{"outside", t.TempDir()}, {"hidden", ".env"}, {"log-alias", "logs"}} {
		if err := os.Symlink(link.target, filepath.Join(root, link.name)); err != nil {
			t.Fatal(err)
		}
	}
	tools, closeFiles, err := FileTools(root)
	if err != nil {
		t.Fatal(err)
	}
	defer closeFiles()
	value, err := tools["readFile"](t.Context(), json.RawMessage(`{"path":"evidence.log","limit":20}`))
	if err != nil || !strings.Contains(string(value), `"truncated":true`) || !strings.Contains(string(value), "真实证据") {
		t.Fatalf("bounded evidence: %s %v", value, err)
	}
	for _, name := range []string{"../escape", "/etc/passwd", ".env", "credentials.json", "hidden", "outside/file", "log-alias/output.log", "logs/../.env", "evidence.log/child"} {
		args, _ := json.Marshal(fileInput{Path: name})
		if _, err = tools["readFile"](t.Context(), args); err == nil {
			t.Errorf("accepted restricted path %q", name)
		}
	}
	value, err = tools["listFiles"](t.Context(), json.RawMessage(`{}`))
	if err != nil || strings.Contains(string(value), "PRIVATE") || strings.Contains(string(value), ".env") || strings.Contains(string(value), "hidden") {
		t.Fatalf("unsafe directory view: %s %v", value, err)
	}
	if !strings.Contains(string(value), "logs/") {
		t.Fatalf("missing ordinary directory: %s", value)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err = tools["readFile"](ctx, json.RawMessage(`{"path":"evidence.log"}`)); err == nil {
		t.Fatal("read after cancellation")
	}
}

func TestFileToolsDirectoryBudgetAndInvalidInput(t *testing.T) {
	root := t.TempDir()
	for index := range 110 {
		name := filepath.Join(root, strings.Repeat("x", index+1))
		if err := os.WriteFile(name, []byte("content"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	tools, closeFiles, err := FileTools(root)
	if err != nil {
		t.Fatal(err)
	}
	defer closeFiles()
	value, err := tools["listFiles"](t.Context(), json.RawMessage(`{}`))
	if err != nil || !strings.Contains(string(value), `"truncated":true`) {
		t.Fatalf("directory budget: %s %v", value, err)
	}
	for _, raw := range []string{`{"path":"x","extra":true}`, `{"path":"x","limit":-1}`, `{"path":"x","limit":20000}`, `{"path":"x\\y"}`} {
		if _, err = tools["readFile"](t.Context(), json.RawMessage(raw)); err == nil {
			t.Errorf("accepted invalid query %s", raw)
		}
	}
}

func TestJournalPersistsSourceBeforeQueryAndTerminalBeforeReturn(t *testing.T) {
	root := t.TempDir()
	journal, err := NewJournal(root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = journal.Close() }()
	request := Request{Code: `export default (_,d)=>d.inspectTask({})`, Input: json.RawMessage(`{}`)}
	tools := Tools{"inspectTask": func(context.Context, json.RawMessage) (json.RawMessage, error) {
		records, readErr := journal.ListRecords()
		if readErr != nil || len(records) != 1 {
			t.Errorf("source not durably accepted: %v %v", records, readErr)
			return nil, errors.New("durable source record missing")
		}
		raw, _, readErr := journal.Artifact(records[0].ID, "accepted")
		var record Record
		if readErr != nil || json.Unmarshal(raw, &record) != nil || record.State != "accepted" || record.Request.Code != request.Code || record.Execution != nil {
			t.Errorf("invalid pre-execution record: %s %v", raw, readErr)
		}
		return json.RawMessage(`{"evidence":true}`), nil
	}}
	id, result, err := journal.Execute(t.Context(), "trusted-delegation-1", testRunner(t), request, tools)
	if err != nil || result.Status != "completed" {
		t.Fatalf("journal execute: %+v %v", result, err)
	}
	record, err := journal.Record(id)
	if err != nil || record.State != "completed" || record.Execution.SourceDigest != Digest(request.Code) || len(record.Execution.Calls) != 1 {
		t.Fatalf("terminal record: %+v %v", record, err)
	}
	info, err := os.Stat(filepath.Join(root, id+".json"))
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("private source permissions: %v %v", info, err)
	}
	if _, err = journal.Record("../escape"); err == nil {
		t.Fatal("accepted traversal record ID")
	}
}

func TestJournalPreservesStartupFailureAndDoesNotStartWithoutSource(t *testing.T) {
	journal, err := NewJournal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	request := Request{Code: `export default()=>true`, Input: json.RawMessage(`{}`)}
	runner := testRunner(t)
	t.Setenv("PATH", t.TempDir())
	id, result, err := journal.Execute(t.Context(), "trusted", runner, request, nil)
	if err == nil || result.ErrorCode != "startup_failed" {
		t.Fatalf("startup failure lost: %+v %v", result, err)
	}
	record, err := journal.Record(id)
	if err != nil || record.State != "failed" {
		t.Fatalf("startup terminal not persisted: %+v %v", record, err)
	}
	_ = journal.Close()
	if _, _, err = journal.Execute(t.Context(), "trusted", runner, request, nil); err == nil {
		t.Fatal("started without durable source acceptance")
	}
}
