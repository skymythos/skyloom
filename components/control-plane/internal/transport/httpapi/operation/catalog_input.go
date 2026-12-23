package operation

import (
	"bytes"
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
)

func prepareQuery(operation compiledOperation, query map[string]any) (url.Values, error) {
	parameters := map[string]Parameter{}
	for _, parameter := range operation.definition.Parameters {
		parameters[parameter.Name] = parameter
	}
	values := url.Values{}
	for name, value := range query {
		parameter, exists := parameters[name]
		if !exists {
			return nil, ErrInvalidOperation
		}
		if schema := operation.parameters[name]; schema != nil && schema.Validate(value) != nil {
			return nil, ErrInvalidOperation
		}
		if err := encodeQuery(values, parameter, value); err != nil {
			return nil, err
		}
	}
	for name, parameter := range parameters {
		if _, present := query[name]; parameter.Required && !present {
			return nil, ErrInvalidOperation
		}
	}
	return values, nil
}

func prepareBody(operation compiledOperation, body json.RawMessage) ([]byte, error) {
	// 模型工具常为无正文操作补空对象；只有未声明正文的合同可规范化为空请求。
	if operation.request == nil && !operation.definition.RequestRequired && bytes.Equal(bytes.TrimSpace(body), []byte("{}")) {
		return nil, nil
	}
	if len(body) == 0 || bytes.Equal(bytes.TrimSpace(body), []byte("null")) {
		if operation.definition.RequestRequired {
			return nil, ErrInvalidOperation
		}
		return nil, nil
	}
	var value any
	if json.Unmarshal(body, &value) != nil || operation.request == nil || operation.request.Validate(value) != nil {
		return nil, ErrInvalidOperation
	}
	return json.Marshal(value)
}

func encodeQuery(values url.Values, parameter Parameter, value any) error {
	if items, ok := value.([]any); ok {
		return encodeQueryArray(values, parameter, items)
	}
	scalar, err := queryScalar(value)
	if err != nil {
		return err
	}
	values.Set(parameter.Name, scalar)
	return nil
}
func encodeQueryArray(values url.Values, parameter Parameter, items []any) error {
	result := make([]string, 0, len(items))
	for _, item := range items {
		scalar, err := queryScalar(item)
		if err != nil {
			return err
		}
		result = append(result, scalar)
	}
	if parameter.Explode != nil && !*parameter.Explode {
		values.Set(parameter.Name, strings.Join(result, ","))
		return nil
	}
	for _, item := range result {
		values.Add(parameter.Name, item)
	}
	return nil
}
func queryScalar(value any) (string, error) {
	switch typed := value.(type) {
	case string:
		return typed, nil
	case bool:
		return strconv.FormatBool(typed), nil
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64), nil
	case int:
		return strconv.Itoa(typed), nil
	case json.Number:
		return typed.String(), nil
	default:
		return "", ErrInvalidOperation
	}
}
