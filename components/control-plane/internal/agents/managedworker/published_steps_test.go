package managedworker_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/managedworker"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
)

func TestPublishedStepsExecuteFrozenBindings(t *testing.T) {
	for _, tc := range []struct {
		name, mode, want string
		attempts         int
	}{
		{"typed output", "ok", "succeeded", 1}, {"retry invalid json", "retry", "succeeded", 2},
		{"reject missing input", "missing", "failed", 0}, {"reject wrong type", "bad", "failed", 2},
		{"timeout", "timeout", "failed", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == "POST" && r.URL.Path == "/sandboxes" {
					_ = json.NewEncoder(w).Encode(e2bclient.Sandbox{SandboxID: "sbx-test", TemplateID: "tpl"})
					return
				}
				w.WriteHeader(http.StatusNoContent)
			}))
			defer srv.Close()
			calls, delivered := 0, 0
			cfg := managed.Config{AuthorizeAutomationStep: func(context.Context, managed.RunSpec, managed.NodeSpec) error { return nil }, Pool: mustTestPool(t, srv.URL), Store: managed.NewMemoryStore(), Secrets: managed.NewMemorySecretStore(nil), Blobs: transcriptstore.NewMemoryBlobSink(),
				NodeExecutor: func(ctx context.Context, _ managed.RunRecord, _ *e2bclient.Client, _ e2bclient.EnvdTarget, n managed.NodeSpec) (managed.NodeResult, error) {
					if n.ID == "review" {
						calls++
						if n.Model.Instructions != "review rules" || !strings.HasPrefix(n.Prompt, "Review 42\n{{{input.pr}}}") {
							t.Errorf("unexpected review step %q: %q", n.Model.Instructions, n.Prompt)
						}
						if tc.mode == "timeout" {
							<-ctx.Done()
							return managed.NodeResult{}, ctx.Err()
						}
						if tc.mode == "bad" || (tc.mode == "retry" && calls == 1) {
							return managed.NodeResult{OutputText: `{"report":false}`, Usage: managed.ModelUsage{InputTokens: 7}, Attempt: 1}, nil
						}
						return managed.NodeResult{OutputText: `{"report":"ready {{{input.pr}}}","extra":"unbound"}`}, nil
					}
					delivered++
					if n.Model.Instructions != "write summary" || n.Prompt != "Summarize ready {{{input.pr}}}\n{{{input.pr}}}" {
						t.Errorf("unsafe substitution %q: %q", n.Model.Instructions, n.Prompt)
					}
					return managed.NodeResult{OutputText: "summary"}, nil
				}}
			orch, err := managed.NewOrchestrator(cfg)
			if err != nil {
				t.Fatal(err)
			}
			worker, err := managedworker.New(orch, "e2b-test")
			if err != nil {
				t.Fatal(err)
			}
			step := func(id, role, prompt string, v uint64) automation.Node {
				return automation.Node{ID: id, Name: id, RolePrompt: role, Task: prompt, Prompt: prompt,
					ManagedAgentRef: &automation.ManagedAgentReference{AgentID: "ma-" + id, Version: v}, ExecutionDigest: "sha256:" + strings.Repeat("b", 64),
					Model: "gw::m", ModelMode: "fixed", RuntimeID: agentruntime.DefaultTaskRuntimeID, ManagedProtocol: agentruntime.ProtocolAnthropicMessages, Timeout: "30s", Retries: "1"}
			}
			a, b := step("review", "review rules", "Review {{{input.pr}}}", 3), step("summary", "write summary", "Summarize {{{input.report}}}", 1)
			a.Inputs = []automation.Field{{Name: "pr", Source: "task:number", Required: true, Type: "number"}}
			a.Outputs = []automation.Field{{Name: "report", Required: true, Type: "string"}, {Name: "extra", Type: "string"}}
			b.Inputs = []automation.Field{{Name: "report", Required: true, Type: "string", Source: "worknode:review:report"}}
			if tc.mode == "timeout" {
				a.Timeout = "10ms"
			}
			req := automation.ExecuteRequest{RunID: "automation-0123456789abcdef0123456789abcdef", RunAs: "actor", Inputs: map[string]any{"number": 42}, UserMessage: "{{{input.pr}}}",
				Revision: automation.Revision{Digest: "sha256:abc", Definition: automation.Definition{AuthoringVersion: 2, ID: "flow", WorkspaceID: "ws", Graph: automation.Graph{WorkNodes: []automation.Node{a, b}, Edges: []automation.Edge{{Source: "review", Target: "summary"}}}}},
				Models:   []automation.ModelCredential{{ModelBinding: automation.ModelBinding{Ref: "gw::m", ModelID: "test", Protocol: agentruntime.ProtocolAnthropicMessages}, Secret: "test", BaseURL: "https://gw.invalid"}}}
			if tc.mode == "missing" {
				req.Inputs = nil
			}
			if _, err := worker.Start(t.Context(), req); err != nil {
				t.Fatal(err)
			}
			restarted, err := managed.NewOrchestrator(cfg)
			if err != nil {
				t.Fatal(err)
			}
			restored, err := managedworker.New(restarted, "e2b-test")
			if err != nil {
				t.Fatal(err)
			}
			if _, err = restored.Recover(t.Context(), req); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			if ok, err := restarted.ProcessOne(ctx); !ok || (err != nil) != (tc.want == "failed") {
				t.Fatalf("process %v %v", ok, err)
			}
			got, err := restored.Get(ctx, "ws", req.RunID)
			if err != nil || got.Status != tc.want || calls != tc.attempts || len(got.Nodes) != 2 {
				t.Fatalf("calls=%d result=%+v err=%v", calls, got, err)
			}
			if tc.attempts == 2 && (got.Nodes[0].Usage == nil || got.Nodes[0].Usage.InputTokens < 7 || got.Nodes[0].Attempt != 2) {
				t.Fatalf("missing previous attempt usage or incorrect attempt: %+v", got.Nodes[0])
			}
			if tc.want == "succeeded" {
				if delivered != 1 || got.Nodes[0].Attempt != tc.attempts || got.Nodes[0].Output["report"] != "ready {{{input.pr}}}" || got.Nodes[1].Output["result"] != "summary" || got.Nodes[0].ManagedAgentRef == nil || got.Nodes[0].ManagedAgentRef.Version != 3 {
					t.Fatalf("outputs %+v", got.Nodes)
				}
				if got.Nodes[0].AttemptID == "" || got.Nodes[0].Generation != 1 || got.Nodes[1].AttemptID == "" || got.Nodes[1].Generation != 1 {
					t.Fatalf("missing attemptId/generation on succeeded managed nodes: %+v", got.Nodes)
				}
				again, err := restored.Get(ctx, "ws", req.RunID)
				if err != nil || again.Nodes[0].AttemptID != got.Nodes[0].AttemptID || again.Nodes[1].AttemptID != got.Nodes[1].AttemptID {
					t.Fatalf("non-deterministic attemptId across Get: %+v vs %+v (err=%v)", again.Nodes, got.Nodes, err)
				}
			} else if delivered != 0 || len(got.Nodes[0].Output) > 0 {
				t.Fatalf("invalid result delivered %+v", got.Nodes)
			}
		})
	}
}

