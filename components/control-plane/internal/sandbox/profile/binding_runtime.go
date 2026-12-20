package environmentconfig

import (
	"context"
	"encoding/json"
	"maps"
	"sort"
	"strings"

	artifacttemplate "github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifacttemplate"
)

func bindingPlatformKeys(content json.RawMessage, existing []string) []string {
	refs, err := artifacttemplate.BindingReferencesJSON(content)
	if err != nil {
		return existing
	}
	seen := map[string]bool{}
	out := append([]string(nil), existing...)
	for _, key := range existing {
		seen[key] = true
	}
	for _, ref := range refs {
		key, ok := strings.CutPrefix(ref, "env.")
		if !ok || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, key)
	}
	sort.Strings(out)
	return out
}

// compileParameterBindings 将已解析的结构化参数投影为原有 Gateway Source 字符串字段。
func compileParameterBindings(content json.RawMessage) (json.RawMessage, error) {
	var document map[string]any
	if json.Unmarshal(content, &document) != nil {
		return nil, ErrInvalid
	}
	servers, ok := document["mcpServers"].(map[string]any)
	if !ok {
		return content, nil
	}
	for _, raw := range servers {
		server, ok := raw.(map[string]any)
		if !ok {
			return nil, ErrInvalid
		}
		if err := compileServerParameterBindings(server); err != nil {
			return nil, err
		}
	}
	return json.Marshal(document)
}
func compileServerParameterBindings(server map[string]any) error {
	rawBindings, present := server["parameterBindings"]
	if !present {
		return nil
	}
	bindings, ok := rawBindings.(map[string]any)
	if !ok {
		return ErrInvalid
	}
	for key, raw := range bindings {
		if err := mergeParameterField(server, key, raw); err != nil {
			return err
		}
	}
	delete(server, "parameterBindings")
	return nil
}
func mergeParameterField(server map[string]any, key string, raw any) error {
	if key == "args" {
		if _, exists := server[key]; exists {
			return ErrInvalid
		}
		server[key] = raw
		return nil
	}
	switch key {
	case "headers", "query", "env":
	default:
		return ErrInvalid
	}
	incoming, ok := raw.(map[string]any)
	if !ok {
		return ErrInvalid
	}
	old, ok := server[key].(map[string]any)
	if !ok {
		old = map[string]any{}
	}
	for name, value := range incoming {
		if _, exists := old[name]; exists {
			return ErrInvalid
		}
		old[name] = value
	}
	if len(old) > 0 {
		server[key] = old
	}
	return nil
}

func (s *Service) snapshotValues(ctx context.Context, frozen []SecretValue) (map[string]string, error) {
	values := map[string]string{}
	variables := []SecretValue{}
	for _, row := range frozen {
		if row.ArtifactKind == "" || row.ArtifactKind == variableKind {
			variables = append(variables, row)
			continue
		}
		plain, err := s.unwrapValue(ctx, row)
		if err != nil {
			return nil, err
		}
		values["artifact."+row.Key] = string(plain)
	}
	decoded, records, err := s.decodeVariables(ctx, variables)
	if err != nil {
		return nil, err
	}
	keys := make([]string, 0, len(decoded))
	for key := range decoded {
		keys = append(keys, key)
	}
	resolved, _, _, err := resolvedVariableRows(keys, decoded, records)
	if err != nil {
		return nil, err
	}
	maps.Copy(values, resolved)
	return values, nil
}
