package openapi

import (
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

var invalidName = regexp.MustCompile(`[^a-zA-Z0-9_.-]+`)

func (e *Engine) compilePath(doc map[string]any, path string, value any, auth string) error {
	if !strings.HasPrefix(path, "/") || strings.ContainsAny(path, "?#") {
		return fmt.Errorf("invalid operation path %q", path)
	}
	item, err := resolve(doc, value)
	if err != nil {
		return err
	}
	for _, method := range []string{"get", "put", "post", "delete", "options", "head", "patch", "trace"} {
		opValue, exists := item[method]
		if !exists {
			continue
		}
		op, err := resolve(doc, opValue)
		if err != nil {
			return err
		}
		if err := validateSecurity(doc, op, auth); err != nil {
			return fmt.Errorf("%s %s: %w", method, path, err)
		}
		compiled, err := e.compileOperation(doc, item, op, method, path, auth)
		if err != nil {
			return fmt.Errorf("%s %s: %w", method, path, err)
		}
		name := compiled.tool.Name
		e.operations[name] = compiled
		e.names = append(e.names, name)
	}
	return nil
}

func (e *Engine) uniqueName(id, method, path string) string {
	if id == "" {
		id = method + path
	}
	base := strings.Trim(invalidName.ReplaceAllString(id, "_"), "_")
	if base == "" {
		base = "operation"
	}
	if len(base) > 110 {
		base = base[:110]
	}
	name := base
	for suffix := 2; e.operations[name] != nil; suffix++ {
		name = base + "_" + strconv.Itoa(suffix)
	}
	return name
}

func (e *Engine) compileOperation(doc, item, op map[string]any, method, path, auth string) (*operation, error) {
	parameters, err := compileParameters(doc, item, op, auth, e.query)
	if err != nil {
		return nil, err
	}
	if err := validatePathParameters(path, parameters); err != nil {
		return nil, err
	}
	schema := inputSchema(parameters)
	if err := addRequestBody(doc, op, schema); err != nil {
		return nil, err
	}
	schema, err = reachableSchema(doc, schema)
	if err != nil {
		return nil, err
	}
	description := strings.TrimSpace(str(op["summary"]) + "\n" + str(op["description"]))
	tool := &mcp.Tool{Name: e.uniqueName(str(op["operationId"]), method, path), InputSchema: schema, Description: description}
	encodedBytes, err := e.checkToolBudget(tool)
	if err != nil {
		return nil, err
	}
	validator, err := compileSchema(schema)
	if err != nil {
		return nil, fmt.Errorf("compile input schema: %w", err)
	}
	e.toolBytes += encodedBytes
	return &operation{tool: tool, method: strings.ToUpper(method), path: path, parameters: parameters, validator: validator}, nil
}

func compileParameters(doc, item, op map[string]any, auth string, query map[string]string) ([]parameter, error) {
	byKey := map[string]parameter{}
	for _, owner := range []map[string]any{item, op} {
		values, _ := owner["parameters"].([]any)
		parameters, err := compileParameterDefinitions(doc, values, auth, query)
		if err != nil {
			return nil, err
		}
		for _, param := range parameters {
			byKey[param.location+":"+param.name] = param
		}
	}
	keys := make([]string, 0, len(byKey))
	for key := range byKey {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	result := make([]parameter, 0, len(keys))
	for _, key := range keys {
		result = append(result, byKey[key])
	}
	return result, nil
}

func compileParameterDefinitions(doc map[string]any, values []any, auth string, query map[string]string) ([]parameter, error) {
	result := make([]parameter, 0, len(values))
	for _, value := range values {
		p, err := resolve(doc, value)
		if err != nil {
			return nil, err
		}
		param, err := compileParameter(p)
		if err != nil {
			return nil, err
		}
		if param.location == "header" && authenticationHeader(doc, param.name) {
			return nil, fmt.Errorf("authentication parameter %q must be injected", param.name)
		}
		if auth == "query" && param.location == "query" && authenticationQuery(doc, param.name, query) {
			// 查询参数凭据由可信连接注入，不能再次成为模型可填写或可覆盖的输入。
			continue
		}
		result = append(result, param)
	}
	return result, nil
}

func compileParameter(p map[string]any) (parameter, error) {
	param := parameter{name: str(p["name"]), location: str(p["in"]), style: str(p["style"]), schema: p["schema"], required: boolean(p["required"])}
	if err := validateParameterDefinition(p, param); err != nil {
		return param, err
	}
	defaults := map[string]string{"path": "simple", "query": "form", "header": "simple"}
	if defaults[param.location] == "" {
		return param, fmt.Errorf("unsupported parameter location %q", param.location)
	}
	if param.location == "header" && (forbiddenHeader(param.name) || api.IsReservedCallerIdentityHeader(param.name)) {
		return param, fmt.Errorf("reserved header parameter %q", param.name)
	}
	if param.style == "" {
		param.style = defaults[param.location]
	}
	param.explode = param.style == "form"
	if value, ok := p["explode"]; ok {
		param.explode = boolean(value)
	}
	if !supportedStyle(param) {
		return param, fmt.Errorf("unsupported parameter style %s/%s", param.location, param.style)
	}
	if param.location == "path" && !param.required {
		return param, fmt.Errorf("path parameter must be required")
	}
	return param, nil
}

func validateParameterDefinition(p map[string]any, param parameter) error {
	if param.name == "" || param.schema == nil || p["content"] != nil || boolean(p["allowReserved"]) {
		return fmt.Errorf("unsupported parameter definition")
	}
	return nil
}

func supportedStyle(p parameter) bool {
	if p.location == "query" {
		return p.style == "form" || (p.style == "deepObject" && p.explode)
	}
	return p.style == "simple"
}

func inputSchema(parameters []parameter) map[string]any {
	groups := map[string]any{}
	for _, p := range parameters {
		group := p.location
		if group == "header" {
			group = "headers"
		}
		if groups[group] == nil {
			groups[group] = newObject()
		}
		schema := object(groups[group])
		object(schema["properties"])[p.name] = normalizeSchema(p.schema)
		if p.required {
			appendRequired(schema, p.name)
		}
	}
	root := newObject()
	root["properties"] = groups
	for name, value := range groups {
		if lenRequired(object(value)) > 0 {
			appendRequired(root, name)
		}
	}
	return root
}

func newObject() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{}, "additionalProperties": false}
}
func appendRequired(schema map[string]any, name string) {
	values, _ := schema["required"].([]any)
	schema["required"] = append(values, name)
}
func lenRequired(schema map[string]any) int {
	values, _ := schema["required"].([]any)
	return len(values)
}