func TestPublishedStepsInjectReviewedFlowMemory(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" && r.URL.Path == "/sandboxes" {
			_ = json.NewEncoder(w).Encode(e2bclient.Sandbox{SandboxID: "sbx-mem", TemplateID: "tpl"})
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	var seenPrompt string
	cfg := managed.Config{
		AuthorizeAutomationStep: func(context.Context, managed.RunSpec, managed.NodeSpec) error { return nil },
		Pool:                    mustTestPool(t, srv.URL),
		Store:                   managed.NewMemoryStore(),
		Secrets:                 managed.NewMemorySecretStore(nil),
		Blobs:                   transcriptstore.NewMemoryBlobSink(),
		NodeExecutor: func(_ context.Context, _ managed.RunRecord, _ *e2bclient.Client, _ e2bclient.EnvdTarget, n managed.NodeSpec) (managed.NodeResult, error) {
			seenPrompt = n.Prompt
			return managed.NodeResult{OutputText: "done"}, nil
		},
	}
	orch, err := managed.NewOrchestrator(cfg)
	if err != nil {
		t.Fatal(err)
	}
	worker, err := managedworker.New(orch, "e2b-test")
	if err != nil {
		t.Fatal(err)
	}
	req := automation.ExecuteRequest{
		RunID: "automation-11111111111111111111111111111111",
		RunAs: "actor",
		Revision: automation.Revision{
			Digest: "sha256:mem",
			Definition: automation.Definition{
				AuthoringVersion: automation.ManagedAgentAuthoring,
				ID:               "flow-mem",
				WorkspaceID:      "ws",
				Graph: automation.Graph{
					WorkNodes: []automation.Node{{
						ID:              "step",
						Name:            "step",
						RolePrompt:      "rules",
						Task:            "Execute task",
						Prompt:          "Execute task",
						ManagedAgentRef: &automation.ManagedAgentReference{AgentID: "ma-step", Version: 1},
						ExecutionDigest: "sha256:" + strings.Repeat("c", 64),
						Model:           "gw::m",
						ModelMode:       "fixed",
						RuntimeID:       agentruntime.DefaultTaskRuntimeID,
						ManagedProtocol: agentruntime.ProtocolAnthropicMessages,
						Timeout:         "30s",
						Retries:         "0",
					}},
				},
			},
		},
		Models: []automation.ModelCredential{{
			ModelBinding: automation.ModelBinding{Ref: "gw::m", ModelID: "test", Protocol: agentruntime.ProtocolAnthropicMessages},
			Secret:       "test",
			BaseURL:      "https://gw.invalid",
		}},
		Nodes: []automation.NodeMaterialization{{
			NodeID: "step",
			Memory: []automation.FlowMemoryEntry{{ID: "mem-1", Revision: 2, NodeID: "step", SourceRunID: "run-0", Content: "Verify ledger totals before reply."}},
		}},
	}
	if _, err := worker.Start(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	if ok, err := orch.ProcessOne(t.Context()); !ok || err != nil {
		t.Fatalf("ProcessOne = %v, %v", ok, err)
	}
	if !strings.Contains(seenPrompt, "Reviewed experience from prior runs of this Automation") || !strings.Contains(seenPrompt, "Verify ledger totals before reply.") {
		t.Fatalf("expected reviewed flow memory in rendered prompt, got %q", seenPrompt)
	}
}
