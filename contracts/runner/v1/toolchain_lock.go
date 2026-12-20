package runnerv1

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"sort"
	"strings"
)

const ToolchainLockVersion = "fusion.io/toolchain-lock/v1alpha1"

var errInvalidToolchainLock = errors.New("invalid toolchain lock")

type ToolchainKind string

const (
	ToolchainJava   ToolchainKind = "java"
	ToolchainGo     ToolchainKind = "go"
	ToolchainRust   ToolchainKind = "rust"
	ToolchainPython ToolchainKind = "python"
	ToolchainNodeJS ToolchainKind = "nodejs"
	ToolchainMaven  ToolchainKind = "maven"
	ToolchainGradle ToolchainKind = "gradle"
)

var orderedToolchainKinds = []ToolchainKind{ToolchainJava, ToolchainGo, ToolchainRust, ToolchainPython, ToolchainNodeJS, ToolchainMaven, ToolchainGradle}

type ToolchainInput struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

type ToolchainComponent struct {
	Kind              ToolchainKind     `json:"kind"`
	ReleaseID         string            `json:"releaseId"`
	Version           string            `json:"version"`
	Platform          string            `json:"platform"`
	RunnerImageDigest string            `json:"runnerImageDigest"`
	Activation        map[string]string `json:"activation,omitempty"`
}

type FrozenSourceProfile struct {
	ID             string                   `json:"id"`
	Revision       uint64                   `json:"revision"`
	Endpoints      map[ToolchainKind]string `json:"endpoints"`
	PublicFallback bool                     `json:"publicFallback"`
	CredentialRef  string                   `json:"credentialRef,omitempty"`
	CARef          string                   `json:"caRef,omitempty"`
}

// ToolchainLock is the immutable runtime-only portion of the Toolchain
// catalog, frozen onto a Runner task. It intentionally excludes governance
// records and credentials.
type ToolchainLock struct {
	SchemaVersion      string               `json:"schemaVersion"`
	RepositoryRevision string               `json:"repositoryRevision"`
	PolicyRevision     uint64               `json:"policyRevision"`
	Platform           string               `json:"platform"`
	Inputs             []ToolchainInput     `json:"inputs,omitempty"`
	Components         []ToolchainComponent `json:"components"`
	SourceProfile      FrozenSourceProfile  `json:"sourceProfile"`
}

var (
	toolchainIDPattern       = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)
	toolchainVersionPattern  = regexp.MustCompile(`^[0-9]+(?:\.[0-9]+){0,3}(?:[-+][0-9A-Za-z.-]+)?$`)
	toolchainPlatformPattern = regexp.MustCompile(`^linux/(?:amd64|arm64)$`)
	toolchainDigestPattern   = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	toolchainEnvPattern      = regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)
	toolchainCommitPattern   = regexp.MustCompile(`^(?:[0-9a-f]{40}|[0-9a-f]{64})$`)
)

