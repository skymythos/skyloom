package codemode

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestJournalRedactsReconstructedSecretsBeforePersisting(t *testing.T) {
	root := t.TempDir()
	journal, err := NewJournal(root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = journal.Close() }()
	journal.Redact = func(value string) string { return strings.ReplaceAll(value, "private-token", "[REDACTED]") }
	request := Request{Code: `export default async(_,d)=>{
	 const secret=['private','token'].join('-');
	 const evidence=await d.inspectTask({[secret]:secret});
	 return {[secret]:secret,evidence,number:9007199254740991};
	}`, Input: json.RawMessage(`{}`)}
	tools := Tools{"inspectTask": func(context.Context, json.RawMessage) (json.RawMessage, error) {
		return json.RawMessage(`{"secret":"private-token"}`), nil
	}}
	id, result, err := journal.Execute(t.Context(), "trusted", testRunner(t), request, tools)
	if err != nil || result.Status != "completed" {
		t.Fatalf("execute: %+v %v", result, err)
	}
	raw, err := os.ReadFile(root + "/" + id + ".json")
	if err != nil || strings.Contains(string(raw), "private-token") {
		t.Fatalf("unredacted durable terminal: %s %v", raw, err)
	}
	if !strings.Contains(string(result.Value), "[REDACTED]") || !strings.Contains(string(result.Value), "9007199254740991") {
		t.Fatalf("result lost JSON semantics: %s", result.Value)
	}
	if result.SourceCode != request.Code || result.SourceDigest != Digest(request.Code) {
		t.Fatal("source changed while redacting evidence")
	}
}

func TestJournalRejectsKnownSecretInSourceBeforeAcceptance(t *testing.T) {
	root := t.TempDir()
	journal, err := NewJournal(root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = journal.Close() }()
	journal.Redact = func(value string) string { return strings.ReplaceAll(value, "private-token", "[REDACTED]") }
	request := Request{Code: `export default()=> 'private-token'`, Input: json.RawMessage(`{}`)}
	if _, _, err = journal.Execute(t.Context(), "trusted", testRunner(t), request, nil); err == nil {
		t.Fatal("accepted secret source")
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 0 {
		t.Fatalf("persisted rejected source: %v %v", entries, err)
	}
}
