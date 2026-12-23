// Package agentcli defines the non-secret Development Environment native CLI
// configuration contract. The plan is written by the control plane and read
// by the Development Environment process before it accepts terminal sessions.
package agentcli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"strings"

	modelv1 "github.com/SkyMythos-ai/fusion-harness/contracts/model/v1"
)

const (
	SchemaV1        = "v1"
	PlanEnvironment = "FUSION_DEVELOPMENT_AGENT_CLI_PLAN_JSON"
	MaxPlanBytes    = 64 << 10
	MaxEntries      = 16

	ProtocolOpenAIResponses       = "openai-responses"
	ProtocolAnthropicMessages     = "anthropic-messages"
	ProtocolOpenAIChatCompletions = "openai-chat-completions"
)

var (
	errInvalidPlan    = errors.New("invalid Development Environment Agent CLI plan")
	cliPattern        = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)
	generationPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
	envPattern        = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,127}$`)
)

type Plan struct {
	Version string  `json:"version"`
	Entries []Entry `json:"entries"`
}

type Entry struct {
	CLI        string `json:"cli"`
	Generation string `json:"generation"`
	ModelID    string `json:"modelId"`
	BaseURL    string `json:"baseUrl"`
	Protocol   string `json:"protocol"`
	APIKeyEnv  string `json:"apiKeyEnv"`
	modelv1.RuntimeCapabilities
}

// APIKeyEnvFor provides a unique secret-env binding for one native CLI.
func APIKeyEnvFor(cli string) string {
	return "FUSION_DEVELOPMENT_AGENT_CLI_" + strings.ToUpper(strings.ReplaceAll(cli, "-", "_")) + "_API_KEY"
}

func ParsePlan(raw []byte) (Plan, error) {
	if len(raw) == 0 || len(raw) > MaxPlanBytes {
		return Plan{}, errInvalidPlan
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var plan Plan
	if err := decoder.Decode(&plan); err != nil {
		return Plan{}, fmt.Errorf("%w: decode: %v", errInvalidPlan, err)
	}
	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return Plan{}, fmt.Errorf("%w: trailing JSON", errInvalidPlan)
	}
	if err := plan.Validate(); err != nil {
		return Plan{}, err
	}
	return plan, nil
}

func (plan Plan) MarshalJSON() ([]byte, error) {
	if err := plan.Validate(); err != nil {
		return nil, err
	}
	type wirePlan Plan
	return json.Marshal(wirePlan(plan))
}

func (plan Plan) Validate() error {
	if plan.Version != SchemaV1 || len(plan.Entries) > MaxEntries {
		return errInvalidPlan
	}
	seen := make(map[string]struct{}, len(plan.Entries))
	for _, entry := range plan.Entries {
		if err := entry.Validate(); err != nil {
			return err
		}
		if _, duplicate := seen[entry.CLI]; duplicate {
			return fmt.Errorf("%w: duplicate CLI %q", errInvalidPlan, entry.CLI)
		}
		seen[entry.CLI] = struct{}{}
	}
	return nil
}

func (entry Entry) Validate() error {
	if !cliPattern.MatchString(entry.CLI) || !generationPattern.MatchString(entry.Generation) || strings.TrimSpace(entry.ModelID) != entry.ModelID || entry.ModelID == "" || len(entry.ModelID) > 256 || !envPattern.MatchString(entry.APIKeyEnv) || entry.APIKeyEnv != APIKeyEnvFor(entry.CLI) {
		return errInvalidPlan
	}
	parsed, err := url.ParseRequestURI(entry.BaseURL)
	if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return errInvalidPlan
	}
	if strings.TrimSpace(entry.Protocol) != entry.Protocol || entry.Protocol == "" || len(entry.Protocol) > 64 {
		return errInvalidPlan
	}
	for _, input := range entry.InputModalities {
		if input != "text" && input != "image" {
			return errInvalidPlan
		}
	}
	return nil
}
