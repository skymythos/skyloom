package eino

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
)

const employeeSearchQuery = "skill skills git 仓库"

type emptyEmployeeCatalog struct {
	calls      []workspaceagent.EmployeeCapabilitySearchRequest
	principals []identity.Principal
}

func (c *emptyEmployeeCatalog) SearchEmployeeCapabilities(_ context.Context, p identity.Principal, q workspaceagent.EmployeeCapabilitySearchRequest) ([]workspaceagent.EmployeeCapabilityCandidate, error) {
	c.calls = append(c.calls, q)
	c.principals = append(c.principals, p)
	return nil, nil
}

func (*emptyEmployeeCatalog) GetEmployeeCapability(context.Context, identity.Principal, workspaceagent.EmployeeCapabilityGetRequest) (workspaceagent.EmployeeCapabilityCandidate, error) {
	return workspaceagent.EmployeeCapabilityCandidate{}, fmt.Errorf("unexpected capability lookup")
}

func employeeSearchRuntimeTools(t *testing.T, catalog *emptyEmployeeCatalog, repo *chattest.MemoryProposalRepository) []agentruntime.RuntimeTool {
	t.Helper()
	registration, err := workspaceagent.NewEmployeeCapabilitySearchTool(catalog)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := workspaceagent.NewQueryToolRegistry(registration)
	if err != nil {
		t.Fatal(err)
	}
	queries, err := registry.ResolveForTurn(t.Context(), queryToolAuthorizer{{Name: registration.Definition.Name, Version: registration.Definition.Version}}, workspaceagent.QueryToolAuthorizationRequest{TurnID: "turn-1", WorkspaceID: "workspace-1"})
	if err != nil {
		t.Fatal(err)
	}
	service, err := workspaceagent.NewProposalService(repo)
	if err != nil {
		t.Fatal(err)
	}
	proposal, err := workspaceagent.NewAuthorizedProposalTool(service, "chat-1", "turn-1", "workspace-1", "user-1")
	if err != nil {
		t.Fatal(err)
	}
	return turnTestRuntimeTools(t, workspaceagent.TurnRuntimeTools{QueryTools: queries, ProposalTool: proposal})
}

func employeeToolStream(name, id, arguments string) string {
	encoded, _ := json.Marshal(arguments)
	return "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"type\":\"message\",\"id\":\"msg\",\"role\":\"assistant\",\"content\":[],\"model\":\"claude\",\"stop_reason\":null,\"usage\":{\"input_tokens\":1,\"output_tokens\":0}}}\n\n" +
		fmt.Sprintf("event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"tool_use\",\"id\":%q,\"name\":%q,\"input\":{}}}\n\n", id, name) +
		fmt.Sprintf("event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":%s}}\n\n", encoded) +
		"event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n" +
		"event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"tool_use\"},\"usage\":{\"input_tokens\":1,\"output_tokens\":1}}\n\n" +
		"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"
}

type anthropicToolMessage struct {
	Messages []struct {
		Content json.RawMessage `json:"content"`
	} `json:"messages"`
}

type anthropicResultBlock struct {
	Type      string          `json:"type"`
	ToolUseID string          `json:"tool_use_id"`
	Content   json.RawMessage `json:"content"`
}

func checkEmployeeSearchResult(r *http.Request) error {
	var body anthropicToolMessage
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		return err
	}
	for _, message := range body.Messages {
		var blocks []anthropicResultBlock
		if json.Unmarshal(message.Content, &blocks) != nil {
			continue
		}
		for _, block := range blocks {
			if block.Type != "tool_result" || block.ToolUseID != "search-1" {
				continue
			}
			var content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			}
			if err := json.Unmarshal(block.Content, &content); err != nil {
				return err
			}
			if len(content) != 1 || content[0].Type != "text" {
				return fmt.Errorf("unexpected tool result content: %s", block.Content)
			}
			raw := content[0].Text
			var result struct {
				Query      string            `json:"query"`
				Candidates []json.RawMessage `json:"candidates"`
				Count      int               `json:"count"`
				NextStep   string            `json:"nextStep"`
				Guidance   string            `json:"guidance"`
			}
			if err := json.Unmarshal([]byte(raw), &result); err != nil {
				return err
			}
			if result.Query != employeeSearchQuery || result.Candidates == nil || len(result.Candidates) != 0 || result.Count != 0 || result.NextStep != "prepare_employee_create" || result.Guidance == "" {
				return fmt.Errorf("unexpected search result: %s", raw)
			}
			return nil
		}
	}
	return fmt.Errorf("search tool result missing")
}

func employeeSearchServer(t *testing.T, calls *int) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*calls++
		w.Header().Set("Content-Type", "text/event-stream")
		switch *calls {
		case 1:
			_, _ = io.WriteString(w, employeeToolStream("employee_capability_search__v1", "search-1", `{"query":"skill skills git 仓库"}`))
		case 2:
			if err := checkEmployeeSearchResult(r); err != nil {
				t.Error(err)
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			_, _ = io.WriteString(w, employeeToolStream("prepare_employee_create__v1", "proposal-1", `{"summary":"创建 skills 仓库维护员工","name":"Skills 仓库维护","description":"维护 skills 代码仓库","instructions":"根据需求创建或优化 skill"}`))
		case 3:
			_, _ = io.WriteString(w, anthropicTextStream("已准备待确认的员工提案。"))
		default:
			t.Errorf("unexpected model call %d", *calls)
			http.Error(w, "unexpected model call", http.StatusBadRequest)
		}
	}))
}

