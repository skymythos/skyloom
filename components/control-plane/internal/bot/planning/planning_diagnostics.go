package flowplanner

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	jsonschema "github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"
)

// planningJSONFailure 只返回解析位置与固定原因，不引用模型响应中的字符或片段。
// 例如带围栏的 JSON 返回 json_syntax/Markdown，截断 JSON 返回 incomplete/byte offset。
func planningJSONFailure(text string, err error) error {
	reason := "invalid JSON syntax"
	if strings.HasPrefix(strings.TrimSpace(text), "```") {
		reason = "unsupported or incomplete Markdown code fence; expected a single JSON block"
	} else if err.Error() == "unexpected end of JSON input" {
		reason = "incomplete JSON document"
	}
	var syntax *json.SyntaxError
	if errors.As(err, &syntax) {
		return fmt.Errorf("%w: [json_syntax] %s at byte %d", ErrInvalidProposal, reason, syntax.Offset)
	}
	return fmt.Errorf("%w: [json_syntax] %s", ErrInvalidProposal, reason)
}

// planningSchemaFailure 将校验树投影为有界诊断。保留路径、规则和数量，不调用
// ValidationError.Error()，因为其 enum/const/额外字段错误可能包含模型正文或凭据。
func planningSchemaFailure(schema *jsonschema.Schema, err error) error {
	var validation *jsonschema.ValidationError
	if !errors.As(err, &validation) {
		return fmt.Errorf("%w: [schema_validation] output contract validation failed", ErrInvalidProposal)
	}
	var details []string
	var visit func(*jsonschema.ValidationError)
	visit = func(current *jsonschema.ValidationError) {
		if len(details) >= 4 {
			return
		}
		if len(current.Causes) > 0 {
			for _, cause := range current.Causes {
				visit(cause)
			}
			return
		}
		details = append(details, planningSchemaPath(schema, current.InstanceLocation)+": "+planningSchemaReason(current.ErrorKind))
	}
	visit(validation)
	return fmt.Errorf("%w: [schema_validation] %s", ErrInvalidProposal, strings.Join(details, "; "))
}

func planningSchemaReason(reason jsonschema.ErrorKind) string {
	switch value := reason.(type) {
	case *kind.Type:
		return fmt.Sprintf("type: expected %s, got %s", strings.Join(value.Want, " or "), value.Got)
	case *kind.Required:
		// Missing 来自平台定义的 Schema.required，不来自响应中的任意键名。
		return "required: missing " + strings.Join(value.Missing, ", ")
	case *kind.AdditionalProperties:
		return fmt.Sprintf("additionalProperties: %d unexpected field(s)", len(value.Properties))
	case *kind.MinLength:
		return fmt.Sprintf("minLength: got %d characters, minimum %d", value.Got, value.Want)
	case *kind.MaxLength:
		return fmt.Sprintf("maxLength: got %d characters, limit %d", value.Got, value.Want)
	case *kind.MaxItems:
		return fmt.Sprintf("maxItems: got %d items, limit %d", value.Got, value.Want)
	case *kind.Enum:
		return "enum: value is not an allowed option"
	case *kind.Const:
		return "const: value does not match the required constant"
	case *kind.Minimum:
		return "minimum: value is below the allowed minimum"
	case *kind.Maximum:
		return "maximum: value exceeds the allowed maximum"
	default:
		return "output does not satisfy the schema constraint"
	}
}

// 路径只接受 Schema 中声明的字段和数组索引；未知键可能含敏感数据，统一遮蔽。
func planningSchemaPath(schema *jsonschema.Schema, location []string) string {
	path := ""
	for _, part := range location {
		if child := planningSchemaProperty(schema, part); child != nil {
			schema = child
		} else if index, err := strconv.Atoi(part); err == nil && index >= 0 && schema.Items2020 != nil {
			schema = schema.Items2020
		} else {
			return path + "/<unknown>"
		}
		path += "/" + strings.ReplaceAll(strings.ReplaceAll(part, "~", "~0"), "/", "~1")
	}
	if path == "" {
		return "/"
	}
	return path
}

func planningSchemaProperty(schema *jsonschema.Schema, name string) *jsonschema.Schema {
	if property := schema.Properties[name]; property != nil {
		return property
	}
	for _, option := range schema.AnyOf {
		if property := planningSchemaProperty(option, name); property != nil {
			return property
		}
	}
	return nil
}
