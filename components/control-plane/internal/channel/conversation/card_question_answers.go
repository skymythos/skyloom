package conversation

import (
	"encoding/json"
	"strconv"
	"strings"

	questions "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
)

// NormalizeQuestionAnswers 依据持久 schema 转换表单字符串，然后使用平台合同完整校验。
// 例如整数输入 "3" 转成 JSON 数字 3；未知字段、非数字和越界值均拒绝，不能凭客户端声明类型。
func NormalizeQuestionAnswers(schema, raw json.RawMessage) (json.RawMessage, error) {
	if questions.ValidateSchema(schema) != nil {
		return nil, ErrInvalid
	}
	var doc struct {
		Properties map[string]struct {
			Type string `json:"type"`
		} `json:"properties"`
		Required []string `json:"required"`
	}
	var values map[string]any
	if json.Unmarshal(schema, &doc) != nil || json.Unmarshal(raw, &values) != nil || values == nil {
		return nil, ErrInvalid
	}
	required := map[string]bool{}
	for _, key := range doc.Required {
		required[key] = true
	}
	for key, value := range values {
		property, ok := doc.Properties[key]
		if !ok {
			return nil, ErrInvalid
		}
		if text, ok := value.(string); ok {
			if text == "" && !required[key] {
				delete(values, key)
				continue
			}
			switch property.Type {
			case "integer", "number":
				n, err := strconv.ParseFloat(strings.TrimSpace(text), 64)
				if err != nil {
					return nil, ErrInvalid
				}
				values[key] = n
			case "boolean":
				if text != "true" && text != "false" {
					return nil, ErrInvalid
				}
				values[key] = text == "true"
			case "array":
				var list []string
				if json.Unmarshal([]byte(text), &list) != nil {
					return nil, ErrInvalid
				}
				values[key] = list
			}
		}
	}
	encoded, err := json.Marshal(values)
	if err != nil || questions.ValidateAnswers(schema, encoded) != nil {
		return nil, ErrInvalid
	}
	return encoded, nil
}