func addRequestBody(doc, op, schema map[string]any) error {
	value, exists := op["requestBody"]
	if !exists {
		return nil
	}
	body, err := resolve(doc, value)
	if err != nil {
		return err
	}
	content := object(body["content"])
	if len(content) != 1 || content["application/json"] == nil {
		return fmt.Errorf("only application/json requestBody is supported")
	}
	media := object(content["application/json"])
	if media["schema"] == nil {
		return fmt.Errorf("requestBody schema is required")
	}
	object(schema["properties"])["body"] = normalizeSchema(media["schema"])
	if boolean(body["required"]) {
		appendRequired(schema, "body")
	}
	return nil
}

// normalizeSchema 将 3.0 nullable 转为 JSON Schema，保留局部引用供可达图重新锚定。
// 例如 {type:string,nullable:true} → anyOf(string,null)；递归引用保留，不展开。
func normalizeSchema(value any) any {
	switch v := value.(type) {
	case map[string]any:
		out := map[string]any{}
		for key, item := range v {
			if key != "nullable" {
				out[key] = normalizeSchemaKeyword(key, item)
			}
		}
		convertExclusiveBound(out, "minimum", "exclusiveMinimum")
		convertExclusiveBound(out, "maximum", "exclusiveMaximum")
		if boolean(v["nullable"]) {
			return nullableSchema(out)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = normalizeSchema(item)
		}
		return out
	default:
		return value
	}
}

func convertExclusiveBound(schema map[string]any, bound, exclusive string) {
	flag, ok := schema[exclusive].(bool)
	if !ok {
		return
	}
	delete(schema, exclusive)
	if flag {
		schema[exclusive] = schema[bound]
		delete(schema, bound)
	}
}

func nullableSchema(schema map[string]any) any {
	return map[string]any{"anyOf": []any{schema, map[string]any{"type": "null"}}}
}

type rejectLoader struct{}

func (rejectLoader) Load(string) (any, error) {
	return nil, fmt.Errorf("external schema loading is disabled")
}

func compileSchema(schema map[string]any) (*jsonschema.Schema, error) {
	c := jsonschema.NewCompiler()
	c.UseLoader(rejectLoader{})
	const location = "https://mcp.invalid/input.json"
	if err := c.AddResource(location, schema); err != nil {
		return nil, err
	}
	return c.Compile(location)
}

