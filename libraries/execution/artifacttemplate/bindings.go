package artifacttemplate

import (
	"encoding/json"
	"sort"
	"strings"

	binding "github.com/SkyMythos-ai/fusion-harness/contracts/valuebinding/v1"
)

// BindingReferencesJSON 返回旧模板引用及显式 envRef，literal 内容始终作为原始数据。
func BindingReferencesJSON(source json.RawMessage) ([]string, error) {
	refs := map[string]bool{}
	_, err := walkBindings(source, func(s string) (string, error) { _, e := parse(s, true, nil, map[string]bool{}, refs); return s, e }, func(v binding.Value) (string, error) {
		if v.Kind == "envRef" {
			refs["env."+v.Key] = true
		}
		return "", nil
	})
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(refs))
	for k := range refs {
		out = append(out, k)
	}
	sort.Strings(out)
	return out, nil
}

// JSONWithBindings 只在显式 envRef 中读取环境值，保留所有 literal 字面内容。
func JSONWithBindings(source, context json.RawMessage, values map[string]string) (json.RawMessage, error) {
	var data any
	if decode(context, &data) != nil {
		return nil, ErrContext
	}
	return walkBindings(source, func(s string) (string, error) {
		tmpl, e := parse(s, true, nil, map[string]bool{}, nil)
		if e != nil {
			return "", e
		}
		return boundedRender(tmpl, data)
	}, func(v binding.Value) (string, error) {
		if v.Kind == "literal" {
			return *v.Value, nil
		}
		return values[v.Key], nil
	})
}

type bindingWalker struct {
	render  func(string) (string, error)
	resolve func(binding.Value) (string, error)
}

func walkBindings(source json.RawMessage, render func(string) (string, error), resolve func(binding.Value) (string, error)) (json.RawMessage, error) {
	var decoded any
	if decode(source, &decoded) != nil {
		return nil, ErrTemplate
	}
	walker := bindingWalker{render: render, resolve: resolve}
	result, err := walker.visit(decoded)
	if err != nil {
		return nil, err
	}
	return json.Marshal(result)
}
func (w bindingWalker) visit(value any) (any, error) {
	switch item := value.(type) {
	case string:
		return w.render(item)
	case []any:
		for i, child := range item {
			result, err := w.visit(child)
			if err != nil {
				return nil, err
			}
			item[i] = result
		}
	case map[string]any:
		return w.object(item)
	}
	return value, nil
}
func (w bindingWalker) object(item map[string]any) (any, error) {
	if explicitBinding(item) {
		return w.bound(item)
	}
	for key, child := range item {
		if strings.Contains(key, "{{") {
			return nil, ErrTemplate
		}
		result, err := w.visit(child)
		if err != nil {
			return nil, err
		}
		item[key] = result
	}
	return item, nil
}
func explicitBinding(item map[string]any) bool {
	kind, ok := item["kind"].(string)
	return ok && (kind == "literal" || kind == "envRef")
}
func (w bindingWalker) bound(item map[string]any) (string, error) {
	for key := range item {
		switch key {
		case "kind", "value", "key", "secret":
		default:
			return "", ErrTemplate
		}
	}
	raw, _ := json.Marshal(item)
	var value binding.Value
	if json.Unmarshal(raw, &value) != nil || value.Validate(false) != nil {
		return "", ErrTemplate
	}
	return w.resolve(value)
}
