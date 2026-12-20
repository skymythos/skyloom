package codemode

import (
	"bytes"
	"encoding/json"
)

func redactResult(result Result, redact func(string) string) (Result, error) {
	if redact == nil {
		return result, nil
	}
	var err error
	result.Value, err = redactJSON(result.Value, redact)
	if err != nil {
		return Result{}, err
	}
	for index := range result.Calls {
		call := &result.Calls[index]
		call.Arguments, err = redactJSON(call.Arguments, redact)
		if err != nil {
			return Result{}, err
		}
		call.Result, err = redactJSON(call.Result, redact)
		if err != nil {
			return Result{}, err
		}
	}
	return result, nil
}

func redactJSON(raw json.RawMessage, redact func(string) string) (json.RawMessage, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var value any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	return json.Marshal(redactValue(value, redact))
}

func redactValue(value any, redact func(string) string) any {
	switch typed := value.(type) {
	case string:
		return redact(typed)
	case []any:
		for index, child := range typed {
			typed[index] = redactValue(child, redact)
		}
	case map[string]any:
		out := make(map[string]any, len(typed))
		for key, child := range typed {
			out[redact(key)] = redactValue(child, redact)
		}
		return out
	}
	return value
}
