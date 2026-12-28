package skybotcapabilities

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/textproto"
	"sort"
	"strings"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/mcpgateway"
	environmentconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpstdio"
	skillbundle "github.com/SkyMythos-ai/fusion-harness/libraries/platform/capabilitybundle"
	"github.com/google/uuid"
)

func (s *Service) lookupSource(ctx context.Context, principal identity.Principal, kind, id, workspaceHint string) (resolvedSource, error) {
	if s.assets != nil {
		src, found, err := s.lookupAssetSource(ctx, principal, kind, id, workspaceHint)
		if err != nil {
			return resolvedSource{}, err
		}
		if found {
			return src, nil
		}
	}
	if s.capabilities != nil && workspaceHint != "" && principal.CanAccessWorkspace(workspaceHint) {
		return s.lookupCapabilitySource(ctx, principal, kind, id, workspaceHint)
	}
	return resolvedSource{}, ErrNotFound
}

func (s *Service) lookupAssetSource(ctx context.Context, principal identity.Principal, kind, id, workspaceHint string) (resolvedSource, bool, error) {
	if !isUUID(id) {
		return resolvedSource{}, false, nil
	}
	asset, err := s.assets.GetActive(ctx, principal, id)
	if err != nil {
		if errors.Is(err, assetlibrary.ErrNotFound) || errors.Is(err, assetlibrary.ErrInvalid) {
			return resolvedSource{}, false, nil
		}
		return resolvedSource{}, false, mapSourceLookupError(err)
	}
	if string(asset.Kind) != kind {
		return resolvedSource{}, false, ErrNotFound
	}
	src := resolvedSource{
		id: asset.ID, kind: kind, sourceType: SourceAsset,
		name: asset.Name, displayName: asset.DisplayName,
		description: extractAssetDescription(asset),
		scope:       string(asset.Scope), originWorkspaceID: asset.MaintenanceWorkspaceID,
		version: asset.LatestVersion,
	}
	if kind != KindSkill || isReservedSkillName(asset.Name) {
		return src, true, nil
	}
	ws := effectiveWorkspaceHint(principal, workspaceHint, asset.MaintenanceWorkspaceID)
	if asset.LatestVersion == "" || ws == "" {
		return resolvedSource{}, false, ErrNotFound
	}
	bundle, bundleErr := s.assets.GetInstallableSkillBundle(ctx, principal, capabilityregistry.ReleaseBundleRequest{
		WorkspaceID: ws, CapabilityID: asset.ID, Version: asset.LatestVersion,
	})
	if bundleErr != nil {
		return resolvedSource{}, false, mapSourceLookupError(bundleErr)
	}
	src.skillBundle = &bundle
	return src, true, nil
}

func (s *Service) lookupCapabilitySource(ctx context.Context, principal identity.Principal, kind, id, workspaceHint string) (resolvedSource, error) {
	caps, err := s.capabilities.List(ctx, principal, capabilityregistry.ListRequest{WorkspaceID: workspaceHint, Kind: capabilityregistry.Kind(kind)})
	if err != nil {
		return resolvedSource{}, mapSourceLookupError(err)
	}
	for _, item := range caps {
		if item.ID != id {
			continue
		}
		return s.buildCapabilitySource(ctx, principal, kind, workspaceHint, item)
	}
	return resolvedSource{}, ErrNotFound
}

func (s *Service) buildCapabilitySource(ctx context.Context, principal identity.Principal, kind, workspaceHint string, item capabilityregistry.Capability) (resolvedSource, error) {
	display := item.DisplayName
	if display == "" {
		display = item.Name
	}
	version := latestCapabilityVersion(item)
	desc := strings.TrimSpace(item.Tags["description"])
	if desc == "" {
		desc = strings.TrimSpace(item.Tags["summary"])
	}
	src := resolvedSource{
		id: item.ID, kind: kind, sourceType: SourceCapability,
		name: item.Name, displayName: display,
		description: desc,
		scope:       string(item.Scope), originWorkspaceID: item.WorkspaceID,
		version: version,
	}
	if kind != KindSkill {
		return src, nil
	}
	if version == "" {
		return resolvedSource{}, ErrNotFound
	}
	bundle, bundleErr := s.capabilities.GetInstallableSkillBundle(ctx, principal, capabilityregistry.ReleaseBundleRequest{
		WorkspaceID: workspaceHint, CapabilityID: item.ID, Version: version,
	})
	if bundleErr != nil {
		return resolvedSource{}, mapSourceLookupError(bundleErr)
	}
	src.skillBundle = &bundle
	return src, nil
}

