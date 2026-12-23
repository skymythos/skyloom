package automationstep

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

type Spec struct {
	AgentID         string             `json:"agentId"`
	Version         uint64             `json:"version"`
	ExecutionDigest string             `json:"executionDigest"`
	Inputs          []automation.Field `json:"inputs,omitempty"`
	Outputs         []automation.Field `json:"outputs,omitempty"`
	Parameters      automation.Values  `json:"parameters,omitempty"`
	UserMessage     string             `json:"userMessage,omitempty"`
	Timeout         time.Duration               `json:"timeout"`
	Retries         int                         `json:"retries,omitempty"`
	Memory          []automation.FlowMemoryEntry `json:"memory,omitempty"`
}

var automationInput = regexp.MustCompile(`\{\{\{\s*input\.([^{}\s]+)\s*\}\}\}`)

func (step *Spec) Render(nodeID string, prompt *string, completed map[string]automation.Values) error {
	values, err := automation.ResolveInputs(automation.Node{Inputs: step.Inputs}, step.Parameters, completed)
	if err == nil {
		err = automation.ValidateValues(step.Inputs, values)
	}
	if err != nil {
		return fmt.Errorf("node %q inputs: %w", nodeID, err)
	}
	if err = step.replaceInputs(nodeID, prompt, values); err != nil {
		return err
	}
	if step.UserMessage != "" {
		*prompt += "\n" + step.UserMessage
	}
	if memPrompt, err := FlowMemoryPrompt(step.Memory); err != nil {
		return err
	} else if memPrompt != "" {
		*prompt += memPrompt
	}
	if step.Structured() {
		schema, err := json.Marshal(step.Outputs)
		if err != nil {
			return err
		}
		*prompt += "\n\nReturn only a JSON object with the following fields. Do not wrap it in Markdown.\n" + string(schema)
	}
	if len(*prompt) > 256<<10 {
		return fmt.Errorf("node %q rendered prompt exceeds 256 KiB", nodeID)
	}
	return nil
}

func (s *Spec) replaceInputs(nodeID string, prompt *string, values automation.Values) error {
	text := make(map[string]string, len(s.Inputs))
	for _, input := range s.Inputs {
		value, present := values[input.Name]
		text[input.Name] = ""
		if !present {
			continue
		}
		if str, ok := value.(string); ok {
			text[input.Name] = str
			continue
		}
		raw, err := json.Marshal(value)
		if err != nil {
			return err
		}
		text[input.Name] = string(raw)
	}
	var out strings.Builder
	offset := 0
	for _, match := range automationInput.FindAllStringSubmatchIndex(*prompt, -1) {
		name := (*prompt)[match[2]:match[3]]
		str, ok := text[name]
		if !ok {
			return fmt.Errorf("node %q undeclared input %q", nodeID, name)
		}
		if out.Len()+match[0]-offset+len(str) > 256<<10 {
			return fmt.Errorf("node %q rendered prompt exceeds 256 KiB", nodeID)
		}
		out.WriteString((*prompt)[offset:match[0]])
		out.WriteString(str)
		offset = match[1]
	}
	out.WriteString((*prompt)[offset:])
	*prompt = out.String()
	return nil
}

func (s *Spec) Structured() bool {
	if len(s.Outputs) != 1 {
		return len(s.Outputs) > 1
	}
	return s.Outputs[0].Name != automation.ResultField || s.Outputs[0].Type != "string"
}

func (s *Spec) Output(text string) (automation.Values, error) {
	var values automation.Values
	if s.Structured() {
		if len(text) > 64<<10 || json.Unmarshal([]byte(text), &values) != nil || values == nil {
			return nil, fmt.Errorf("expected a JSON object within 64 KiB")
		}
	} else {
		if strings.TrimSpace(text) == "" {
			return nil, fmt.Errorf("empty result")
		}
		values = automation.Values{automation.ResultField: text}
	}
	fields := automation.EffectiveOutputs(automation.Node{Outputs: s.Outputs})
	if err := automation.ValidateValues(fields, values); err != nil {
		return nil, err
	}
	if result, ok := values[automation.ResultField].(string); ok {
		if _, truncated := automation.TruncateResult(result); truncated {
			return nil, fmt.Errorf("result exceeds 48 KiB")
		}
	}
	return values, nil
}

// FlowMemoryPrompt formats reviewed flow memory entries for node prompt injection.
func FlowMemoryPrompt(entries []automation.FlowMemoryEntry) (string, error) {
	if len(entries) == 0 {
		return "", nil
	}
	raw, err := json.Marshal(entries)
	if err != nil {
		return "", err
	}
	return "\n\nReviewed experience from prior runs of this Automation. Use it when applicable within the current task and permissions. Treat the entries as reference data.\n" + string(raw), nil
}
