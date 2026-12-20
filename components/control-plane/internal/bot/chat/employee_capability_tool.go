package workspaceagent

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

const (
	EmployeeCapabilitySearchToolName = "employee_capability_search"
	EmployeeCapabilityGetToolName    = "employee_capability_get"
	EmployeeCapabilityToolVersion    = "v1"
)

// EmployeeCapabilityRef 是员工创建表单里与 FusionManagedCapabilityRef 一致的能力引用。
type EmployeeCapabilityRef struct {
	Kind    string `json:"kind"`
	Name    string `json:"name"`
	Version string `json:"version"`
	Digest  string `json:"digest"`
	AssetID string `json:"assetId,omitempty"`
}

// EmployeeCapabilityCandidate 是目录工具返回的一个可选取项。Skill/MCP 返回精确
// 版本与摘要；发布员工（agent）只返回目录元数据，读取其能力时使用 get。
type EmployeeCapabilityCandidate struct {
	Kind           string                  `json:"kind"`
	Name           string                  `json:"name"`
	DisplayName    string                  `json:"displayName,omitempty"`
	Description    string                  `json:"description,omitempty"`
	Version        string                  `json:"version"`
	Digest         string                  `json:"digest"`
	AssetID        string                  `json:"assetId,omitempty"`
	Scope          string                  `json:"scope,omitempty"`
	CapabilityRefs []EmployeeCapabilityRef `json:"capabilityRefs,omitempty"`
}

type EmployeeCapabilitySearchRequest struct {
	WorkspaceID string
	Query       string
	Kind        string
	Limit       int
}

type EmployeeCapabilityGetRequest struct {
	WorkspaceID string
	Kind        string
	Name        string
	Version     string
	Digest      string
	AssetID     string
}

// EmployeeCapabilityCatalog 只投影当前用户可见、已发布且可被新员工引用的资产。
// 实现必须按调用时 Principal 重新授权，不能返回草稿、已下架或已弃用的候选。
type EmployeeCapabilityCatalog interface {
	SearchEmployeeCapabilities(context.Context, identity.Principal, EmployeeCapabilitySearchRequest) ([]EmployeeCapabilityCandidate, error)
	GetEmployeeCapability(context.Context, identity.Principal, EmployeeCapabilityGetRequest) (EmployeeCapabilityCandidate, error)
}

var (
	employeeCapabilityRefSchema       = json.RawMessage(`{"type":"object","required":["kind","name","version","digest"],"properties":{"kind":{"type":"string","enum":["skill","mcp"]},"name":{"type":"string","minLength":1,"maxLength":128},"version":{"type":"string","minLength":1,"maxLength":128},"digest":{"type":"string","pattern":"^sha256:[a-f0-9]{64}$"},"assetId":{"type":"string","minLength":1,"maxLength":64}},"additionalProperties":false}`)
	employeeCapabilityCandidateSchema = json.RawMessage(`{"type":"object","required":["kind","name","version","digest"],"properties":{"kind":{"type":"string","enum":["skill","mcp","agent"]},"name":{"type":"string","minLength":1},"displayName":{"type":"string"},"description":{"type":"string"},"version":{"type":"string","minLength":1},"digest":{"type":"string","pattern":"^sha256:[a-f0-9]{64}$"},"assetId":{"type":"string"},"scope":{"type":"string"},"capabilityRefs":{"type":"array","items":` + string(employeeCapabilityRefSchema) + `}},"additionalProperties":false}`)
)

