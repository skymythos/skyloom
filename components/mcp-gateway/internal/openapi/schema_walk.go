package openapi

// normalizeSchemaKeyword 只进入 Schema Object，properties 的键和 example 等数据保留原义。
// 例如 properties.nullable 是业务属性名，不能当成 OpenAPI 3.0 的 nullable 关键字删除。
func normalizeSchemaKeyword(key string, value any) any {
	switch key {
	case "properties", "patternProperties", "dependentSchemas", "$defs", "definitions":
		out := map[string]any{}
		for name, schema := range object(value) {
			out[name] = normalizeSchema(schema)
		}
		return out
	case "items", "prefixItems", "allOf", "anyOf", "oneOf", "not", "contains", "additionalProperties", "unevaluatedProperties", "unevaluatedItems", "propertyNames", "if", "then", "else", "contentSchema":
		return normalizeSchema(value)
	default:
		return value
	}
}

// checkReferenceChild 区分字段名、命名对象容器与任意 JSON 数据。
// default/enum/const/example/value 中的 $ref 是数据，不参与文档引用解析。
func checkReferenceChild(key string, value any, doc map[string]any) error {
	switch key {
	case "default", "enum", "const", "example", "value":
		return nil
	case "examples":
		if _, ok := value.([]any); ok {
			return nil
		}
		return checkNamedReferences(value, doc)
	case "paths", "webhooks", "schemas", "properties", "patternProperties", "dependentSchemas", "$defs", "definitions", "responses", "content", "headers", "links", "callbacks", "securitySchemes", "requestBodies", "encoding", "parameters":
		return checkNamedReferences(value, doc)
	default:
		return checkReferences(value, doc)
	}
}

func checkNamedReferences(value any, doc map[string]any) error {
	named, ok := value.(map[string]any)
	if !ok {
		return checkReferences(value, doc)
	}
	for _, item := range named {
		if err := checkReferences(item, doc); err != nil {
			return err
		}
	}
	return nil
}
