package agentshttp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/openapikey"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

// definitionInput 解码节点作者字段；执行态由服务端解析产生。
type definitionInput struct{ automation.Definition }

type authoredNode struct {
	ManagedAgentRef  *automation.ManagedAgentReference `json:"managedAgentRef,omitempty"`
	ID               string                            `json:"id"`
	Name             string                            `json:"name"`
	AgentRef         *automation.AgentReference        `json:"agentRef,omitempty"`
	Task             string                            `json:"task"`
	Inputs           []automation.Field                `json:"inputs"`
	Outputs          []automation.Field                `json:"outputs"`
	Model            string                            `json:"model,omitempty"`
	Capabilities     []string                          `json:"capabilities,omitempty"`
	MCPAllowedTools  map[string][]string               `json:"mcpAllowedTools,omitempty"`
	RuntimeOverride  string                            `json:"runtimeOverride,omitempty"`
	Timeout          string                            `json:"timeout"`
	Retries          string                            `json:"retries"`
	Environment      []automation.EnvironmentVariable  `json:"environment,omitempty"`
	LarkConnectionID string                            `json:"larkConnectionId,omitempty"`
	EnvironmentID    string                            `json:"environmentId,omitempty"`
	Approval         *automation.Approval              `json:"approval,omitempty"`
}

func (d *definitionInput) UnmarshalJSON(raw []byte) error {
	var wire struct {
		automation.Definition
		Graph struct {
			WorkNodes []json.RawMessage `json:"workNodes"`
			Edges     []automation.Edge `json:"edges"`
		} `json:"workGraph"`
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&wire); err != nil {
		return err
	}
	wire.Definition.Graph = automation.Graph{Edges: wire.Graph.Edges, WorkNodes: []automation.Node{}}
	for _, rawNode := range wire.Graph.WorkNodes {
		var n authoredNode
		if wire.AuthoringVersion == automation.ManagedAgentAuthoring {
			if err := rejectManagedNodeExecution(rawNode); err != nil {
				return err
			}
		}
		decoder := json.NewDecoder(bytes.NewReader(rawNode))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&n); err != nil {
			return err
		}
		if n.AgentRef != nil && (strings.TrimSpace(n.Model) != "" || len(n.Capabilities) > 0 || len(n.MCPAllowedTools) > 0) {
			return fmt.Errorf("%w: node %s cannot mix agentRef with direct model or capabilities", agentsservice.ErrInvalid, n.ID)
		}
		wire.Definition.Graph.WorkNodes = append(wire.Definition.Graph.WorkNodes, automation.Node{
			ID: n.ID, Name: n.Name, AgentRef: n.AgentRef, ManagedAgentRef: n.ManagedAgentRef, Task: n.Task, Inputs: n.Inputs, Outputs: n.Outputs,
			Model: n.Model, Capabilities: n.Capabilities, MCPAllowedTools: n.MCPAllowedTools, RuntimeOverride: n.RuntimeOverride,
			Timeout: n.Timeout, Retries: n.Retries, LarkConnectionID: n.LarkConnectionID, Environment: n.Environment, EnvironmentID: n.EnvironmentID, Approval: n.Approval,
		})
	}
	d.Definition = wire.Definition
	return nil
}

func rejectManagedNodeExecution(raw json.RawMessage) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return err
	}
	for _, name := range []string{
		"agentRef", "prompt", "rolePrompt", "model", "modelMode", "fallbackModel", "runtimeOverride", "agentRuntime",
		"capabilities", "agentCapabilities", "mcpAllowedTools", "approval", "executionDigest", "managedImageDigest",
		"managedImageTemplateId", "managedProtocol",
	} {
		for field := range fields {
			if !strings.EqualFold(name, field) {
				continue
			}
			var nodeID string
			_ = json.Unmarshal(fields["id"], &nodeID)
			return agentsservice.ManagedAgentInlineFields(nodeID)
		}
	}
	return nil
}

// flowSummaryList 返回流程列表需要的摘要，不带定义正文。
func (h Handler) flowSummaryList(w http.ResponseWriter, r *http.Request) {
	workspace := r.URL.Query().Get("workspaceId")
	principal, err := authz.RequireWorkspace(r.Context(), workspace)
	if err != nil {
		failure(w, r, agentsservice.ErrForbidden)
		return
	}
	values, err := h.Service.ListFlowOverviews(r.Context(), principal, workspace)
	if err != nil {
		failure(w, r, err)
		return
	}
	response.List(w, r, http.StatusOK, values, len(values))
}

