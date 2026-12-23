package mcpgateway

import (
	"errors"
	"maps"
	"sort"

	binding "github.com/SkyMythos-ai/fusion-harness/contracts/valuebinding/v1"
)

// ErrUnresolvedBinding 表示预览没有环境值，不能把未解析声明发送到上游。
var ErrUnresolvedBinding = errors.New("MCP environment binding is unresolved")

// RenderParameterBindings 把显式参数转换为传统运行时字符串；literal 从不展开模板。
func (s Source) RenderParameterBindings(resolve func(string) (string, error)) (Source, error) {
	if s.ParameterBindings == nil {
		return s, nil
	}
	var err error
	s.Headers, err = mergeParameterValues(s.Headers, s.ParameterBindings.Headers, resolve)
	if err != nil {
		return Source{}, err
	}
	s.Query, err = mergeParameterValues(s.Query, s.ParameterBindings.Query, resolve)
	if err != nil {
		return Source{}, err
	}
	s.Env, err = mergeParameterValues(s.Env, s.ParameterBindings.Env, resolve)
	if err != nil {
		return Source{}, err
	}
	s.Args, err = renderParameterArguments(s.Args, s.ParameterBindings.Args, resolve)
	if err != nil {
		return Source{}, err
	}
	s.ParameterBindings = nil
	return s, nil
}
func renderParameterValue(value binding.Value, resolve func(string) (string, error)) (string, error) {
	if err := value.Validate(false); err != nil {
		return "", err
	}
	if value.Kind == "literal" {
		return *value.Value, nil
	}
	if resolve == nil {
		return "", ErrUnresolvedBinding
	}
	return resolve(value.Key)
}
func mergeParameterValues(old map[string]string, typed map[string]binding.Value, resolve func(string) (string, error)) (map[string]string, error) {
	if len(typed) == 0 {
		return old, nil
	}
	out := map[string]string{}
	maps.Copy(out, old)
	for key, value := range typed {
		if _, exists := out[key]; exists {
			return nil, binding.ErrInvalid
		}
		resolved, err := renderParameterValue(value, resolve)
		if err != nil {
			return nil, err
		}
		out[key] = resolved
	}
	return out, nil
}
func renderParameterArguments(old []string, typed []binding.Value, resolve func(string) (string, error)) ([]string, error) {
	if len(typed) == 0 {
		return old, nil
	}
	if len(old) > 0 {
		return nil, binding.ErrInvalid
	}
	out := make([]string, 0, len(typed))
	for _, value := range typed {
		resolved, err := renderParameterValue(value, resolve)
		if err != nil {
			return nil, err
		}
		out = append(out, resolved)
	}
	return out, nil
}

// EnvironmentKeys 返回静态定义声明的全部本地变量键，不包含解析后的值。
func (s Source) EnvironmentKeys() []string {
	keys := map[string]bool{}
	for key := range s.Env {
		keys[key] = true
	}
	if s.ParameterBindings != nil {
		for key := range s.ParameterBindings.Env {
			keys[key] = true
		}
	}
	out := make([]string, 0, len(keys))
	for key := range keys {
		out = append(out, key)
	}
	sort.Strings(out)
	return out
}

// StaticArguments 返回已校验来源的固定 argv；动态值只能经本地环境变量注入。
func (s Source) StaticArguments() []string {
	if s.ParameterBindings == nil || len(s.ParameterBindings.Args) == 0 {
		return append([]string(nil), s.Args...)
	}
	out := make([]string, 0, len(s.ParameterBindings.Args))
	for _, value := range s.ParameterBindings.Args {
		if value.Value != nil {
			out = append(out, *value.Value)
		}
	}
	return out
}