func latestCapabilityVersion(item capabilityregistry.Capability) string {
	if v := item.Tags["preview"]; v != "" {
		return v
	}
	if v := item.Tags["latest"]; v != "" {
		return v
	}
	if len(item.Releases) > 0 {
		return item.Releases[len(item.Releases)-1].Version
	}
	return ""
}

func (s *Service) readOnlySyncStatus(ctx context.Context, principal identity.Principal, resolution RuntimeResolution) (string, string) {
	if s.sandbox == nil {
		return SyncNoSandbox, ""
	}
	status, state, err := s.sandbox.ReconcileStatus(ctx, principal)
	if state != "" {
		msg := ""
		if err != nil {
			msg = err.Error()
		}
		return state, msg
	}
	if status.Revision == resolution.Revision && status.AppliedDigest == resolution.DesiredDigest && status.Status == artifactruntime.InstallationInstalled {
		return SyncSynced, ""
	}
	if resolution.Revision == 0 && len(resolution.Items) == 0 && status.Revision == 0 {
		return SyncSynced, ""
	}
	return SyncPendingSandbox, ""
}

func (s *Service) syncSandboxIfRunning(ctx context.Context, principal identity.Principal, resolution RuntimeResolution) (string, string) {
	if s.sandbox == nil {
		return SyncNoSandbox, ""
	}
	status, state, err := s.sandbox.ReconcileArtifacts(ctx, principal, resolution.Reconcile)
	if state == SyncSynced {
		return SyncSynced, ""
	}
	if state == SyncNoSandbox || state == SyncPendingSandbox {
		return state, ""
	}
	if status.ErrorCode != "" {
		return SyncFailed, status.ErrorCode
	}
	if err != nil {
		return SyncFailed, err.Error()
	}
	return SyncFailed, "skybot_reconcile_failed"
}

func effectiveWorkspaceHint(principal identity.Principal, requested, origin string) string {
	if origin != "" && principal.CanAccessWorkspace(origin) {
		return origin
	}
	if requested != "" && principal.CanAccessWorkspace(requested) {
		return requested
	}
	if len(principal.WorkspaceIDs) > 0 {
		return principal.WorkspaceIDs[0]
	}
	return ""
}

func classifySourceError(err error) string {
	if errors.Is(err, assetlibrary.ErrForbidden) || errors.Is(err, capabilityregistry.ErrForbidden) || errors.Is(err, ErrForbidden) {
		return "workspace_access_revoked"
	}
	return "resource_unavailable"
}

func classifyMCPError(err error) (string, string) {
	if errors.Is(err, environmentconfig.ErrMissingKeys) {
		return StatusAuthRequired, "missing_personal_parameters"
	}
	var failure *mcpgateway.Failure
	if errors.As(err, &failure) && failure.Code == "authorization_required" {
		return StatusAuthRequired, "oauth_authorization_required"
	}
	if errors.Is(err, environmentconfig.ErrForbidden) || errors.Is(err, environmentconfig.ErrNotFound) {
		return StatusUnavailable, "resource_unavailable"
	}
	return StatusDegraded, "mcp_configuration_error"
}

func marshalSkillFiles(files []skillbundle.File) (json.RawMessage, error) {
	type encodedFile struct {
		Path          string `json:"path"`
		ContentBase64 string `json:"contentBase64"`
		Mode          uint32 `json:"mode"`
	}
	items := make([]encodedFile, 0, len(files))
	for _, file := range files {
		if file.Mode.IsDir() {
			continue
		}
		if !file.Mode.IsRegular() || file.Path == "" {
			return nil, ErrInvalid
		}
		mode := uint32(0o600)
		if file.Mode.Perm()&0o111 != 0 {
			mode = 0o700
		}
		items = append(items, encodedFile{Path: file.Path, ContentBase64: base64.StdEncoding.EncodeToString(file.Content), Mode: mode})
	}
	if len(items) == 0 {
		return nil, ErrInvalid
	}
	return json.Marshal(struct {
		Files []encodedFile `json:"files"`
	}{Files: items})
}

