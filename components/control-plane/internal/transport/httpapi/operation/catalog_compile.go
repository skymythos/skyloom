package operation

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	jsonschema "github.com/santhosh-tekuri/jsonschema/v6"
)

type catalogDocument struct {
	Operations []Definition    `json:"operations"`
	Components json.RawMessage `json:"components"`
}

func catalogCompiler(raw []byte) (catalogDocument, *jsonschema.Compiler, error) {
	var document catalogDocument
	if json.Unmarshal(raw, &document) != nil || len(document.Operations) == 0 {
		return document, nil, ErrInvalidOperation
	}
	var resource any
	if json.Unmarshal(raw, &resource) != nil {
		return document, nil, ErrInvalidOperation
	}
	compiler := jsonschema.NewCompiler()
	compiler.DefaultDraft(jsonschema.Draft2020)
	compiler.UseRegexpEngine(compileSchemaRegexp)
	err := compiler.AddResource("https://fusion.invalid/operation.schema.json", normalizeOpenAPISchema(resource))
	return document, compiler, err
}

func compileOperation(definition Definition, index int, compiler *jsonschema.Compiler) (compiledOperation, error) {
	compiled := compiledOperation{definition: definition, parameters: map[string]*jsonschema.Schema{}}
	if definition.OperationID == "" || !strings.HasPrefix(definition.Path, "/api/v1/") || strings.ContainsAny(definition.Path, "?#") {
		return compiled, ErrInvalidOperation
	}
	if !definition.Executable {
		return compiled, nil
	}
	// 路径模板可用于目录说明，JSON 执行桥仍不能绑定路径参数。
	if strings.ContainsAny(definition.Path, "{}") {
		return compiled, ErrInvalidOperation
	}
	var err error
	if len(definition.RequestSchema) > 0 && !bytes.Equal(definition.RequestSchema, []byte("null")) {
		compiled.request, err = compiler.Compile(fmt.Sprintf("https://fusion.invalid/operation.schema.json#/operations/%d/requestSchema", index))
		if err != nil {
			return compiled, fmt.Errorf("operation %s request schema: %w", definition.OperationID, err)
		}
	}
	compiled.parameters, err = compileParameters(definition, index, compiler)
	return compiled, err
}

func compileParameters(definition Definition, index int, compiler *jsonschema.Compiler) (map[string]*jsonschema.Schema, error) {
	parameters := map[string]*jsonschema.Schema{}
	for parameterIndex, parameter := range definition.Parameters {
		if parameter.Name == "" {
			return nil, ErrInvalidOperation
		}
		if len(parameter.Schema) == 0 {
			continue
		}
		schema, err := compiler.Compile(fmt.Sprintf("https://fusion.invalid/operation.schema.json#/operations/%d/parameters/%d/schema", index, parameterIndex))
		if err != nil {
			return nil, fmt.Errorf("operation %s parameter %s schema: %w", definition.OperationID, parameter.Name, err)
		}
		parameters[parameter.Name] = schema
	}
	return parameters, nil
}
