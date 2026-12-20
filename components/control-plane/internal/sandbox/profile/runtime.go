package environmentconfig

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
)

// ResolveRuntime freezes each selected artifact separately under a stable
// runtime identity. Only the encrypted snapshots are persisted; the payload is
// for a secret lease or an in-process authorized consumer, never a public DTO.
func (s *Service) ResolveRuntime(ctx context.Context, p iam.Principal, workspaceID, useID string, selection *artifactruntime.Selection) (artifactruntime.Payload, error) {
	return s.resolveRuntime(ctx, p, workspaceID, useID, selection, nil)
}

func (s *Service) ResolveManagedMCP(ctx context.Context, p iam.Principal, environmentID string, binding artifactruntime.Binding, scope api.ManagedToolScope) (artifactruntime.Payload, error) {
	if binding.Kind != "mcp" || scope.SessionID == "" || scope.WorkspaceID == "" {
		return artifactruntime.Payload{}, ErrInvalid
	}
	selection := &artifactruntime.Selection{EnvironmentID: environmentID, Artifacts: []artifactruntime.Binding{binding}}
	payload, err := s.resolveRuntime(ctx, p, scope.WorkspaceID, "autopilot-session:"+scope.SessionID+":"+binding.ID, selection, &scope)
	if errors.Is(err, ErrMissingKeys) {
		return artifactruntime.Payload{}, fmt.Errorf("%w: %w", artifactruntime.ErrCredentialsRequired, err)
	}
	return payload, err
}

func (s *Service) resolveRuntime(ctx context.Context, p iam.Principal, workspaceID, useID string, selection *artifactruntime.Selection, managedScope *api.ManagedToolScope) (artifactruntime.Payload, error) {
	if selection == nil {
		return artifactruntime.Payload{}, nil
	}
	if !validRuntimeSelection(useID, selection) {
		return artifactruntime.Payload{}, ErrInvalid
	}
	if err := s.authorizeRuntimeSelection(ctx, p, workspaceID, selection); err != nil {
		return artifactruntime.Payload{}, err
	}
	payload := artifactruntime.Payload{EnvironmentID: selection.EnvironmentID, Configurations: make([]artifactruntime.Configuration, 0, len(selection.Artifacts))}
	seen := map[string]bool{}
	for _, binding := range selection.Artifacts {
		identity := binding.Kind + "\x00" + binding.ID + "\x00" + binding.Version
		if seen[identity] {
			return artifactruntime.Payload{}, ErrInvalid
		}
		seen[identity] = true
		digest := sha256.Sum256([]byte(identity))
		configuration, err := s.resolveRuntimeArtifact(ctx, p, workspaceID, selection.EnvironmentID, useID+":"+hex.EncodeToString(digest[:]), binding, managedScope)
		if err != nil {
			return artifactruntime.Payload{}, err
		}
		payload.Configurations = append(payload.Configurations, configuration)
	}
	if _, err := artifactruntime.Encode(payload); err != nil {
		return artifactruntime.Payload{}, ErrInvalid
	}
	return payload, nil
}

func validRuntimeSelection(useID string, selection *artifactruntime.Selection) bool {
	if strings.TrimSpace(useID) == "" || len(useID) > 256 || selection.EnvironmentID == "" || len(selection.Artifacts) == 0 || len(selection.Artifacts) > 32 {
		return false
	}
	for _, binding := range selection.Artifacts {
		if binding.TemplateVersion == "" || binding.ValidateMCPToolScope() != nil {
			return false
		}
	}
	return true
}

func (s *Service) resolveRuntimeArtifact(ctx context.Context, p iam.Principal, workspaceID, environmentID, useID string, binding artifactruntime.Binding, managedScope *api.ManagedToolScope) (artifactruntime.Configuration, error) {
	resolve := s.ResolveForUse
	if environmentID == artifactruntime.DefaultEnvironmentID {
		resolve = s.ResolvePersonalForUse
	}
	snapshot, err := resolve(ctx, p, ResolveRequest{ArtifactKind: ArtifactKind(binding.Kind), ArtifactID: binding.ID, ArtifactVersion: binding.Version, WorkspaceID: workspaceID, TemplateVersion: binding.TemplateVersion, EnvironmentID: environmentID, UseID: useID})
	if err != nil {
		return artifactruntime.Configuration{}, err
	}
	configuration := artifactruntime.Configuration{Binding: artifactruntime.CloneBinding(binding), SnapshotID: snapshot.ID, Digest: snapshot.Digest, Content: append(json.RawMessage(nil), snapshot.RenderedContent...)}
	configuration.Binding.TemplateVersion = snapshot.TemplateVersion
	if binding.Kind == "mcp" {
		configuration.Content, configuration.MCPGateway, err = s.prepareRuntimeMCP(ctx, p, workspaceID, snapshot.EnvironmentID, binding, snapshot.TemplateVersion, configuration.Content, managedScope)
		if err != nil {
			return artifactruntime.Configuration{}, err
		}
	}
	return configuration, nil
}
