package openapi

import "strconv"

// schemaGraph 每个工具只拥有可达定义，防止工具白名单之外的说明随完整文档泄露。
// 先注册引用名再遍历目标，使 Pet → Pet 保持引用边而不会递归展开或复制整份文档。
type schemaGraph struct {
	document    map[string]any
	names       map[string]string
	definitions map[string]any
}

func reachableSchema(document, input map[string]any) (map[string]any, error) {
	graph := schemaGraph{document: document, names: map[string]string{}, definitions: map[string]any{}}
	value, err := graph.rewrite(input)
	if err != nil {
		return nil, err
	}
	root := object(value)
	if len(graph.definitions) > 0 {
		root["$defs"] = graph.definitions
	}
	return root, nil
}

func (g *schemaGraph) rewrite(value any) (any, error) {
	switch v := value.(type) {
	case map[string]any:
		return g.rewriteObject(v)
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			mapped, err := g.rewrite(item)
			if err != nil {
				return nil, err
			}
			out[i] = mapped
		}
		return out, nil
	default:
		return value, nil
	}
}

func (g *schemaGraph) rewriteObject(value map[string]any) (map[string]any, error) {
	out := map[string]any{}
	for _, key := range sortedKeys(value) {
		item := value[key]
		if key == "$defs" || key == "definitions" {
			continue
		}
		if key == "$ref" {
			ref, err := g.reference(str(item))
			if err != nil {
				return nil, err
			}
			out[key] = ref
			continue
		}
		mapped, err := g.rewriteKeyword(key, item)
		if err != nil {
			return nil, err
		}
		out[key] = mapped
	}
	return out, nil
}

func (g *schemaGraph) rewriteKeyword(key string, value any) (any, error) {
	switch key {
	case "properties", "patternProperties", "dependentSchemas":
		out := map[string]any{}
		for _, name := range sortedKeys(object(value)) {
			mapped, err := g.rewrite(object(value)[name])
			if err != nil {
				return nil, err
			}
			out[name] = mapped
		}
		return out, nil
	case "items", "prefixItems", "allOf", "anyOf", "oneOf", "not", "contains", "additionalProperties", "unevaluatedProperties", "unevaluatedItems", "propertyNames", "if", "then", "else", "contentSchema":
		return g.rewrite(value)
	default:
		return value, nil
	}
}

func (g *schemaGraph) reference(ref string) (string, error) {
	if name, exists := g.names[ref]; exists {
		return "#/$defs/" + name, nil
	}
	value, err := lookup(g.document, ref)
	if err != nil {
		return "", err
	}
	name := "schema" + strconv.Itoa(len(g.names))
	g.names[ref] = name
	mapped, err := g.rewrite(normalizeSchema(value))
	if err != nil {
		return "", err
	}
	g.definitions[name] = mapped
	return "#/$defs/" + name, nil
}
