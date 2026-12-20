package application

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	skillbundle "github.com/SkyMythos-ai/fusion-harness/libraries/platform/capabilitybundle"
)

type installationRuntimeResolver interface {
	ResolveRuntime(context.Context, identity.Principal, string, string, *artifactruntime.Selection) (artifactruntime.Payload, error)
}

type installableSkillBundleReader interface {
	GetInstallableSkillBundle(context.Context, identity.Principal, capabilityregistry.ReleaseBundleRequest) (capabilityregistry.InstallableSkillBundle, error)
}

// newArtifactInstallationResolver composes immutable Skill source with an
// optional configuration-template overlay. A source-only Skill deliberately
// has no environment snapshot: the published release SHA is its frozen source
// identity. MCP artifacts continue through the environment-config path and
// therefore always require a template version.
func newArtifactInstallationResolver(runtime installationRuntimeResolver, authorizer environmentconfig.Authorizer, skills installableSkillBundleReader) func(context.Context, identity.Principal, string, string, *artifactruntime.Selection) (artifactruntime.Payload, error) {
	return func(ctx context.Context, principal identity.Principal, workspaceID, useID string, selection *artifactruntime.Selection) (artifactruntime.Payload, error) {
		if runtime == nil || authorizer == nil || skills == nil || selection == nil || selection.EnvironmentID == "" || len(selection.Artifacts) == 0 || len(selection.Artifacts) > 32 {
			return artifactruntime.Payload{}, environmentconfig.ErrInvalid
		}

		templateBindings := make([]artifactruntime.Binding, 0, len(selection.Artifacts))
		sources := make(map[string]skillSourceConfiguration)
		seen := make(map[string]bool, len(selection.Artifacts))
		for _, binding := range selection.Artifacts {
			key := artifactBindingKey(binding)
			if seen[key] || binding.ID == "" || binding.Version == "" || (binding.Kind != "skill" && binding.Kind != "mcp") || (binding.Kind == "mcp" && binding.TemplateVersion == "") {
				return artifactruntime.Payload{}, environmentconfig.ErrInvalid
			}
			seen[key] = true
			if binding.Kind != "skill" {
				templateBindings = append(templateBindings, binding)
				continue
			}
			if err := authorizer.AuthorizeArtifact(ctx, principal, environmentconfig.ArtifactRef{Kind: environmentconfig.ArtifactSkill, ID: binding.ID, Version: binding.Version, WorkspaceID: workspaceID}, environmentconfig.ActionUse); err != nil {
				return artifactruntime.Payload{}, err
			}
			bundle, err := skills.GetInstallableSkillBundle(ctx, principal, capabilityregistry.ReleaseBundleRequest{WorkspaceID: workspaceID, CapabilityID: binding.ID, Version: binding.Version})
			if err != nil {
				return artifactruntime.Payload{}, installationSourceFailure(err)
			}
			content, err := marshalInstallableSkillSource(bundle.Files)
			if err != nil {
				return artifactruntime.Payload{}, err
			}
			sources[key] = skillSourceConfiguration{binding: binding, sourceDigest: bundle.SHA256, content: content}
			if binding.TemplateVersion != "" {
				templateBindings = append(templateBindings, binding)
			}
		}

		templates := map[string]artifactruntime.Configuration{}
		if len(templateBindings) > 0 {
			resolved, err := runtime.ResolveRuntime(ctx, principal, workspaceID, useID, &artifactruntime.Selection{EnvironmentID: selection.EnvironmentID, Artifacts: templateBindings})
			if err != nil {
				return artifactruntime.Payload{}, err
			}
			for _, configuration := range resolved.Configurations {
				templates[artifactBindingKey(configuration.Binding)] = configuration
			}
		}

		payload := artifactruntime.Payload{EnvironmentID: selection.EnvironmentID, Configurations: make([]artifactruntime.Configuration, 0, len(selection.Artifacts))}
		for _, binding := range selection.Artifacts {
			key := artifactBindingKey(binding)
			if source, ok := sources[key]; ok {
				content := source.content
				configuration := artifactruntime.Configuration{Binding: binding, SourceDigest: source.sourceDigest}
				if binding.TemplateVersion != "" {
					template, ok := templates[key]
					if !ok || template.SnapshotID == "" {
						return artifactruntime.Payload{}, environmentconfig.ErrInvalid
					}
					merged, err := mergeSkillTemplateWithSource(template.Content, source.content)
					if err != nil {
						return artifactruntime.Payload{}, err
					}
					content = merged
					configuration.SnapshotID = template.SnapshotID
				}
				configuration.Content = content
				configuration.Digest = artifactContentDigest(content)
				payload.Configurations = append(payload.Configurations, configuration)
				continue
			}
			configuration, ok := templates[key]
			if !ok {
				return artifactruntime.Payload{}, environmentconfig.ErrInvalid
			}
			payload.Configurations = append(payload.Configurations, configuration)
		}
		if _, err := artifactruntime.EncodeInstallationPayload(payload); err != nil {
			return artifactruntime.Payload{}, environmentconfig.ErrInvalid
		}
		return payload, nil
	}
}

