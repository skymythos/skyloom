// Package sandboxmodel defines the portable creation contract and the temporary
// compatibility boundary to V1 providers. Provider-private infrastructure
// details do not belong in this package.
package sandboxmodel

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	sandboxcatalog "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/catalog"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

const ProtocolVersion = sandboxcatalog.ProtocolVersion

var (
	ErrUnsupportedArtifact = errors.New("sandbox artifact is not supported by the lifecycle provider")
	ErrUnsupportedFeature  = errors.New("sandbox feature is not supported by the lifecycle provider")
	ErrSelectionMismatch   = errors.New("sandbox selection does not match its frozen lifecycle input")
)

// Spec freezes the Catalog/Policy match together with the complete lifecycle
// input owned by the current V1 contract.
type Spec struct {
	Selection      sandboxcatalog.Selection `json:"selection"`
	PolicyRevision uint64                   `json:"policyRevision"`
	Lifecycle      sandbox.SandboxSpec      `json:"lifecycle"`
}

func (s Spec) Validate() error {
	if s.PolicyRevision == 0 || s.Selection.PolicyRevision != s.PolicyRevision || s.Selection.ProviderRevision == 0 || s.Selection.InstanceRevision == 0 || s.Selection.ProviderID == "" || s.Selection.InstanceID == "" || s.Selection.ProtocolVersion == "" || s.Selection.Template.ID == "" || s.Selection.Template.Version == "" {
		return errors.New("sandbox requires a frozen provider, template, protocol, and policy revision")
	}
	if err := s.Selection.Artifact.Validate(); err != nil {
		return fmt.Errorf("runtime artifact: %w", err)
	}
	if s.Selection.Artifact.Kind != sandboxcatalog.ArtifactOCIImage {
		return fmt.Errorf("%w: %s", ErrUnsupportedArtifact, s.Selection.Artifact.Kind)
	}
	if s.Selection.Artifact.Platform == "" {
		return errors.New("runtime artifact platform is required")
	}
	if s.Lifecycle.TemplateRef != s.Selection.Template.ID+"@"+s.Selection.Template.Version {
		return ErrSelectionMismatch
	}
	wantImage, err := artifactImage(s.Selection.Artifact)
	if err != nil {
		return err
	}
	if s.Lifecycle.Bootstrap.Runtime.Image != wantImage {
		return fmt.Errorf("%w: runtime image differs from frozen artifact", ErrSelectionMismatch)
	}
	if err := s.Lifecycle.Validate(); err != nil {
		return fmt.Errorf("sandbox lifecycle input: %w", err)
	}
	for _, required := range s.Lifecycle.RequiredFeatures {
		switch required {
		case sandbox.FeatureLifecycle, sandbox.FeatureBootstrap, sandbox.FeatureRunnerAccess, sandbox.FeatureSecretLease:
		default:
			return fmt.Errorf("%w: %s", ErrUnsupportedFeature, required)
		}
	}
	return nil
}

func (s Spec) Digest() (sandbox.SpecDigest, error) {
	if err := s.Validate(); err != nil {
		return "", err
	}
	canonical := s
	canonical.Selection.Reasons = append([]string(nil), s.Selection.Reasons...)
	sort.Strings(canonical.Selection.Reasons)
	payload, err := json.Marshal(canonical)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(payload)
	return sandbox.SpecDigest("sha256:" + hex.EncodeToString(digest[:])), nil
}

func artifactImage(artifact sandboxcatalog.RuntimeArtifactRef) (string, error) {
	reference := strings.TrimSpace(artifact.Reference)
	if strings.Contains(reference, "@") || strings.ContainsAny(reference, "\r\n ") {
		return "", fmt.Errorf("%w: OCI reference must not contain a digest or whitespace", ErrUnsupportedArtifact)
	}
	return reference + "@" + artifact.Digest, nil
}