func validateSecurity(doc, op map[string]any, auth string) error {
	value, exists := op["security"]
	if !exists {
		value = doc["security"]
	}
	if value == nil {
		return matchSecurity(auth, "none")
	}
	list, ok := value.([]any)
	if !ok {
		return fmt.Errorf("invalid security requirements")
	}
	if len(list) == 0 {
		return matchSecurity(auth, "none")
	}
	matched := false
	for _, requirement := range list {
		mode, err := securityMode(doc, requirement)
		if err != nil {
			return err
		}
		if matchSecurity(auth, mode) == nil {
			matched = true
		}
	}
	if !matched {
		return fmt.Errorf("configured authentication %q does not match operation security", auth)
	}
	return nil
}

func securityMode(doc map[string]any, requirement any) (string, error) {
	req := object(requirement)
	if req == nil || len(req) > 1 {
		return "", fmt.Errorf("unsupported AND security requirements")
	}
	if len(req) == 0 {
		return "none", nil
	}
	schemes := object(object(doc["components"])["securitySchemes"])
	for name := range req {
		scheme, err := resolve(doc, schemes[name])
		if err != nil {
			return "", err
		}
		return schemeMode(scheme)
	}
	return "", fmt.Errorf("unsupported security scheme")
}

func schemeMode(scheme map[string]any) (string, error) {
	switch str(scheme["type"]) {
	case "apiKey":
		// Cookie 凭据由可信连接的 Cookie 请求头注入，不作为模型可填写的参数。
		if str(scheme["in"]) == "cookie" && str(scheme["name"]) != "" {
			return "header", nil
		}
		if str(scheme["in"]) == "header" && str(scheme["name"]) != "" && !forbiddenCredentialHeader(str(scheme["name"])) {
			return "header", nil
		}
		if str(scheme["in"]) == "query" && str(scheme["name"]) != "" {
			return "query", nil
		}
	case "http":
		if strings.EqualFold(str(scheme["scheme"]), "bearer") {
			return "header", nil
		}
	case "oauth2":
		return "oauth", nil
	}
	return "", fmt.Errorf("unsupported security scheme")
}

func matchSecurity(auth, mode string) error {
	if auth == "" {
		auth = "none"
	}
	if auth != "none" && auth != "header" && auth != "query" && auth != "oauth" {
		return fmt.Errorf("unknown authentication mode %q", auth)
	}
	if mode == "none" {
		return nil
	}
	if auth != mode {
		return fmt.Errorf("configured authentication %q does not match %s security", auth, mode)
	}
	return nil
}

func authenticationHeader(doc map[string]any, name string) bool {
	return authenticationScheme(doc, "header", name, strings.EqualFold)
}

// authenticationQuery 识别已配置的凭据及 OpenAPI apiKey query 声明；参数名区分大小写。
func authenticationQuery(doc map[string]any, name string, query map[string]string) bool {
	if _, configured := query[name]; configured {
		return true
	}
	return authenticationScheme(doc, "query", name, func(left, right string) bool { return left == right })
}

func authenticationScheme(doc map[string]any, location, name string, sameName func(string, string) bool) bool {
	schemes := object(object(doc["components"])["securitySchemes"])
	for _, value := range schemes {
		scheme, err := resolve(doc, value)
		if err != nil {
			continue
		}
		if str(scheme["type"]) == "apiKey" && str(scheme["in"]) == location && sameName(str(scheme["name"]), name) {
			return true
		}
	}
	return false
}

func validatePathParameters(path string, parameters []parameter) error {
	for _, parameter := range parameters {
		if parameter.location != "path" {
			continue
		}
		token := "{" + parameter.name + "}"
		if !strings.Contains(path, token) {
			return fmt.Errorf("path parameter %q has no template", parameter.name)
		}
		path = strings.ReplaceAll(path, token, "")
	}
	if strings.ContainsAny(path, "{}") {
		return fmt.Errorf("path template has undefined parameters")
	}
	return nil
}

func forbiddenCredentialHeader(name string) bool {
	return forbiddenHeader(name) && !strings.EqualFold(name, "Authorization")
}

func forbiddenHeader(name string) bool {
	switch http.CanonicalHeaderKey(name) {
	case "Host", "Authorization", "Cookie", "Proxy-Authorization", "Proxy-Authenticate", "Connection", "Keep-Alive", "Transfer-Encoding", "Te", "Trailer", "Upgrade", "Content-Length":
		return true
	}
	return strings.HasPrefix(strings.ToLower(name), "proxy-")
}