type skillSourceConfiguration struct {
	binding      artifactruntime.Binding
	sourceDigest string
	content      json.RawMessage
}

type installationSkillFile struct {
	Path          string `json:"path"`
	ContentBase64 string `json:"contentBase64"`
	Mode          uint32 `json:"mode"`
}

func marshalInstallableSkillSource(files []skillbundle.File) (json.RawMessage, error) {
	items := make([]installationSkillFile, 0, len(files))
	for _, file := range files {
		if file.Mode.IsDir() {
			continue
		}
		if !file.Mode.IsRegular() || file.Path == "" {
			return nil, environmentconfig.ErrInvalid
		}
		mode := uint32(0o600)
		if file.Mode.Perm()&0o111 != 0 {
			mode = 0o700
		}
		items = append(items, installationSkillFile{Path: file.Path, ContentBase64: base64.StdEncoding.EncodeToString(file.Content), Mode: mode})
	}
	if len(items) == 0 {
		return nil, environmentconfig.ErrInvalid
	}
	encoded, err := json.Marshal(struct {
		Files []installationSkillFile `json:"files"`
	}{Files: items})
	if err != nil {
		return nil, fmt.Errorf("marshal immutable Skill source: %w", err)
	}
	return encoded, nil
}

// The published bundle is the base tree. An explicitly selected template may
// replace an existing path (including SKILL.md) and may add generated files;
// the source digest still identifies the immutable bundle from which that
// overlay started.
func mergeSkillTemplateWithSource(template, source json.RawMessage) (json.RawMessage, error) {
	templateFiles, err := skillFileObjects(template)
	if err != nil {
		return nil, err
	}
	sourceFiles, err := skillFileObjects(source)
	if err != nil {
		return nil, err
	}
	merged := make([]json.RawMessage, 0, len(templateFiles)+len(sourceFiles))
	paths := make(map[string]int, len(templateFiles)+len(sourceFiles))
	for _, file := range sourceFiles {
		path, err := skillFilePath(file)
		if err != nil {
			return nil, err
		}
		if _, exists := paths[path]; exists {
			return nil, environmentconfig.ErrInvalid
		}
		paths[path] = len(merged)
		merged = append(merged, file)
	}
	for _, file := range templateFiles {
		path, err := skillFilePath(file)
		if err != nil {
			return nil, err
		}
		if index, exists := paths[path]; exists {
			merged[index] = file
			continue
		}
		paths[path] = len(merged)
		merged = append(merged, file)
	}
	if _, exists := paths["SKILL.md"]; !exists {
		return nil, environmentconfig.ErrInvalid
	}
	encoded, err := json.Marshal(struct {
		Files []json.RawMessage `json:"files"`
	}{Files: merged})
	if err != nil {
		return nil, err
	}
	return encoded, nil
}

func installationSourceFailure(err error) error {
	switch {
	case errors.Is(err, capabilityregistry.ErrForbidden):
		return environmentconfig.ErrForbidden
	case errors.Is(err, capabilityregistry.ErrNotFound), errors.Is(err, capabilityregistry.ErrYanked):
		return environmentconfig.ErrNotFound
	case errors.Is(err, capabilityregistry.ErrInvalid):
		return environmentconfig.ErrInvalid
	default:
		return err
	}
}

func skillFileObjects(raw json.RawMessage) ([]json.RawMessage, error) {
	var document struct {
		Files []json.RawMessage `json:"files"`
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&document); err != nil || len(document.Files) == 0 {
		return nil, environmentconfig.ErrInvalid
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, environmentconfig.ErrInvalid
	}
	return document.Files, nil
}

func skillFilePath(raw json.RawMessage) (string, error) {
	var file struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal(raw, &file); err != nil || file.Path == "" {
		return "", environmentconfig.ErrInvalid
	}
	return file.Path, nil
}

func artifactBindingKey(binding artifactruntime.Binding) string {
	return binding.Kind + "\x00" + binding.ID + "\x00" + binding.Version
}

func artifactContentDigest(content json.RawMessage) string {
	digest := sha256.Sum256(content)
	return hex.EncodeToString(digest[:])
}
