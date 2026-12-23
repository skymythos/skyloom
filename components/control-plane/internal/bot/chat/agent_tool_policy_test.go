package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type mutableAgentToolPolicy struct {
	allowed bool
	err     error
}

func (p *mutableAgentToolPolicy) AllowTool(context.Context, string) (bool, error) {
	return p.allowed, p.err
}

func TestQueryPolicyHidesAndRevokesAlreadyProjectedTools(t *testing.T) {
	executor := &recordingQueryExecutor{}
	r, err := workspaceagent.NewQueryToolRegistry(workspaceagent.QueryToolRegistration{Definition: workspaceagent.QueryToolDefinition{Name: "read_resource", Version: "v1", Description: "Read", InputSchema: json.RawMessage(`{"type":"object"}`), OutputSchema: json.RawMessage(`{"type":"object"}`), Timeout: time.Second, MaxOutputBytes: 1024}, Executor: executor})
	if err != nil {
		t.Fatal(err)
	}
	policy := &mutableAgentToolPolicy{}
	r.UseToolPolicy(policy)
	authorizer := &fixedQueryAuthorizer{refs: []workspaceagent.QueryToolRef{{Name: "read_resource", Version: "v1"}}}
	request := workspaceagent.QueryToolAuthorizationRequest{TurnID: "turn", WorkspaceID: "workspace"}
	tools, err := r.ResolveForTurn(t.Context(), authorizer, request)
	if err != nil || len(tools) != 0 {
		t.Fatal(tools, err)
	}
	policy.allowed = true
	tools, err = r.ResolveForTurn(t.Context(), authorizer, request)
	if err != nil || len(tools) != 1 {
		t.Fatal(tools, err)
	}
	call := workspaceagent.QueryToolCall{TurnID: "turn", WorkspaceID: "workspace", Name: "read_resource", Version: "v1", Arguments: json.RawMessage(`{"workspaceId":"workspace"}`)}
	if _, err = tools[0].ExecuteQuery(t.Context(), call); err != nil {
		t.Fatal(err)
	}
	policy.allowed = false
	if _, err = tools[0].ExecuteQuery(t.Context(), call); !errors.Is(err, workspaceagent.ErrQueryToolAuthorization) || len(executor.calls) != 1 {
		t.Fatal("cached query bypassed revocation", err, executor.calls)
	}
	policy.err = errors.New("policy storage unavailable")
	if _, err = r.ResolveForTurn(t.Context(), authorizer, request); !errors.Is(err, policy.err) {
		t.Fatal("discovery failed open", err)
	}
	if _, err = tools[0].ExecuteQuery(t.Context(), call); !errors.Is(err, policy.err) {
		t.Fatal("execution failed open", err)
	}
}

func TestKnowledgePolicyControlsDiscoveryAndCachedExecution(t *testing.T) {
	f := newKnowledgeToolsFixture(t)
	policy := &mutableAgentToolPolicy{}
	resolver := &workspaceagent.KnowledgeTools{Service: f.service, Policy: policy}
	tools, prompt, err := resolver.ResolveKnowledgeTools(t.Context(), f.principal, f.lease.Turn)
	if err != nil || len(tools) != 0 || prompt != "" {
		t.Fatal("closed tools leaked", tools, prompt, err)
	}
	policy.allowed = true
	tools, prompt, err = resolver.ResolveKnowledgeTools(t.Context(), f.principal, f.lease.Turn)
	if err != nil || len(tools) != 5 || prompt == "" {
		t.Fatal(len(tools), prompt, err)
	}
	policy.allowed = false
	ctx := iam.WithPrincipal(t.Context(), f.principal)
	call := agentruntime.RuntimeToolCall{TurnID: f.lease.Turn.ID, WorkspaceID: f.lease.Turn.WorkspaceID, Name: tools[0].Definition().ProviderName(), Arguments: knowledgeArguments(t, map[string]any{})}
	if _, err = tools[0].Execute(ctx, call); !errors.Is(err, agentruntime.ErrRuntimeToolInvocation) {
		t.Fatal("cached knowledge tool bypassed policy", err)
	}
	// 同一领域服务的正常页面读取不经过 Agent 策略。
	if _, err = f.service.GetDetail(ctx, workspaceagent.KnowledgeToolPrincipal(f.principal, f.lease.Turn.WorkspaceID), f.base.ID); err != nil {
		t.Fatal("policy changed business resource permissions", err)
	}
	policy.err = errors.New("storage unavailable")
	if _, _, err = resolver.ResolveKnowledgeTools(ctx, f.principal, f.lease.Turn); !errors.Is(err, policy.err) {
		t.Fatal(err)
	}
}

func TestRuntimePolicyPartialScopeAndFailureRemainClosed(t *testing.T) {
	policy := &mutableAgentToolPolicy{allowed: true}
	tools, err := agentruntime.NewRuntimeTools([]agentruntime.RuntimeToolDefinition{{Kind: agentruntime.RuntimeToolQuery, Name: "read", Version: "v1", Description: "Read", InputSchema: json.RawMessage(`{"type":"object"}`), OutputSchema: json.RawMessage(`{"type":"object"}`), Timeout: time.Second, MaxOutputBytes: 1024}}, agentruntime.RuntimeToolExecutorFunc(func(context.Context, agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		return json.RawMessage(`{}`), nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	wrapped, _, err := workspaceagent.GateRuntimeTools(t.Context(), policy, tools, "help")
	call := agentruntime.RuntimeToolCall{Name: "read__v1", TurnID: "turn", WorkspaceID: "workspace", Arguments: json.RawMessage(`{}`)}
	if err != nil {
		t.Fatal(err)
	}
	if _, err = wrapped[0].Execute(t.Context(), call); err != nil {
		t.Fatal(err)
	}
	policy.err = errors.New("policy unavailable")
	if _, err = wrapped[0].Execute(t.Context(), call); !errors.Is(err, agentruntime.ErrRuntimeToolInvocation) {
		t.Fatal(err)
	}
	if _, _, err = workspaceagent.GateRuntimeTools(t.Context(), policy, tools, "help"); !errors.Is(err, policy.err) {
		t.Fatal(err)
	}
}

func TestProjectPolicyRevokesAlreadyProjectedTool(t *testing.T) {
	f := newDiscoveryFixture(t)
	app := f.worker.ConfigPtrForTest().ProjectTools.(*workspaceagent.Application)
	policy := &mutableAgentToolPolicy{}
	app.UseToolPolicy(policy)
	tools, prompt, err := app.ResolveProjectTools(t.Context(), f.principal, f.lease.Turn)
	if err != nil || len(tools) != 0 || prompt != "" {
		t.Fatal(len(tools), prompt, err)
	}
	policy.allowed = true
	tools, _, err = app.ResolveProjectTools(t.Context(), f.principal, f.lease.Turn)
	if err != nil || len(tools) != 2 {
		t.Fatal(len(tools), err)
	}
	call := agentruntime.RuntimeToolCall{Name: "project_lookup__v1", TurnID: f.lease.Turn.ID, WorkspaceID: f.lease.Turn.WorkspaceID, Arguments: json.RawMessage(`{}`)}
	policy.allowed = false
	if _, err = tools[0].Execute(t.Context(), call); !errors.Is(err, agentruntime.ErrRuntimeToolInvocation) {
		t.Fatal("cached project tool bypassed revocation", err)
	}
}