type mcpServerContent struct {
	Command string            `json:"command"`
	Args    []string          `json:"args"`
	Env     map[string]string `json:"env"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers"`
}

func toNativeMCPServer(canonicalName string, configuration artifactruntime.Configuration) (native.MCPServer, error) {
	var content struct {
		MCPServers map[string]mcpServerContent `json:"mcpServers"`
	}
	if json.Unmarshal(configuration.Content, &content) != nil || len(content.MCPServers) == 0 {
		return native.MCPServer{}, ErrInvalid
	}
	for rawName, value := range content.MCPServers {
		return buildNativeServerEntry(canonicalName, rawName, configuration, value)
	}
	return native.MCPServer{}, ErrInvalid
}

func buildNativeServerEntry(canonicalName, rawName string, configuration artifactruntime.Configuration, value mcpServerContent) (native.MCPServer, error) {
	name := canonicalName
	if name == "" {
		name = rawName
	}
	if name == "" || (value.URL == "" && value.Command == "") || len(value.Headers) > 32 {
		return native.MCPServer{}, ErrInvalid
	}
	server := native.MCPServer{
		Name:           name,
		URL:            value.URL,
		CapabilityID:   configuration.Binding.ID,
		ReleaseVersion: configuration.Binding.Version,
		CapabilityName: name,
	}
	if value.Command != "" {
		return buildStdioNativeServer(server, configuration.MCPGateway, value)
	}
	headers, err := canonicalHeaders(value.Headers)
	if err != nil {
		return native.MCPServer{}, err
	}
	server.Headers = headers
	return server, nil
}

func buildStdioNativeServer(server native.MCPServer, mcpGateway bool, value mcpServerContent) (native.MCPServer, error) {
	if mcpGateway || value.URL != "" || len(value.Headers) > 0 {
		return native.MCPServer{}, ErrInvalid
	}
	if err := mcpstdio.Validate(mcpstdio.Server{Command: value.Command, Args: value.Args, Env: value.Env}); err != nil {
		return native.MCPServer{}, ErrInvalid
	}
	server.Type, server.Command, server.Args, server.Env = "stdio", value.Command, value.Args, value.Env
	return server, nil
}

func canonicalHeaders(values map[string]string) ([]native.HTTPHeader, error) {
	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	headers := make([]native.HTTPHeader, 0, len(keys))
	seen := map[string]bool{}
	for _, k := range keys {
		canonical := textproto.CanonicalMIMEHeaderKey(k)
		if canonical == "" || strings.ContainsAny(k+values[k], "\r\n") || seen[canonical] {
			return nil, ErrInvalid
		}
		seen[canonical] = true
		headers = append(headers, native.HTTPHeader{Name: canonical, Value: values[k]})
	}
	return headers, nil
}

func isUUID(value string) bool {
	_, err := uuid.Parse(strings.TrimSpace(value))
	return err == nil
}

func mapSourceLookupError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, ErrNotFound), errors.Is(err, ErrForbidden), errors.Is(err, ErrInvalid), errors.Is(err, ErrUnavailable):
		return err
	case errors.Is(err, assetlibrary.ErrNotFound), errors.Is(err, capabilityregistry.ErrNotFound), errors.Is(err, capabilityregistry.ErrYanked), errors.Is(err, capabilityregistry.ErrBlobNotFound):
		return ErrNotFound
	case errors.Is(err, assetlibrary.ErrForbidden), errors.Is(err, capabilityregistry.ErrForbidden):
		return ErrForbidden
	case errors.Is(err, assetlibrary.ErrInvalid), errors.Is(err, capabilityregistry.ErrInvalid):
		return ErrInvalid
	case errors.Is(err, capabilityregistry.ErrCorruptedBundle):
		return ErrInvalidSkillBundle
	default:
		return err
	}
}
