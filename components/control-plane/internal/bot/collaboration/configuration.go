package collaboration

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"regexp"
	"strings"

	"golang.org/x/net/http/httpguts"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
)

type RuntimeConfigurationResolver interface {
	ResolveRuntime(context.Context, iam.Principal, string, string, *artifactruntime.Selection) (artifactruntime.Payload, error)
}

// RuntimeConfiguration can supply authentication for the locked Agent Card
// endpoint. Only variables declared in that locked URL may select the destination;
// a fixed URL and the published protocol cannot be overridden.
type RuntimeConfiguration struct {
	Authorization    string            `json:"authorization,omitempty"`
	Headers          map[string]string `json:"headers,omitempty"`
	AddressVariables map[string]string `json:"addressVariables,omitempty"`
}

func ParseRuntimeConfiguration(raw json.RawMessage) (RuntimeConfiguration, error) {
	var config RuntimeConfiguration
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&config) != nil {
		return config, ErrInvalid
	}
	var trailing any
	if decoder.Decode(&trailing) != io.EOF || !httpguts.ValidHeaderFieldValue(config.Authorization) || len(config.Authorization) > 16384 {
		return config, ErrInvalid
	}
	if len(config.Headers) > 32 {
		return config, ErrInvalid
	}
	normalized := map[string]string{}
	for name, value := range config.Headers {
		name = http.CanonicalHeaderKey(name)
		if !safeCredentialHeader(name) || !httpguts.ValidHeaderFieldName(name) || !httpguts.ValidHeaderFieldValue(value) || name == "Transfer-Encoding" || name == "Connection" || len(value) > 16384 {
			return config, ErrInvalid
		}
		if _, duplicate := normalized[name]; duplicate {
			return config, ErrInvalid
		}
		normalized[name] = value
	}
	config.Headers = normalized
	if len(config.AddressVariables) > 32 {
		return config, ErrInvalid
	}
	for name, value := range config.AddressVariables {
		if !validEndpointVariableName(name) || value == "" || len(value) > 16384 || strings.ContainsAny(value, "\x00\r\n") {
			return config, ErrInvalid
		}
	}
	return config, nil
}

var endpointTemplateVariablePattern = regexp.MustCompile(`\{\{\s*((?:platform|artifact)\.[A-Z][A-Z0-9_]{0,127})\s*\}\}`)

func validEndpointVariableName(name string) bool {
	return endpointTemplateVariablePattern.MatchString("{{"+name+"}}") && endpointTemplateVariablePattern.FindString("{{"+name+"}}") == "{{"+name+"}}"
}

func resolveInterfaceURL(template string, config RuntimeConfiguration) (string, error) {
	matches := endpointTemplateVariablePattern.FindAllStringSubmatch(template, -1)
	if len(matches) == 0 {
		if !validResolvedInterfaceURL(template) {
			return "", ErrInvalid
		}
		return template, nil
	}
	if strings.ContainsAny(endpointTemplateVariablePattern.ReplaceAllString(template, ""), "{}") {
		return "", ErrInvalid
	}
	missing := false
	resolved := endpointTemplateVariablePattern.ReplaceAllStringFunc(template, func(token string) string {
		match := endpointTemplateVariablePattern.FindStringSubmatch(token)
		value, ok := config.AddressVariables[match[1]]
		if !ok {
			missing = true
			return token
		}
		return value
	})
	if missing || strings.ContainsAny(resolved, "{}") {
		return "", ErrInvalid
	}
	if !validResolvedInterfaceURL(resolved) {
		return "", ErrInvalid
	}
	return resolved, nil
}

func validResolvedInterfaceURL(value string) bool {
	parsed, err := url.Parse(value)
	return err == nil && parsed.Scheme == "https" && parsed.Host != "" && parsed.User == nil && parsed.String() == value
}
func ValidateRuntimeConfiguration(raw json.RawMessage) error {
	_, err := ParseRuntimeConfiguration(raw)
	return err
}
func cloneConfigurationSelection(selection *artifactruntime.Selection) *artifactruntime.Selection {
	if selection == nil {
		return nil
	}
	cloned := *selection
	cloned.Artifacts = append([]artifactruntime.Binding(nil), selection.Artifacts...)
	return &cloned
}
func sameConfigurationSnapshots(a, b []artifactruntime.Snapshot) bool { return reflect.DeepEqual(a, b) }
