package operation

import (
	_ "embed"
	"encoding/json"
	"errors"
	"net/url"
	"sort"
	"strings"

	jsonschema "github.com/santhosh-tekuri/jsonschema/v6"
)

//go:embed catalog.gen.json
var catalogJSON []byte

var ErrInvalidOperation = errors.New("invalid platform operation")

// Parameter 描述 JSON 工具可提交的查询参数；不授予资源访问权。
type Parameter struct {
	Name        string          `json:"name"`
	Required    bool            `json:"required,omitempty"`
	Description string          `json:"description,omitempty"`
	Schema      json.RawMessage `json:"schema,omitempty"`
	Style       string          `json:"style,omitempty"`
	Explode     *bool           `json:"explode,omitempty"`
}

// Definition 是当前 HTTP 操作的协议投影；业务授权由原 handler 执行。
type Definition struct {
	OperationID        string          `json:"operationId"`
	Method             string          `json:"method"`
	ReadOnly           bool            `json:"readOnly"`
	Path               string          `json:"path"`
	Summary            string          `json:"summary"`
	Product            string          `json:"product,omitempty"`
	Description        string          `json:"description,omitempty"`
	Parameters         []Parameter     `json:"parameters"`
	RequestRequired    bool            `json:"requestRequired"`
	RequestSchema      json.RawMessage `json:"requestSchema,omitempty"`
	Executable         bool            `json:"executable"`
	ProtocolLimitation string          `json:"protocolLimitation,omitempty"`
}

type compiledOperation struct {
	definition Definition
	request    *jsonschema.Schema
	parameters map[string]*jsonschema.Schema
}

// Catalog 由构建时 OpenAPI 快照生成，查找结果不是 IAM 授权证明。
type Catalog struct {
	operations map[string]compiledOperation
	components json.RawMessage
}

// NewCatalog 校验生成物并编译输入 schema；无效目录在启动时失败。
func NewCatalog() (*Catalog, error) { return newCatalog(catalogJSON) }

func newCatalog(raw []byte) (*Catalog, error) {
	document, compiler, err := catalogCompiler(raw)
	if err != nil {
		return nil, err
	}
	catalog := &Catalog{operations: map[string]compiledOperation{}, components: document.Components}
	for index, definition := range document.Operations {
		if _, exists := catalog.operations[definition.OperationID]; exists {
			return nil, ErrInvalidOperation
		}
		definition.Product = operationProduct(definition.Path)
		compiled, err := compileOperation(definition, index, compiler)
		if err != nil {
			return nil, err
		}
		catalog.operations[definition.OperationID] = compiled
	}
	return catalog, nil
}

// normalizeOpenAPISchema 仅适配 3.0 nullable；保留原来的枚举和组合约束。
func normalizeOpenAPISchema(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		result := make(map[string]any, len(typed))
		for key, item := range typed {
			if key != "nullable" {
				result[key] = normalizeOpenAPISchema(item)
			}
		}
		if typed["nullable"] == true {
			return map[string]any{"anyOf": []any{result, map[string]any{"type": "null"}}}
		}
		return result
	case []any:
		result := make([]any, len(typed))
		for i, item := range typed {
			result[i] = normalizeOpenAPISchema(item)
		}
		return result
	default:
		return value
	}
}

// Search 按操作名称、路径与产品说明搜索；返回有限元数据，不包含凭据或资源数据。
func (catalog *Catalog) Search(query string, limit int) []Definition {
	return catalog.SearchAllowed(query, limit, nil)
}

// SearchAllowed 在排序和数量限制前过滤调用方不可见的操作，不代替业务授权。
func (catalog *Catalog) SearchAllowed(query string, limit int, allowed func(Definition) bool) []Definition {
	if limit <= 0 || limit > 20 {
		limit = 10
	}
	terms := strings.Fields(strings.ToLower(strings.TrimSpace(query)))
	type match struct {
		definition Definition
		score      int
	}
	matches := []match{}
	for _, operation := range catalog.operations {
		definition := operation.definition
		if !definitionAllowed(definition, allowed) {
			continue
		}
		score := operationSearchScore(definition, terms)
		if len(terms) == 0 || score > 0 {
			matches = append(matches, match{definition, score})
		}
	}
	sort.Slice(matches, func(i, j int) bool {
		if matches[i].score != matches[j].score {
			return matches[i].score > matches[j].score
		}
		return matches[i].definition.OperationID < matches[j].definition.OperationID
	})
	if len(matches) > limit {
		matches = matches[:limit]
	}
	result := make([]Definition, 0, len(matches))
	for _, item := range matches {
		item.definition.RequestSchema = nil
		item.definition.Parameters = nil
		item.definition.Description = ""
		result = append(result, item.definition)
	}
	return result
}

