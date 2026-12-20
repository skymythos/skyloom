package codemode

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testRunner(t *testing.T) Runner {
	t.Helper()
	_, err := exec.LookPath("node")
	if err != nil {
		t.Fatal("Node 24 is required for diagnostic runtime tests:", err)
	}
	return Runner{}
}

func TestExecuteTypeScriptWithAuthoritativeReceipts(t *testing.T) {
	runner := testRunner(t)
	code := `export default async function(input: {id: string}, diagnostic: any) {
	 const rows = await Promise.all([diagnostic.inspectTask({id: input.id}), diagnostic.inspectTask({id: input.id})]);
	 return {count: rows.length, evidence: rows[0]};
	}`
	calls := 0
	tools := Tools{"inspectTask": func(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
		if string(raw) != `{"id":"task-1"}` {
			t.Errorf("unexpected trusted arguments: %s", raw)
		}
		calls++
		return json.RawMessage(`{"state":"failed","text":"取证"}`), nil
	}}
	result, err := runner.Execute(t.Context(), Request{Code: code, Input: json.RawMessage(`{"id":"task-1"}`)}, tools)
	if err != nil || result.Status != "completed" {
		t.Fatalf("execute: %+v, %v", result, err)
	}
	if calls != 2 || len(result.Calls) != 2 {
		t.Fatalf("calls = %d; receipts=%d", calls, len(result.Calls))
	}
	if result.SourceDigest != Digest(code) || result.CompiledDigest != Digest(result.CompiledCode) || strings.Contains(result.CompiledCode, ": string") {
		t.Fatal("actual source/compiled digest missing")
	}
	if !strings.Contains(string(result.Value), "取证") || result.FinishedAt.Before(result.StartedAt) {
		t.Fatalf("invalid terminal: %+v", result)
	}
}

func TestExecuteDeadlineAndCancellation(t *testing.T) {
	for _, canceledFirst := range []bool{false, true} {
		t.Run(map[bool]string{false: "deadline", true: "canceled"}[canceledFirst], func(t *testing.T) {
			runner := testRunner(t)
			runner.Budget = DefaultBudget()
			runner.Budget.Timeout = 250 * time.Millisecond
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if canceledFirst {
				cancel()
			}
			started := time.Now()
			result, err := runner.Execute(ctx, Request{Code: `export default () => {while(true){}}`, Input: json.RawMessage(`{}`)}, nil)
			want := "timeout"
			if canceledFirst {
				want = "canceled"
			}
			if err != nil || result.ErrorCode != want || result.Status != "canceled" || time.Since(started) > 3*time.Second {
				t.Fatalf("cancel did not reap: %+v, %v", result, err)
			}
		})
	}
}

func TestExecuteDoesNotExposeHostCredentialsOrRawErrors(t *testing.T) {
	t.Setenv("FUSION_SECRET_TOKEN", "private-token")
	t.Setenv("NODE_OPTIONS", "--invalid-inherited-option")
	runner := testRunner(t)
	request := Request{Code: `export default (_,d) => d.inspectTask({})`, Input: json.RawMessage(`{}`)}
	tools := Tools{"inspectTask": func(context.Context, json.RawMessage) (json.RawMessage, error) {
		return nil, errors.New("private-token backend path")
	}}
	result, err := runner.Execute(t.Context(), request, tools)
	if err != nil || result.ErrorCode != "query_failed" || len(result.Calls) != 1 {
		t.Fatalf("missing safe query failure: %+v, %v", result, err)
	}
	encoded, _ := json.Marshal(result)
	if strings.Contains(string(encoded), "private-token") {
		t.Fatal("internal error leaked")
	}
}

func TestExecuteBudgetsAndSyntaxFailures(t *testing.T) {
	tests := []struct {
		name, code, want string
		budget           func(*Budget)
	}{
		{"call limit", `export default async(_,d)=>{await d.inspectTask({});return d.inspectTask({})}`, "query_limit", func(b *Budget) { b.MaxCalls = 1 }},
		{"result limit", `export default ()=>'x'.repeat(100)`, "output_limit", func(b *Budget) { b.MaxResultBytes = 32 }},
		{"query output limit", `export default (_,d)=>d.inspectTask({})`, "output_limit", func(b *Budget) { b.MaxOutputBytes = 32 }},
		{"compile", `export default function {`, "compile_failed", func(*Budget) {}},
		{"import", `import fs from 'node:fs';export default()=>true`, "execution_failed", func(*Budget) {}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			runner := testRunner(t)
			runner.Budget = DefaultBudget()
			test.budget(&runner.Budget)
			tools := Tools{"inspectTask": func(context.Context, json.RawMessage) (json.RawMessage, error) {
				return json.RawMessage(`{"value":"` + strings.Repeat("x", 64) + `"}`), nil
			}}
			result, err := runner.Execute(t.Context(), Request{Code: test.code, Input: json.RawMessage(`{}`)}, tools)
			if err != nil || result.Status != "failed" || result.ErrorCode != test.want {
				t.Fatalf("got %+v, %v; want %s", result, err, test.want)
			}
		})
	}
}

func TestExecuteRejectsInvalidCapabilityAndInput(t *testing.T) {
	for _, request := range []Request{{Code: "", Input: json.RawMessage(`{}`)}, {Code: "x", Input: json.RawMessage(`bad`)}} {
		if _, err := (Runner{}).Execute(t.Context(), request, nil); err == nil {
			t.Fatal("accepted invalid program")
		}
	}
	if _, err := (Runner{}).Execute(t.Context(), Request{Code: "x", Input: json.RawMessage(`{}`)}, Tools{"constructor": nil}); err == nil {
		t.Fatal("accepted invalid capability")
	}
}

func TestResolveNodeBinaryFromShim(t *testing.T) {
	dir := t.TempDir()
	realPath := filepath.Join(dir, "real-node")
	if err := os.WriteFile(realPath, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatalf("write real-node: %v", err)
	}
	shimPath := filepath.Join(dir, "shim-node")
	if err := os.WriteFile(shimPath, []byte("#!/bin/sh\nprintf '%s\\n' '"+realPath+"'\n"), 0o700); err != nil {
		t.Fatalf("write shim-node: %v", err)
	}
	if got := resolveNodeBinaryFrom(t.Context(), shimPath); got != realPath {
		t.Fatalf("resolveNodeBinaryFrom(shim) = %q, want %q", got, realPath)
	}

	relShim := filepath.Join(dir, "rel-shim")
	if err := os.WriteFile(relShim, []byte("#!/bin/sh\necho relative/node\n"), 0o700); err != nil {
		t.Fatalf("write rel-shim: %v", err)
	}
	if got := resolveNodeBinaryFrom(t.Context(), relShim); got != relShim {
		t.Fatalf("resolveNodeBinaryFrom(relShim) = %q, want fallback %q", got, relShim)
	}
}