// runGet 返回单次运行详情；OpenAPI 密钥调用方额外核验目标流程授权并隐藏内部 IM 投递状态。
func (h Handler) runGet(w http.ResponseWriter, r *http.Request) {
	workspace := r.URL.Query().Get("workspaceId")
	runID := r.URL.Query().Get("runId")
	if caller, isMachine := openapikey.CallerFromContext(r.Context()); isMachine {
		if workspace != caller.WorkspaceID || !caller.HasScope(openapikey.ScopeAutomationRunsRead) {
			failure(w, r, agentsservice.ErrForbidden)
			return
		}
		run, err := h.Service.GetRun(r.Context(), machineReadPrincipal(caller), workspace, runID)
		if err != nil {
			failure(w, r, err)
			return
		}
		if !caller.Allows(openapikey.ScopeAutomationRunsRead, openapikey.ResourceAutomationFlow, run.DefinitionID) {
			failure(w, r, agentsservice.ErrForbidden)
			return
		}
		response.OK(w, r, agentsservice.RunDetail{Run: run})
		return
	}
	principal, err := authz.RequireWorkspace(r.Context(), workspace)
	if err != nil {
		failure(w, r, agentsservice.ErrForbidden)
		return
	}
	value, err := h.Service.GetRunDetail(r.Context(), principal, workspace, runID)
	if err != nil {
		failure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

// runList 返回运行列表的一页。没有查询参数时与原来相同：最近 200 个运行。limit 大于 200 时返回 400。
// 信封的 nextCursor 用作下一次请求的 before。
func (h Handler) runList(w http.ResponseWriter, r *http.Request) {
	values := r.URL.Query()
	query, err := runQuery(values)
	if err != nil {
		failure(w, r, err)
		return
	}
	principal, query, ok := h.authorizeRunList(w, r, query)
	if !ok {
		return
	}
	page, err := h.Service.QueryRuns(r.Context(), principal, query)
	if err != nil {
		failure(w, r, err)
		return
	}
	response.ListPage(w, r, http.StatusOK, page.Runs, len(page.Runs), page.NextCursor)
}

func (h Handler) authorizeRunList(w http.ResponseWriter, r *http.Request, query agentsservice.RunQuery) (iam.Principal, agentsservice.RunQuery, bool) {
	if caller, isMachine := openapikey.CallerFromContext(r.Context()); isMachine {
		if query.WorkspaceID != caller.WorkspaceID || !caller.HasScope(openapikey.ScopeAutomationRunsRead) {
			failure(w, r, agentsservice.ErrForbidden)
			return iam.Principal{}, query, false
		}
		allowedIDs, isWs := caller.AllowedIDs(openapikey.ScopeAutomationRunsRead, openapikey.ResourceAutomationFlow)
		if !isWs {
			if len(allowedIDs) == 0 || (query.DefinitionID != "" && !slices.Contains(allowedIDs, query.DefinitionID)) {
				failure(w, r, agentsservice.ErrForbidden)
				return iam.Principal{}, query, false
			}
			if query.DefinitionID == "" {
				query.AllowedDefinitionIDs = allowedIDs
			}
		}
		return machineReadPrincipal(caller), query, true
	}
	principal, err := authz.RequireWorkspace(r.Context(), query.WorkspaceID)
	if err != nil {
		failure(w, r, agentsservice.ErrForbidden)
		return iam.Principal{}, query, false
	}
	return principal, query, true
}

func machineReadPrincipal(caller openapikey.Caller) iam.Principal {
	return iam.Principal{
		SubjectID:    "openapi-key:" + caller.KeyID,
		WorkspaceIDs: []string{caller.WorkspaceID},
		Memberships:  []iam.Membership{{WorkspaceID: caller.WorkspaceID, Role: iam.WorkspaceViewer}},
	}
}

// runQuery 读取 run-list 的查询参数。status 可以出现多次。
func runQuery(values url.Values) (agentsservice.RunQuery, error) {
	query := agentsservice.RunQuery{WorkspaceID: values.Get("workspaceId"), DefinitionID: values.Get("definitionId"), Statuses: values["status"]}
	if limit := values.Get("limit"); limit != "" {
		parsed, err := strconv.Atoi(limit)
		if err != nil || parsed < 1 {
			return query, agentsservice.ErrInvalid
		}
		query.Limit = parsed
	}
	before, err := agentsservice.ParseRunCursor(values.Get("before"))
	query.Before = before
	return query, err
}
