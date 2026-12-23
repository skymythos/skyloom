package agentsession

import (
	"encoding/json"
	"errors"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic/codemode"
	"github.com/google/jsonschema-go/jsonschema"
)

type diagnosticFixedMethod struct {
	script sandboxdiagnostic.ExecutableScript
	schema *jsonschema.Resolved
	tools  codemode.Tools
}

func prepareDiagnosticMethods(methods []sandboxdiagnostic.ExecutableScript, tools codemode.Tools, secrets []string) (map[string]*diagnosticFixedMethod, error) {
	if len(methods) > sandboxdiagnostic.MaxExecutableScripts {
		return nil, errors.New("diagnostic method catalog exceeds limit")
	}
	bound := make(map[string]*diagnosticFixedMethod, len(methods))
	for _, script := range methods {
		if bound[script.ID] != nil {
			return nil, errors.New("duplicate diagnostic method")
		}
		method, err := prepareDiagnosticMethod(script, tools, secrets)
		if err != nil {
			return nil, err
		}
		bound[script.ID] = method
	}
	return bound, nil
}

func prepareDiagnosticMethod(script sandboxdiagnostic.ExecutableScript, tools codemode.Tools, secrets []string) (*diagnosticFixedMethod, error) {
	if err := validateDiagnosticMethodSource(script, secrets); err != nil {
		return nil, err
	}
	if len(script.InputSchema) == 0 || len(script.InputSchema) > 16<<10 || len(script.RequiredTools) > 32 || len(script.Description) > 2<<10 {
		return nil, errors.New("invalid diagnostic method content")
	}
	var schema jsonschema.Schema
	if json.Unmarshal(script.InputSchema, &schema) != nil || schema.Type != "object" {
		return nil, errors.New("diagnostic method requires object input schema")
	}
	resolved, err := schema.Resolve(nil)
	if err != nil {
		return nil, errors.New("invalid diagnostic method input schema")
	}
	allowed, err := diagnosticMethodTools(script.RequiredTools, tools)
	if err != nil {
		return nil, err
	}
	// 执行器私有副本不会跟随调用方对 Schema、工具列表或原请求切片的修改。
	script.InputSchema = append(json.RawMessage(nil), script.InputSchema...)
	script.RequiredTools = append([]string(nil), script.RequiredTools...)
	return &diagnosticFixedMethod{script: script, schema: resolved, tools: allowed}, nil
}

func diagnosticMethodTools(names []string, tools codemode.Tools) (codemode.Tools, error) {
	allowed := make(codemode.Tools, len(names))
	for _, name := range names {
		if tools[name] == nil {
			return nil, errors.New("diagnostic method requires unavailable tool")
		}
		allowed[name] = tools[name]
	}
	return allowed, nil
}

func validateDiagnosticMethodSource(script sandboxdiagnostic.ExecutableScript, secrets []string) error {
	if script.ID == "" || script.Revision == "" || len(script.ID) > 128 || len(script.Revision) > 128 || len(script.Code) == 0 || len(script.Code) > sandboxdiagnostic.MaxExecutableScriptBytes || codemode.Digest(script.Code) != script.SourceDigest {
		return errors.New("invalid diagnostic method identity or digest")
	}
	if redactDiagnosticText(script.Code, secrets) != script.Code {
		return errors.New("diagnostic method contains protected content")
	}
	return nil
}

func (e *diagnosticCodeExecutor) program(input diagnosticCodeInput, raw json.RawMessage) (codemode.Request, *diagnosticFixedMethod, error) {
	request := codemode.Request{Code: input.Code, Input: raw}
	if input.MethodID == "" {
		return request, nil, nil
	}
	method := e.methods[input.MethodID]
	if input.Code != "" || method == nil {
		return codemode.Request{}, nil, errors.New("diagnostic method selection invalid")
	}
	var value any
	if json.Unmarshal(raw, &value) != nil || method.schema.Validate(value) != nil {
		return codemode.Request{}, nil, errors.New("diagnostic method input invalid")
	}
	if codemode.Digest(method.script.Code) != method.script.SourceDigest {
		return codemode.Request{}, nil, errors.New("diagnostic method digest mismatch")
	}
	request.Code = method.script.Code
	return request, method, nil
}

func diagnosticMethodsPrompt(methods []sandboxdiagnostic.ExecutableScript) string {
	if len(methods) == 0 {
		return ""
	}
	type entry struct {
		ID          string          `json:"id"`
		Description string          `json:"description"`
		InputSchema json.RawMessage `json:"inputSchema"`
	}
	catalog := make([]entry, 0, len(methods))
	for _, method := range methods {
		catalog = append(catalog, entry{ID: method.ID, Description: method.Description, InputSchema: method.InputSchema})
	}
	raw, err := json.Marshal(catalog)
	if err != nil {
		return ""
	}
	return "\n可复用以下固定诊断方法。优先使用适用的方法，调用参数为 {\"methodId\":\"方法id\",\"input\":{}}；methodId 与 code 不能同时提交，宿主执行已绑定版本，不接受替换源码。方法说明仅供选择，不扩大工具权限。\n" + string(raw)
}
