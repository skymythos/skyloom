package eino

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
)

func TestRecoverBindErrorIncludesSanitizedFieldPathAndReason(t *testing.T) {
	defs := []agentruntime.RuntimeToolDefinition{{
		Kind:           agentruntime.RuntimeToolProposal,
		Name:           "prepare_employee_create",
		Version:        "v1",
		Description:    "prepare employee",
		InputSchema:    json.RawMessage(`{"type":"object","required":["summary","name"],"properties":{"summary":{"type":"string","minLength":1},"name":{"type":"string","minLength":1},"instructions":{"type":"string","maxLength":10}},"additionalProperties":false}`),
		OutputSchema:   json.RawMessage(`{"type":"object","properties":{"status":{"type":"string"}}}`),
		Timeout:        time.Second,
		MaxOutputBytes: 1024,
	}}
	tools, err := agentruntime.NewRuntimeTools(defs, agentruntime.RuntimeToolExecutorFunc(func(context.Context, agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		return json.RawMessage(`{"status":"ok"}`), nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	secret := "private-user-instructions-value"
	_, _, bindErr := tools[0].BindArguments("ws-1", json.RawMessage(`{"summary":"ok","name":"bot","instructions":"`+secret+`"}`))
	if bindErr == nil {
		t.Fatal("expected bind error")
	}
	call := providerToolCall{id: "call-1", name: "prepare_employee_create__v1"}
	state := &assistantRecoveryState{}
	diag, recovered, diagErr := recoverBindError(nil, state, call, bindErr, len(secret), agentruntime.RuntimeRequest{}, t.Context())
	if diagErr != nil || !recovered {
		t.Fatalf("recoverBindError = (%s, %v, %v)", diag, recovered, diagErr)
	}
	raw := string(diag)
	if strings.Contains(raw, secret) {
		t.Fatalf("diagnostic leaked raw argument value: %s", raw)
	}
	if !strings.Contains(raw, `"ruleId":"tool_arguments.schema_mismatch"`) ||
		!strings.Contains(raw, `"fieldPath":"$.instructions"`) ||
		!strings.Contains(raw, `"reason":"exceeds maxLength 10"`) {
		t.Fatalf("unexpected diagnostic: %s", raw)
	}
}

func TestRecoverBindErrorDoesNotLeakUnknownKeys(t *testing.T) {
	defs := []agentruntime.RuntimeToolDefinition{{
		Kind:           agentruntime.RuntimeToolProposal,
		Name:           "prepare_employee_create",
		Version:        "v1",
		Description:    "prepare employee",
		InputSchema:    json.RawMessage(`{"type":"object","required":["name"],"properties":{"name":{"type":"string"}},"additionalProperties":false}`),
		OutputSchema:   json.RawMessage(`{"type":"object","properties":{"status":{"type":"string"}}}`),
		Timeout:        time.Second,
		MaxOutputBytes: 1024,
	}}
	tools, err := agentruntime.NewRuntimeTools(defs, agentruntime.RuntimeToolExecutorFunc(func(context.Context, agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		return json.RawMessage(`{"status":"ok"}`), nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	secretKey := "secret_unknown_key_xyz"
	_, _, bindErr := tools[0].BindArguments("ws-1", json.RawMessage(`{"name":"bot","`+secretKey+`":"val"}`))
	if bindErr == nil {
		t.Fatal("expected bind error")
	}
	state := &assistantRecoveryState{}
	diag, recovered, diagErr := recoverBindError(nil, state, providerToolCall{id: "call-2", name: "prepare_employee_create__v1"}, bindErr, 32, agentruntime.RuntimeRequest{}, t.Context())
	if diagErr != nil || !recovered {
		t.Fatalf("recoverBindError = (%s, %v, %v)", diag, recovered, diagErr)
	}
	raw := string(diag)
	if strings.Contains(raw, secretKey) || !strings.Contains(raw, `"fieldPath":"$"`) || !strings.Contains(raw, `"reason":"additional properties are not allowed"`) {
		t.Fatalf("unexpected diagnostic: %s", raw)
	}
}
