package automation

import (
	"encoding/json"
	"fmt"
	"strings"
)

type Values = map[string]any

// ValidateParameters 校验传入参数的类型与边界；未传字段留给 Prompt 保留占位符。
func ValidateParameters(graph Graph, values map[string]any) error {
	fields := ParameterFields(graph)
	for i := range fields {
		fields[i].Required = false
	}
	return ValidateValues(fields, values)
}

func ValidateValues(fields []Field, values Values) error {
	raw, err := json.Marshal(values)
	if err != nil || len(raw) > 64<<10 {
		return fmt.Errorf("structured values exceed 64 KiB or contain invalid JSON")
	}
	names := map[string]bool{}
	for _, field := range fields {
		names[field.Name] = true
		value, exists := values[field.Name]
		if !exists {
			if field.Required {
				return fmt.Errorf("required field %q is missing", field.Name)
			}
			continue
		}
		if !MatchesFieldType(field.Type, value) {
			return fmt.Errorf("field %q does not match declared type %s", field.Name, field.Type)
		}
	}
	for name := range values {
		if !names[name] {
			return fmt.Errorf("undeclared field %q", name)
		}
	}
	return nil
}

// MatchesFieldType 报告 JSON 值是否符合自动化字段类型。
func MatchesFieldType(fieldType string, value any) bool {
	switch fieldType {
	case "string":
		_, ok := value.(string)
		return ok
	case "number":
		switch value.(type) {
		case float64, json.Number, int, int64:
			return true
		}
	case "boolean":
		_, ok := value.(bool)
		return ok
	case "object":
		_, ok := value.(map[string]any)
		return ok
	case "string[]":
		return validStrings(value)
	case "file[]":
		return validFiles(value)
	}
	return false
}
func validStrings(value any) bool {
	if _, ok := value.([]string); ok {
		return true
	}
	items, ok := value.([]any)
	if !ok {
		return false
	}
	for _, item := range items {
		if _, ok := item.(string); !ok {
			return false
		}
	}
	return true
}
func ParameterFields(graph Graph) []Field {
	fields := []Field{}
	byName := map[string]int{}
	for _, node := range graph.WorkNodes {
		for _, field := range node.Inputs {
			source := field.Source
			if source == "" {
				source = "task:" + field.Name
			}
			parts := strings.Split(source, ":")
			if len(parts) != 2 || parts[0] != "task" {
				continue
			}
			field.Name = parts[1]
			field.Source = ""
			if i, ok := byName[field.Name]; ok {
				fields[i].Required = fields[i].Required || field.Required
			} else {
				byName[field.Name] = len(fields)
				fields = append(fields, field)
			}
		}
	}
	return fields
}

// StateBindingDetails 返回已声明状态绑定的来源和目标字段。
func StateBindingDetails(def Definition) (string, string, Field, Field, bool) {
	if def.State == nil {
		return "", "", Field{}, Field{}, false
	}
	parts := strings.Split(def.State.From, ":")
	if len(parts) != 3 || parts[0] != "worknode" {
		return "", "", Field{}, Field{}, false
	}
	output := stateOutputField(def.Graph, parts[1], parts[2])
	input := namedField(ParameterFields(def.Graph), def.State.Input)
	return parts[1], parts[2], output, input, output.Name != "" && input.Name != ""
}

func stateOutputField(graph Graph, nodeID, outputName string) Field {
	for _, node := range graph.WorkNodes {
		if node.ID == nodeID {
			return namedField(node.Outputs, outputName)
		}
	}
	return Field{}
}

func namedField(fields []Field, name string) Field {
	for _, field := range fields {
		if field.Name == name {
			return field
		}
	}
	return Field{}
}

// ValidateStateBinding 检查跨 Run 状态只连接同类型的已声明输出和可选任务参数。
func ValidateStateBinding(def Definition) error {
	if def.State == nil {
		return nil
	}
	_, _, output, input, ok := StateBindingDetails(def)
	if !ok {
		return fmt.Errorf("state binding must reference a declared output and task parameter")
	}
	if input.Required || input.Type != output.Type {
		return fmt.Errorf("state input must be optional and match the output type")
	}
	return nil
}

func ResolveInputs(node Node, parameters map[string]any, completed map[string]map[string]any) (map[string]any, error) {
	values := map[string]any{}
	fields := make([]Field, 0, len(node.Inputs))
	for _, field := range node.Inputs {
		source := field.Source
		if source == "" {
			source = "task:" + field.Name
		}
		parts := strings.Split(source, ":")
		var value any
		var ok bool
		if len(parts) == 2 && parts[0] == "task" {
			value, ok = parameters[parts[1]]
			field.Required = false
		} else if len(parts) == 3 && parts[0] == "worknode" {
			value, ok = completed[parts[1]][parts[2]]
		} else {
			return nil, fmt.Errorf("invalid input binding for %q", field.Name)
		}
		if ok {
			values[field.Name] = value
		}
		fields = append(fields, field)
	}
	if err := ValidateValues(fields, values); err != nil {
		return nil, err
	}
	// No mutable aliases to another node's input or upstream outputs.
	raw, _ := json.Marshal(values)
	var isolated map[string]any
	_ = json.Unmarshal(raw, &isolated)
	return isolated, nil
}