// Describe 返回操作合同及可达的 schema 引用；权限仍以调用时原 API 判定为准。
func (catalog *Catalog) Describe(id string) (json.RawMessage, bool) {
	return catalog.DescribeAllowed(id, nil)
}

type operationSchemaComponents struct {
	Schemas map[string]any `json:"schemas"`
}

type operationDescriptionPayload struct {
	Operation  Definition                `json:"operation"`
	Components operationSchemaComponents `json:"components"`
}

// DescribeAllowed 仅返回调用方可见的合同；不可见与不存在使用同一结果。
func (catalog *Catalog) DescribeAllowed(id string, allowed func(Definition) bool) (json.RawMessage, bool) {
	operation, ok := catalog.operations[id]
	if !ok || !definitionAllowed(operation.definition, allowed) {
		return nil, false
	}
	var componentsPayload operationSchemaComponents
	_ = json.Unmarshal(catalog.components, &componentsPayload)
	reachable := map[string]any{}
	raw, _ := json.Marshal(operation.definition)
	var definition any
	_ = json.Unmarshal(raw, &definition)
	collectSchemaReferences(definition, componentsPayload.Schemas, reachable)
	result, _ := json.Marshal(operationDescriptionPayload{
		Operation:  operation.definition,
		Components: operationSchemaComponents{Schemas: reachable},
	})
	return result, true
}

func definitionAllowed(definition Definition, allowed func(Definition) bool) bool {
	return allowed == nil || allowed(definition)
}

func collectSchemaReferences(value any, schemas, reachable map[string]any) {
	switch typed := value.(type) {
	case map[string]any:
		collectReferencedSchema(typed, schemas, reachable)
		for _, item := range typed {
			collectSchemaReferences(item, schemas, reachable)
		}
	case []any:
		for _, item := range typed {
			collectSchemaReferences(item, schemas, reachable)
		}
	}
}

func collectReferencedSchema(value, schemas, reachable map[string]any) {
	ref, ok := value["$ref"].(string)
	if !ok || !strings.HasPrefix(ref, "#/components/schemas/") {
		return
	}
	key := strings.TrimPrefix(ref, "#/components/schemas/")
	if _, seen := reachable[key]; seen {
		return
	}
	schema, exists := schemas[key]
	if !exists {
		return
	}
	reachable[key] = schema
	collectSchemaReferences(schema, schemas, reachable)
}

// Prepare 只接受目录中的 operationId 与声明的 JSON 输入，不能选择 URL 或请求头。
func (catalog *Catalog) Prepare(id string, query map[string]any, body json.RawMessage) (Definition, url.Values, []byte, error) {
	operation, ok := catalog.operations[id]
	if !ok || !operation.definition.Executable || len(query) > 100 || len(body) > 256<<10 {
		return operation.definition, nil, nil, ErrInvalidOperation
	}
	values, err := prepareQuery(operation, query)
	if err != nil {
		return operation.definition, nil, nil, err
	}
	canonical, err := prepareBody(operation, body)
	return operation.definition, values, canonical, err
}

func operationSearchScore(definition Definition, terms []string) int {
	haystack := strings.ToLower(definition.OperationID + " " + definition.Path + " " + definition.Product + " " + definition.Summary + " " + definition.Description)
	score := 0
	for _, term := range terms {
		if strings.Contains(haystack, term) {
			score++
		}
	}
	return score
}

// operationProduct 只补充当前产品查询词，不改变线上的 operationId 和 path。
func operationProduct(path string) string {
	for _, product := range []struct{ prefix, label string }{
		{"/api/v1/marketplace/asset-", "Marketplace 员工市场 员工定义 employee definition publish 发布 Agent 资产"},
		{"/api/v1/cowork", "Automations 自动化"},
		{"/api/v1/chat", "SkyBot 会话 项目"},
		{"/api/v1/employees", "Employees 员工"},
		{"/api/v1/development-environment", "个人开发机 dev-machine"},
		{"/api/v1/knowledge", "Knowledge 知识"},
		{"/api/v1/task", "Tasks 任务"},
	} {
		if strings.HasPrefix(path, product.prefix) {
			return product.label
		}
	}
	return ""
}