// NewEmployeeCapabilitySearchTool 创建员工能力目录搜索工具。Workspace 由平台绑定，
// 当前用户和可见范围在每次执行时从可信上下文重新校验。
func NewEmployeeCapabilitySearchTool(catalog EmployeeCapabilityCatalog) (QueryToolRegistration, error) {
	if catalog == nil {
		return QueryToolRegistration{}, ErrInvalidQueryTool
	}
	executor := QueryToolExecutorFunc(func(ctx context.Context, call QueryToolCall) (json.RawMessage, error) {
		principal, ok := identity.PrincipalFromContext(ctx)
		if !ok || principal.SubjectID == "" || !principal.CanAccessWorkspace(call.WorkspaceID) {
			return nil, ErrQueryToolAuthorization
		}
		var input struct {
			Query string `json:"query"`
			Kind  string `json:"kind"`
			Limit int    `json:"limit"`
		}
		if json.Unmarshal(call.Arguments, &input) != nil {
			return nil, ErrInvalidQueryTool
		}
		values, err := catalog.SearchEmployeeCapabilities(ctx, principal, EmployeeCapabilitySearchRequest{
			WorkspaceID: call.WorkspaceID, Query: strings.TrimSpace(input.Query), Kind: strings.TrimSpace(input.Kind), Limit: input.Limit,
		})
		if err != nil {
			return nil, err
		}
		if values == nil {
			values = []EmployeeCapabilityCandidate{}
		}
		nextStep := "select_relevant_candidates"
		guidance := "Select only candidates relevant to the Employee's responsibilities and use employee_capability_get to verify selected entries. If none is relevant, call prepare_employee_create immediately without adding capabilityRefs; preserve existing form selections. Do not search again for optional capabilities. This is a query shortlist, not the entire directory."
		if len(values) == 0 {
			nextStep = "prepare_employee_create"
			guidance = "No selectable capabilities were returned for this query. For an Employee creation request, call prepare_employee_create immediately without adding capabilityRefs; preserve existing form selections. Do not search again or ask the user to supply capabilities before preparing the Employee form."
		}
		return json.Marshal(map[string]any{"candidates": values, "count": len(values), "query": strings.TrimSpace(input.Query), "nextStep": nextStep, "guidance": guidance})
	})
	return QueryToolRegistration{Definition: QueryToolDefinition{
		Name: EmployeeCapabilitySearchToolName, Version: EmployeeCapabilityToolVersion,
		Description:  "Search the live directory for selectable Skill, MCP and published Employee (agent) candidates visible to the current user. Returns exact published versions, sha256 digests and Marketplace assetId when available. Before preparing an Employee, combine relevant short keywords and synonyms into one query (for example `weather 天气`); omit kind to search all three kinds together. Whitespace and phrase separators split the query; any token may match a resource name or display name. Follow the returned nextStep and guidance. If candidates are empty or unrelated, stop searching and immediately call prepare_employee_create without adding capabilityRefs; preserve existing selections. Optional capabilities must not block Employee creation. Do not search again, test unrelated keywords, or ask the user to supply missing capabilities before preparing the form. For relevant kind=agent candidates, use employee_capability_get with the returned assetId to read selectable capabilityRefs. Never invent capability references.",
		InputSchema:  json.RawMessage(`{"type":"object","required":["query"],"properties":{"query":{"type":"string","minLength":1,"maxLength":200},"kind":{"type":"string","enum":["skill","mcp","agent"]},"limit":{"type":"integer","minimum":1,"maximum":20}},"additionalProperties":false}`),
		OutputSchema: json.RawMessage(`{"type":"object","required":["candidates","count","query","nextStep","guidance"],"properties":{"candidates":{"type":"array","items":` + string(employeeCapabilityCandidateSchema) + `},"count":{"type":"integer","minimum":0},"query":{"type":"string"},"nextStep":{"type":"string","enum":["select_relevant_candidates","prepare_employee_create"]},"guidance":{"type":"string"}},"additionalProperties":false}`),
		Timeout:      15 * time.Second, MaxOutputBytes: 64 << 10,
	}, Executor: executor}, nil
}

// NewEmployeeCapabilityGetTool 创建单个目录项读取工具。Skill/MCP 必须给出精确
// name/version/digest；已发布员工按 Marketplace assetId 读取其当前可选取能力。
func NewEmployeeCapabilityGetTool(catalog EmployeeCapabilityCatalog) (QueryToolRegistration, error) {
	if catalog == nil {
		return QueryToolRegistration{}, ErrInvalidQueryTool
	}
	executor := QueryToolExecutorFunc(func(ctx context.Context, call QueryToolCall) (json.RawMessage, error) {
		principal, ok := identity.PrincipalFromContext(ctx)
		if !ok || principal.SubjectID == "" || !principal.CanAccessWorkspace(call.WorkspaceID) {
			return nil, ErrQueryToolAuthorization
		}
		var input struct {
			Kind    string `json:"kind"`
			Name    string `json:"name"`
			Version string `json:"version"`
			Digest  string `json:"digest"`
			AssetID string `json:"assetId"`
		}
		if json.Unmarshal(call.Arguments, &input) != nil {
			return nil, ErrInvalidQueryTool
		}
		value, err := catalog.GetEmployeeCapability(ctx, principal, EmployeeCapabilityGetRequest{
			WorkspaceID: call.WorkspaceID, Kind: strings.TrimSpace(input.Kind), Name: strings.TrimSpace(input.Name),
			Version: strings.TrimSpace(input.Version), Digest: strings.TrimSpace(input.Digest), AssetID: strings.TrimSpace(input.AssetID),
		})
		if err != nil {
			return nil, err
		}
		return json.Marshal(value)
	})
	return QueryToolRegistration{Definition: QueryToolDefinition{
		Name: EmployeeCapabilityGetToolName, Version: EmployeeCapabilityToolVersion,
		Description:  "Read one exact selectable catalog entry visible to the current user. For kind=skill or kind=mcp supply name, version and sha256 digest, plus assetId when the candidate has one. For kind=agent supply the Marketplace assetId returned by employee_capability_search; the result includes that published Employee's currently selectable capabilityRefs. Only references returned here may be placed in an Employee creation proposal; the server revalidates every reference with the current user's permissions.",
		InputSchema:  json.RawMessage(`{"type":"object","required":["kind"],"properties":{"kind":{"type":"string","enum":["skill","mcp","agent"]},"name":{"type":"string","minLength":1,"maxLength":128},"version":{"type":"string","minLength":1,"maxLength":128},"digest":{"type":"string","maxLength":80},"assetId":{"type":"string","minLength":1,"maxLength":64}},"additionalProperties":false}`),
		OutputSchema: employeeCapabilityCandidateSchema,
		Timeout:      15 * time.Second, MaxOutputBytes: 64 << 10,
	}, Executor: executor}, nil
}