func (lock ToolchainLock) Validate() error {
	if lock.SchemaVersion != ToolchainLockVersion || !toolchainCommitPattern.MatchString(lock.RepositoryRevision) || lock.PolicyRevision == 0 || !toolchainPlatformPattern.MatchString(lock.Platform) || len(lock.Components) != len(orderedToolchainKinds) || lock.SourceProfile.Revision == 0 {
		return errInvalidToolchainLock
	}
	if !toolchainIDPattern.MatchString(lock.SourceProfile.ID) || len(lock.SourceProfile.Endpoints) != len(orderedToolchainKinds) || !validToolchainRef(lock.SourceProfile.CredentialRef) || !validToolchainRef(lock.SourceProfile.CARef) {
		return errInvalidToolchainLock
	}
	for _, kind := range orderedToolchainKinds {
		if !validToolchainEndpoint(lock.SourceProfile.Endpoints[kind]) {
			return errInvalidToolchainLock
		}
	}
	seenKinds, seenInputs := map[ToolchainKind]struct{}{}, map[string]struct{}{}
	activation := map[string]string{}
	for _, component := range lock.Components {
		if !validToolchainKind(component.Kind) || !toolchainIDPattern.MatchString(component.ReleaseID) || !toolchainVersionPattern.MatchString(component.Version) || component.Platform != lock.Platform || !toolchainDigestPattern.MatchString(component.RunnerImageDigest) || !validToolchainActivation(component.Activation) {
			return errInvalidToolchainLock
		}
		if _, exists := seenKinds[component.Kind]; exists {
			return errInvalidToolchainLock
		}
		seenKinds[component.Kind] = struct{}{}
		for name, value := range component.Activation {
			if current, exists := activation[name]; exists && current != value {
				return errInvalidToolchainLock
			}
			activation[name] = value
		}
	}
	for _, input := range lock.Inputs {
		if !validToolchainInputPath(input.Path) || !toolchainDigestPattern.MatchString(input.SHA256) {
			return errInvalidToolchainLock
		}
		if _, exists := seenInputs[input.Path]; exists {
			return errInvalidToolchainLock
		}
		seenInputs[input.Path] = struct{}{}
	}
	return nil
}

func (lock ToolchainLock) ActivationEnvironment() map[string]string {
	values := map[string]string{}
	for _, component := range lock.Components {
		for name, value := range component.Activation {
			values[name] = value
		}
	}
	return values
}

// Digest returns the content address of a canonical validated lock. The
// method lives with the Runner contract so Sandbox lifecycle code does not
// need to depend on the control-plane Toolchain catalog implementation.
func (lock ToolchainLock) Digest() (string, error) {
	if err := lock.Validate(); err != nil {
		return "", err
	}
	canonical := cloneToolchainLock(lock)
	sort.Slice(canonical.Inputs, func(i, j int) bool { return canonical.Inputs[i].Path < canonical.Inputs[j].Path })
	sort.Slice(canonical.Components, func(i, j int) bool { return canonical.Components[i].Kind < canonical.Components[j].Kind })
	payload, err := json.Marshal(canonical)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(payload)
	return "sha256:" + hex.EncodeToString(digest[:]), nil
}

func validToolchainKind(kind ToolchainKind) bool {
	for _, candidate := range orderedToolchainKinds {
		if kind == candidate {
			return true
		}
	}
	return false
}

func validToolchainActivation(values map[string]string) bool {
	for key, value := range values {
		if !toolchainEnvPattern.MatchString(key) || strings.TrimSpace(value) == "" || strings.ContainsAny(value, "\r\n\x00") {
			return false
		}
	}
	return true
}

func validToolchainRef(value string) bool {
	return value == "" || toolchainIDPattern.MatchString(value)
}

func validToolchainEndpoint(raw string) bool {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	return err == nil && parsed.Scheme == "https" && parsed.Host != "" && parsed.User == nil && parsed.RawQuery == "" && parsed.Fragment == ""
}

func validToolchainInputPath(value string) bool {
	return value != "" && !strings.HasPrefix(value, "/") && !strings.Contains(value, "..") && !strings.ContainsAny(value, "\\\x00\r\n")
}

func cloneToolchainLock(lock ToolchainLock) ToolchainLock {
	lock.Inputs = append([]ToolchainInput(nil), lock.Inputs...)
	lock.Components = append([]ToolchainComponent(nil), lock.Components...)
	for index := range lock.Components {
		lock.Components[index].Activation = cloneToolchainStrings(lock.Components[index].Activation)
	}
	lock.SourceProfile.Endpoints = make(map[ToolchainKind]string, len(lock.SourceProfile.Endpoints))
	for kind, endpoint := range lock.SourceProfile.Endpoints {
		lock.SourceProfile.Endpoints[kind] = endpoint
	}
	return lock
}

func cloneToolchainStrings(values map[string]string) map[string]string {
	cloned := make(map[string]string, len(values))
	for key, value := range values {
		cloned[key] = value
	}
	return cloned
}
