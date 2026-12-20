// Package workflowartifact parses one user-selected Flow or WorkNode artifact.
// It never discovers repository files, writes a Registry, or publishes a Release.
package workflowartifact

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"

	flowregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/versioned"
	stageregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/worknode"
	"gopkg.in/yaml.v3"
)

var (
	ErrInvalid  = errors.New("invalid AI artifact")
	namePattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)
	expectedAPI = "fusion.io/v1alpha1"
)

type Metadata struct {
	Name    string `yaml:"name"`
	Version string `yaml:"version"`
}

type envelope struct {
	APIVersion string    `yaml:"apiVersion"`
	Kind       string    `yaml:"kind"`
	Metadata   Metadata  `yaml:"metadata"`
	Spec       yaml.Node `yaml:"spec"`
}

type WorkNode struct {
	Name             string
	SuggestedVersion string
	Spec             stageregistry.Spec
}

type Flow struct {
	Name             string
	SuggestedVersion string
	Spec             flowregistry.Spec
}

func ParseWorkNode(content []byte) (WorkNode, error) {
	return parseWorkNodeDocument(content, false)
}

// ParseDraftWorkNode parses a WorkNode artifact for mutable workspace/marketplace drafts,
// where metadata.version may be omitted until a release version is published.
func ParseDraftWorkNode(content []byte) (WorkNode, error) {
	return parseWorkNodeDocument(content, true)
}

func parseWorkNodeDocument(content []byte, allowEmptyVersion bool) (WorkNode, error) {
	document, err := parseEnvelope(content, "WorkNode", allowEmptyVersion)
	if err != nil {
		return WorkNode{}, err
	}
	var spec stageregistry.Spec
	if err := decodeSpec(document.Spec, &spec); err != nil {
		return WorkNode{}, fmt.Errorf("%w: decode WorkNode spec: %v", ErrInvalid, err)
	}
	if err := stageregistry.ValidateSpec(spec); err != nil {
		return WorkNode{}, fmt.Errorf("%w: validate WorkNode spec: %v", ErrInvalid, err)
	}
	for _, skill := range spec.Skills {
		if !validCapabilityReference(skill) {
			return WorkNode{}, fmt.Errorf("%w: WorkNode Skill %q must use name@version or name@latest", ErrInvalid, skill)
		}
	}
	return WorkNode{Name: document.Metadata.Name, SuggestedVersion: document.Metadata.Version, Spec: spec}, nil
}

func ParseFlow(content []byte) (Flow, error) {
	return parseFlowDocument(content, false)
}

// ParseDraftFlow parses a Flow artifact for mutable workspace/marketplace drafts,
// where metadata.version may be omitted until a release version is published.
func ParseDraftFlow(content []byte) (Flow, error) {
	return parseFlowDocument(content, true)
}

func parseFlowDocument(content []byte, allowEmptyVersion bool) (Flow, error) {
	document, err := parseEnvelope(content, "Flow", allowEmptyVersion)
	if err != nil {
		return Flow{}, err
	}
	var spec flowregistry.Spec
	if err := decodeSpec(document.Spec, &spec); err != nil {
		return Flow{}, fmt.Errorf("%w: decode Flow spec: %v", ErrInvalid, err)
	}
	spec = flowregistry.NormalizeSpec(spec)
	if !flowregistry.ValidateDraftSpec(spec) {
		return Flow{}, fmt.Errorf("%w: invalid Flow spec", ErrInvalid)
	}
	for _, worknode := range spec.WorkNodes {
		if worknode.Template == nil {
			continue
		}
		if !validWorkNodeReference(worknode.Template.Name, worknode.Template.Version, worknode.Template.Digest) {
			return Flow{}, fmt.Errorf("%w: Flow WorkNode %s must omit version or use name@latest without digest, or use exact name, version, and SHA-256 digest", ErrInvalid, worknode.ID)
		}
	}
	return Flow{Name: document.Metadata.Name, SuggestedVersion: document.Metadata.Version, Spec: spec}, nil
}

const sha256DigestBytes = 32

func validCapabilityReference(value string) bool {
	value = strings.TrimSpace(value)
	separator := strings.LastIndex(value, "@")
	return separator > 0 && namePattern.MatchString(value[:separator]) && (value[separator+1:] == "latest" || versioned.ValidSemVer(value[separator+1:]))
}

func validWorkNodeReference(name, version, digest string) bool {
	if !namePattern.MatchString(strings.TrimSpace(name)) {
		return false
	}
	if normalizedVersion := strings.TrimSpace(version); normalizedVersion == "" || normalizedVersion == "latest" {
		return strings.TrimSpace(digest) == ""
	}
	decoded, err := hex.DecodeString(strings.TrimSpace(digest))
	return versioned.ValidSemVer(strings.TrimSpace(version)) && err == nil && len(decoded) == sha256DigestBytes
}

func validEnvelopeMetadata(document envelope, kind string, allowEmptyVersion bool) bool {
	versionOK := (allowEmptyVersion && document.Metadata.Version == "") || versioned.ValidSemVer(document.Metadata.Version)
	return document.APIVersion == expectedAPI && document.Kind == kind && namePattern.MatchString(document.Metadata.Name) && versionOK && document.Spec.Kind != 0
}

func parseEnvelope(content []byte, kind string, allowEmptyVersion bool) (envelope, error) {
	decoder := yaml.NewDecoder(bytes.NewReader(content))
	decoder.KnownFields(true)
	var document envelope
	if err := decoder.Decode(&document); err != nil {
		return envelope{}, fmt.Errorf("%w: decode %s document: %v", ErrInvalid, kind, err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err == nil {
			return envelope{}, fmt.Errorf("%w: exactly one YAML document is required", ErrInvalid)
		}
		return envelope{}, fmt.Errorf("%w: decode trailing YAML: %v", ErrInvalid, err)
	}
	document.Metadata.Name = strings.TrimSpace(document.Metadata.Name)
	document.Metadata.Version = strings.TrimSpace(document.Metadata.Version)
	if !validEnvelopeMetadata(document, kind, allowEmptyVersion) {
		return envelope{}, fmt.Errorf("%w: expected %s %s with valid metadata.name and metadata.version", ErrInvalid, expectedAPI, kind)
	}
	return document, nil
}

func decodeSpec(node yaml.Node, target any) error {
	var value any
	if err := node.Decode(&value); err != nil {
		return err
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return err
	}
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	if decoder.More() {
		return errors.New("unexpected trailing spec content")
	}
	return nil
}
