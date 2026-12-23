package workspaceagent_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func TestLocalInteractionFencesBothEndpoints(t *testing.T) {
	f := newDiscoveryFixture(t)
	started, finish := make(chan struct{}, 1), make(chan struct{})
	interaction, err := agentruntime.NewRuntimeTools([]agentruntime.RuntimeToolDefinition{{
		Kind: agentruntime.RuntimeToolCommand, Name: "platform_operation_invoke", Version: "v1", Description: "Confirm operation",
		InputSchema: json.RawMessage(`{"type":"object"}`), OutputSchema: json.RawMessage(`{"type":"object"}`),
		Timeout: time.Hour, MaxOutputBytes: 1024, Interaction: agentruntime.RuntimeInteractionUserQuestion,
	}}, agentruntime.RuntimeToolExecutorFunc(func(ctx context.Context, _ agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		started <- struct{}{}
		select {
		case <-finish:
			return json.RawMessage(`{}`), nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}))
	if err != nil {
		t.Fatal(err)
	}
	f.worker.ConfigPtrForTest().AssistantOperations = &nativeAssistantOperationFixture{tools: interaction}
	f.accepted.Conversation.AgentBotID = "assistant"
	probeBridge := &sessionAuthorizationBridge{}
	f.worker.ConfigPtrForTest().SessionCapabilities = probeBridge
	grant, closeGrant, err := f.worker.LocalSessionTools(t.Context(), f.principal, f.run, f.accepted, native.SessionToolsVersion)
	if err != nil {
		t.Fatal(err)
	}
	defer closeGrant()
	probe := probeBridge.tools[0]
	f.run.SessionTools = &grant
	f.worker.ConfigPtrForTest().SessionCapabilities = f.bridge
	_, _, closeEndpoints, err := f.worker.LocalCapabilities(t.Context(), f.principal, f.run, f.accepted)
	if err != nil {
		t.Fatal(err)
	}
	defer closeEndpoints()
	probeCall := agentruntime.RuntimeToolCall{Name: native.SessionToolsAuthorizeToolName, WorkspaceID: f.run.WorkspaceID, TurnID: f.run.TurnID}
	query := localTool(f.bridge.tools, "project_lookup__v1")
	queryCall := agentruntime.RuntimeToolCall{Name: "project_lookup__v1", WorkspaceID: f.run.WorkspaceID, TurnID: f.run.TurnID, Arguments: json.RawMessage(`{"query":"common-tools"}`)}
	probeCall.Arguments = json.RawMessage(`{"toolName":"skymythos_ask_user__v1","interactionId":"ask-1","phase":"acquire"}`)
	if _, err = probe.Execute(t.Context(), probeCall); err != nil {
		t.Fatal(err)
	}
	if _, err = probe.Execute(t.Context(), probeCall); err != nil {
		t.Fatalf("runner acquisition was not idempotent: %v", err)
	}
	probeCall.Arguments = json.RawMessage(`{"toolName":"skymythos_ask_user__v1","interactionId":"ask-1","phase":"check"}`)
	if _, err = probe.Execute(t.Context(), probeCall); err != nil {
		t.Fatalf("current owner check failed: %v", err)
	}
	if _, err = query.Execute(t.Context(), queryCall); err == nil {
		t.Fatal("runner acquisition did not fence platform query before question creation")
	}
	probeCall.Arguments = json.RawMessage(`{"toolName":"skymythos_ask_user__v1","interactionId":"other","phase":"release"}`)
	if _, err = probe.Execute(t.Context(), probeCall); err == nil {
		t.Fatal("foreign interaction released gate")
	}
	probeCall.Arguments = json.RawMessage(`{"toolName":"skymythos_ask_user__v1","interactionId":"ask-1","phase":"release"}`)
	if _, err = probe.Execute(t.Context(), probeCall); err != nil {
		t.Fatal(err)
	}
	if _, err = query.Execute(t.Context(), queryCall); err != nil {
		t.Fatalf("query remained fenced after release: %v", err)
	}
	call := agentruntime.RuntimeToolCall{Name: "platform_operation_invoke__v1", WorkspaceID: f.run.WorkspaceID, TurnID: f.run.TurnID, Arguments: json.RawMessage(`{}`)}
	done := make(chan error, 1)
	go func() { _, e := localTool(f.bridge.tools, call.Name).Execute(t.Context(), call); done <- e }()
	<-started
	probeCall.Arguments = json.RawMessage(`{"toolName":"skymythos_ui_present__v1"}`)
	if _, err = probe.Execute(t.Context(), probeCall); err == nil {
		t.Fatal("server interaction did not fence runner tool")
	}
	close(finish)
	if err = <-done; err != nil {
		t.Fatal(err)
	}
	if _, err = probe.Execute(t.Context(), probeCall); err != nil {
		t.Fatalf("runner remained fenced after server release: %v", err)
	}
	finish = make(chan struct{})
	callCtx, cancelCall := context.WithCancel(t.Context())
	go func() { _, e := localTool(f.bridge.tools, call.Name).Execute(callCtx, call); done <- e }()
	<-started
	cancelCall()
	if err = <-done; err == nil {
		t.Fatal("canceled interaction unexpectedly succeeded")
	}
	if _, err = probe.Execute(t.Context(), probeCall); err != nil {
		t.Fatalf("runner remained fenced after canceled server interaction: %v", err)
	}
}

func TestDuplicateSessionGrantPreservesOriginal(t *testing.T) {
	f := newDiscoveryFixture(t)
	bridge := &sessionAuthorizationBridge{}
	f.worker.ConfigPtrForTest().SessionCapabilities = bridge
	_, oldClose, err := f.worker.LocalSessionTools(t.Context(), f.principal, f.run, f.accepted, native.SessionToolsVersion)
	if err != nil {
		t.Fatal(err)
	}
	probe := bridge.tools[0]
	if _, _, err = f.worker.LocalSessionTools(t.Context(), f.principal, f.run, f.accepted, native.SessionToolsVersion); err == nil {
		t.Fatal("duplicate grant accepted")
	}
	call := agentruntime.RuntimeToolCall{Name: native.SessionToolsAuthorizeToolName, WorkspaceID: f.run.WorkspaceID, TurnID: f.run.TurnID, Arguments: json.RawMessage(`{"toolName":"skymythos_ui_present__v1"}`)}
	if _, err = probe.Execute(t.Context(), call); err != nil {
		t.Fatalf("duplicate grant disabled original: %v", err)
	}
	oldClose()
	if _, ok := f.worker.LocalInteractionsPtrForTest().Load(workspaceagent.LocalInteractionKey(f.principal.SubjectID, f.run)); ok {
		t.Fatal("original close did not remove gate")
	}
}

func TestRevokedPrincipalCanReleaseOnlyOwnInteraction(t *testing.T) {
	f := newDiscoveryFixture(t)
	bridge := &sessionAuthorizationBridge{}
	f.worker.ConfigPtrForTest().SessionCapabilities = bridge
	_, closeGrant, err := f.worker.LocalSessionTools(t.Context(), f.principal, f.run, f.accepted, native.SessionToolsVersion)
	if err != nil {
		t.Fatal(err)
	}
	defer closeGrant()
	probe := bridge.tools[0]
	call := agentruntime.RuntimeToolCall{Name: native.SessionToolsAuthorizeToolName, WorkspaceID: f.run.WorkspaceID, TurnID: f.run.TurnID, Arguments: json.RawMessage(`{"toolName":"skymythos_ask_user__v1","interactionId":"mine","phase":"acquire"}`)}
	if _, err = probe.Execute(t.Context(), call); err != nil {
		t.Fatal(err)
	}
	f.principals.principal.WorkspaceIDs = nil
	call.Arguments = json.RawMessage(`{"toolName":"skymythos_ask_user__v1","interactionId":"other","phase":"release"}`)
	if _, err = probe.Execute(t.Context(), call); err == nil {
		t.Fatal("revoked principal released another interaction")
	}
	call.Arguments = json.RawMessage(`{"toolName":"skymythos_ask_user__v1","interactionId":"mine","phase":"release"}`)
	if _, err = probe.Execute(t.Context(), call); err != nil {
		t.Fatalf("revoked principal could not release own interaction: %v", err)
	}
	call.Arguments = json.RawMessage(`{"toolName":"skymythos_ui_present__v1"}`)
	if _, err = probe.Execute(t.Context(), call); err == nil {
		t.Fatal("release restored revoked access")
	}
	f.principals.principal = f.principal
	if _, err = probe.Execute(t.Context(), call); err != nil {
		t.Fatalf("restored principal remained blocked: %v", err)
	}
}