func TestEmployeeSearchEmptyResultContinuesToProposal(t *testing.T) {
	catalog := &emptyEmployeeCatalog{}
	repo := chattest.NewMemoryProposalRepository()
	tools := employeeSearchRuntimeTools(t, catalog, repo)
	calls := 0
	server := employeeSearchServer(t, &calls)
	defer server.Close()
	ctx, cancel := context.WithTimeout(identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "user-1", WorkspaceIDs: []string{"workspace-1"}}), 5*time.Second)
	defer cancel()
	runtime, err := New()
	if err != nil {
		t.Fatal(err)
	}
	result, err := runtime.Run(ctx, agentruntime.RuntimeRequest{
		TurnID: "turn-1", WorkspaceID: "workspace-1", Protocol: modelconfig.ModelProtocolAnthropicMessages,
		MaxOutputTokens: 65536, BaseURL: server.URL, APIKey: "test", Model: "test",
		UserMessage: "创建一个skills领域员工，维护skills代码仓库，根据需求创建或优化skill", AdditionalTools: tools,
		OnTextDelta: func(context.Context, string) error { return nil },
		Budget:      agentruntime.RuntimeBudget{Timeout: 120 * time.Second, MaxModelCalls: 8, MaxToolCalls: 16},
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if calls != 3 || result.Usage.ModelCalls != 3 || result.Usage.ToolCalls != 2 {
		t.Fatalf("calls=%d usage=%#v", calls, result.Usage)
	}
	if len(catalog.calls) != 1 || catalog.calls[0].Query != employeeSearchQuery || catalog.calls[0].Kind != "" || catalog.calls[0].WorkspaceID != "workspace-1" || catalog.principals[0].SubjectID != "user-1" {
		t.Fatalf("catalog calls=%#v principals=%#v", catalog.calls, catalog.principals)
	}
	proposals := repo.ListProposals(ctx, "user-1", "workspace-1", "chat-1")
	if len(proposals) != 1 || proposals[0].Kind != workspaceagent.ActionEmployeeCreate || proposals[0].Status != workspaceagent.ProposalPending || proposals[0].Result != nil {
		t.Fatalf("proposals=%#v", proposals)
	}
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(proposals[0].Payload, &payload); err != nil {
		t.Fatal(err)
	}
	if refs, ok := payload["capabilityRefs"]; ok && string(refs) != "[]" && string(refs) != "null" {
		t.Fatalf("unexpected capabilityRefs: %s", refs)
	}
}

func TestEmployeeCapabilityToolsAcceptLegacy76CharSavedVersion(t *testing.T) {
	legacyVersion := "0.0.0-saved." + strings.Repeat("a", 64)
	digest := "sha256:" + strings.Repeat("b", 64)
	getReg, err := workspaceagent.NewEmployeeCapabilityGetTool(&emptyEmployeeCatalog{})
	if err != nil {
		t.Fatal(err)
	}
	queryRegistry, err := workspaceagent.NewQueryToolRegistry(getReg)
	if err != nil {
		t.Fatal(err)
	}
	queries, err := queryRegistry.ResolveForTurn(t.Context(), queryToolAuthorizer{{Name: getReg.Definition.Name, Version: getReg.Definition.Version}}, workspaceagent.QueryToolAuthorizationRequest{TurnID: "turn-1", WorkspaceID: "workspace-1"})
	if err != nil {
		t.Fatal(err)
	}
	service, err := workspaceagent.NewProposalService(chattest.NewMemoryProposalRepository())
	if err != nil {
		t.Fatal(err)
	}
	proposal, err := workspaceagent.NewAuthorizedProposalTool(service, "chat-1", "turn-1", "workspace-1", "user-1")
	if err != nil {
		t.Fatal(err)
	}
	tools, err := workspaceagent.ResolveTurnRuntimeTools(workspaceagent.TurnRuntimeTools{QueryTools: queries, ProposalTool: proposal})
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]agentruntime.RuntimeTool{}
	for _, tool := range tools {
		byName[tool.Definition().ProviderName()] = tool
	}
	getArgs := fmt.Sprintf(`{"kind":"skill","name":"grafana-readonly","version":%q,"digest":%q}`, legacyVersion, digest)
	if _, _, err := byName["employee_capability_get__v1"].BindArguments("workspace-1", json.RawMessage(getArgs)); err != nil {
		t.Fatalf("employee_capability_get rejected 76-char version: %v", err)
	}
	createArgs := fmt.Sprintf(`{"summary":"创建 Grafana 只读员工","name":"Grafana 助手","capabilityRefs":[{"kind":"skill","name":"grafana-readonly","version":%q,"digest":%q}]}`, legacyVersion, digest)
	if _, _, err := byName["prepare_employee_create__v1"].BindArguments("workspace-1", json.RawMessage(createArgs)); err != nil {
		t.Fatalf("prepare_employee_create rejected 76-char version: %v", err)
	}
}
