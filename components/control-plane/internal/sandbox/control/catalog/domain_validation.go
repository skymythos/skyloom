package sandboxcatalog

import (
	"net/url"
	"slices"
	"strings"
	"unicode"
)

func canonicalDefinition(value ProviderDefinition) ProviderDefinition {
	value.Name = strings.TrimSpace(value.Name)
	value.ProtocolVersions = canonicalStrings(value.ProtocolVersions)
	value.Features = canonicalFeatures(value.Features)
	value.ArtifactKinds = canonicalKinds(value.ArtifactKinds)
	value.Platforms = canonicalStrings(value.Platforms)
	return value
}

func validConnectionStatus(value string) bool {
	return value == ConnectionMounted || value == ConnectionRegistered || value == ConnectionUnknown
}

func canonicalInstance(value ProviderInstance) ProviderInstance {
	value.Name = strings.TrimSpace(value.Name)
	value.Endpoint = strings.TrimSpace(value.Endpoint)
	value.Region = strings.TrimSpace(value.Region)
	value.CredentialRef = strings.TrimSpace(value.CredentialRef)
	value.ProtocolVersions = canonicalStrings(value.ProtocolVersions)
	value.Features = canonicalFeatures(value.Features)
	value.ArtifactKinds = canonicalKinds(value.ArtifactKinds)
	value.Platforms = canonicalStrings(value.Platforms)
	value.RunnerAccessModes = canonicalAccessModes(value.RunnerAccessModes)
	value.E2BConfig = canonicalE2BConfig(value.E2BConfig)
	return value
}

func canonicalE2BConfig(cfg *E2BClusterConfig) *E2BClusterConfig {
	if cfg == nil {
		return nil
	}
	normalized := E2BClusterConfig{
		SandboxDomain:                 strings.TrimSpace(cfg.SandboxDomain),
		DataProxyAddr:                 strings.TrimSpace(cfg.DataProxyAddr),
		DataScheme:                    strings.ToLower(strings.TrimSpace(cfg.DataScheme)),
		DefaultTemplate:               strings.TrimSpace(cfg.DefaultTemplate),
		SupportsPauseResume:           cfg.SupportsPauseResume,
		SupportsTemplateBuildV2:       cfg.SupportsTemplateBuildV2,
		SupportsEgressHeaderInjection: cfg.SupportsEgressHeaderInjection,
		IsolationRuntime:              strings.TrimSpace(cfg.IsolationRuntime),
	}
	if normalized == (E2BClusterConfig{}) {
		return nil
	}
	return &normalized
}

func canonicalTemplate(value TemplateRelease) TemplateRelease {
	value.Artifact.Reference = strings.TrimSpace(value.Artifact.Reference)
	value.Platforms = canonicalStrings(value.Platforms)
	value.RequiredFeatures = canonicalFeatures(value.RequiredFeatures)
	return value
}

func canonicalPolicy(value WorkspacePolicy) WorkspacePolicy {
	value.AllowedInstances = canonicalStrings(value.AllowedInstances)
	slices.SortFunc(value.AllowedTemplates, func(a, b TemplateRef) int {
		if c := strings.Compare(a.ID, b.ID); c != 0 {
			return c
		}
		return strings.Compare(a.Version, b.Version)
	})
	value.RequiredFeatures = canonicalFeatures(value.RequiredFeatures)
	return value
}

func validID(value string) bool { return idPattern.MatchString(value) }
func validTemplateRef(value TemplateRef) bool {
	return validID(value.ID) && versionPattern.MatchString(value.Version)
}

func validEndpoint(value string) bool {
	parsed, err := url.Parse(strings.TrimSpace(value))
	if err != nil || parsed.Scheme == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return false
	}
	return validEndpointTarget(parsed)
}

func validEndpointTarget(parsed *url.URL) bool {
	switch parsed.Scheme {
	case "builtin", "dns":
		return parsed.Host != "" || parsed.Opaque != ""
	case "unix":
		return parsed.Path != "" && strings.HasPrefix(parsed.Path, "/")
	case "http", "https":
		return parsed.Host != ""
	default:
		return false
	}
}

func validateE2BConfig(providerID string, cfg *E2BClusterConfig) error {
	if cfg == nil {
		return nil
	}
	if strings.TrimSpace(providerID) != "e2b" {
		return ErrInvalid
	}
	if cfg.DataScheme != "" && cfg.DataScheme != "http" && cfg.DataScheme != "https" {
		return ErrInvalid
	}
	if !validE2BAddr(cfg.SandboxDomain, 253) || !validE2BAddr(cfg.DataProxyAddr, 253) {
		return ErrInvalid
	}
	if !validE2BToken(cfg.DefaultTemplate, 128) || !validE2BToken(cfg.IsolationRuntime, 64) {
		return ErrInvalid
	}
	return nil
}

func validE2BAddr(value string, maxLen int) bool {
	if value == "" {
		return true
	}
	return validE2BToken(value, maxLen) && !strings.Contains(value, "://") && !strings.Contains(value, "/")
}

func validE2BToken(value string, maxLen int) bool {
	if value == "" {
		return true
	}
	return len(value) <= maxLen && strings.IndexFunc(value, unicode.IsSpace) == -1
}

func validProtocols(values []string) bool {
	return len(values) == 1 && values[0] == ProtocolVersion
}

func validFeatures(values []Feature) bool {
	seen := map[string]struct{}{}
	for _, feature := range values {
		if !featurePattern.MatchString(feature.Name) || feature.Version == 0 {
			return false
		}
		if _, exists := seen[feature.Name]; exists {
			return false
		}
		seen[feature.Name] = struct{}{}
	}
	return true
}

func validArtifactKinds(values []ArtifactKind) bool {
	seen := map[ArtifactKind]struct{}{}
	for _, value := range values {
		if value != ArtifactOCIImage && value != ArtifactRootFS && value != ArtifactVMImage && value != ArtifactProviderTemplate {
			return false
		}
		if _, exists := seen[value]; exists {
			return false
		}
		seen[value] = struct{}{}
	}
	return len(values) > 0
}

func validPlatforms(values []string) bool { return validUnique(values, platformPattern.MatchString) }
func validUniqueIDs(values []string) bool { return validUnique(values, validID) }

func validRunnerAccessModes(values []RunnerAccessMode) bool {
	seen := map[RunnerAccessMode]struct{}{}
	for _, value := range values {
		if value != RunnerAccessDirect && value != RunnerAccessRelay {
			return false
		}
		if _, exists := seen[value]; exists {
			return false
		}
		seen[value] = struct{}{}
	}
	return len(values) > 0
}

func validUnique(values []string, validate func(string) bool) bool {
	seen := map[string]struct{}{}
	for _, value := range values {
		if !validate(value) {
			return false
		}
		if _, exists := seen[value]; exists {
			return false
		}
		seen[value] = struct{}{}
	}
	return len(values) > 0
}

func canonicalStrings(values []string) []string {
	result := append([]string(nil), values...)
	slices.Sort(result)
	return result
}

func canonicalFeatures(values []Feature) []Feature {
	result := append([]Feature(nil), values...)
	slices.SortFunc(result, func(a, b Feature) int { return strings.Compare(a.Name, b.Name) })
	return result
}

func canonicalKinds(values []ArtifactKind) []ArtifactKind {
	result := append([]ArtifactKind(nil), values...)
	slices.Sort(result)
	return result
}

func canonicalAccessModes(values []RunnerAccessMode) []RunnerAccessMode {
	result := append([]RunnerAccessMode(nil), values...)
	slices.Sort(result)
	return result
}

func contains[T comparable](values []T, target T) bool {
	return slices.Contains(values, target)
}

func containsTemplate(values []TemplateRef, target TemplateRef) bool {
	return slices.Contains(values, target)
}
