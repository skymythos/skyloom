package application

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	goruntime "runtime"
	"slices"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/managedrunner"
	remotetask "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/orchestration"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	runnerclient "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/client"
	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	sandboxcatalog "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/catalog"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/e2bpool"
	sandboxruntime "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func (rt *managedE2BRuntime) bootstrapCatalog(in executionInputs) error {
	if in.sandboxCatalogService == nil || in.sandboxRuntimeService == nil {
		return nil
	}
	profile, err := in.sandboxRuntimeService.ResolveCatalog(defaultContext(in.ctx))
	if err != nil {
		return failStartup(2, "resolve Sandbox Runtime Profile for E2B catalog", err)
	}
	platform := "linux/" + goruntime.GOARCH
	features := e2bCatalogFeatures()
	rt.catalogDef = sandboxcatalog.ProviderDefinition{
		ID: e2bProviderID, Name: "Standard E2B Sandbox", ProtocolVersions: []string{sandboxcatalog.ProtocolVersion},
		Features: features, ArtifactKinds: []sandboxcatalog.ArtifactKind{sandboxcatalog.ArtifactOCIImage}, Platforms: []string{platform},
	}
	rt.catalogInstances = make(map[string]sandboxcatalog.ProviderInstance, len(rt.cfg.clusters))
	template, pinned := e2bCatalogTemplate(profile.Workflow.Image, platform, features)
	if err := rt.bootstrapStaticClusters(in, platform, template, pinned); err != nil {
		return err
	}
	if pinned && usesBuiltinAgentSandbox(in) {
		rt.setBaseMountedIDs(builtinMountedInstanceID())
	}
	return nil
}

func e2bCatalogFeatures() []sandboxcatalog.Feature {
	return []sandboxcatalog.Feature{{Name: "bootstrap", Version: 1}, {Name: "lifecycle", Version: 1}, {Name: "runner-access", Version: 1}}
}

func e2bCatalogTemplate(image, platform string, features []sandboxcatalog.Feature) (sandboxcatalog.TemplateRelease, bool) {
	reference, digest, pinned := digestPinnedRunnerImage(image)
	if !pinned {
		return sandboxcatalog.TemplateRelease{}, false
	}
	return sandboxcatalog.TemplateRelease{
		ID: "e2b-runner", Version: builtinSandboxTemplateVersion(reference, digest, platform), ProviderID: e2bProviderID,
		Artifact:  sandboxcatalog.RuntimeArtifactRef{Kind: sandboxcatalog.ArtifactOCIImage, Reference: reference, Digest: digest, Platform: platform},
		Platforms: []string{platform}, RequiredFeatures: features,
	}, true
}

func (rt *managedE2BRuntime) bootstrapStaticClusters(in executionInputs, platform string, template sandboxcatalog.TemplateRelease, pinned bool) error {
	for _, cluster := range rt.cfg.clusters {
		instance := sandboxcatalog.ProviderInstance{
			ID: cluster.ClusterID, Name: "E2B Cluster " + cluster.ClusterID, ProviderID: e2bProviderID,
			Endpoint: "builtin://e2b/" + cluster.ClusterID, ProtocolVersions: rt.catalogDef.ProtocolVersions,
			Features: rt.catalogDef.Features, ArtifactKinds: rt.catalogDef.ArtifactKinds, Platforms: []string{platform},
			RunnerAccessModes: []sandboxcatalog.RunnerAccessMode{sandboxcatalog.RunnerAccessDirect},
			State:             sandboxcatalog.InstanceEnabled, Capacity: sandboxcatalog.CapacityAvailable,
			E2BConfig: e2bCatalogConfigFromCluster(cluster),
		}
		rt.catalogInstances[cluster.ClusterID] = instance
		if !pinned {
			continue
		}
		if err := in.sandboxCatalogService.Bootstrap(defaultContext(in.ctx), rt.catalogDef, instance, template, nil); err != nil {
			return failStartup(2, "bootstrap E2B Sandbox catalog", err)
		}
	}
	return nil
}

func usesBuiltinAgentSandbox(in executionInputs) bool {
	return in.developmentProviderMode == "agent-sandbox"
}

func e2bCatalogConfigFromCluster(cluster e2bpool.ClusterConfig) *sandboxcatalog.E2BClusterConfig {
	cfg := sandboxcatalog.E2BClusterConfig{
		SandboxDomain:                 strings.TrimSpace(cluster.ClientConfig.SandboxDomain),
		DataProxyAddr:                 strings.TrimSpace(cluster.ClientConfig.DataProxyAddr),
		DataScheme:                    strings.ToLower(strings.TrimSpace(cluster.ClientConfig.DataScheme)),
		DefaultTemplate:               strings.TrimSpace(cluster.DefaultTemplate),
		SupportsPauseResume:           cluster.ClientConfig.Capabilities.SupportsPauseResume,
		SupportsTemplateBuildV2:       cluster.ClientConfig.Capabilities.SupportsTemplateBuildV2,
		SupportsEgressHeaderInjection: cluster.ClientConfig.Capabilities.SupportsEgressHeaderInjection,
		IsolationRuntime:              strings.TrimSpace(cluster.ClientConfig.Capabilities.IsolationRuntime),
	}
	if cfg == (sandboxcatalog.E2BClusterConfig{}) {
		return nil
	}
	return &cfg
}

func (rt *managedE2BRuntime) setBaseMountedIDs(ids ...string) {
	rt.mountedSyncMu.Lock()
	defer rt.mountedSyncMu.Unlock()
	filtered := make([]string, 0, len(ids))
	for _, id := range ids {
		if trimmed := strings.TrimSpace(id); trimmed != "" && !slices.Contains(filtered, trimmed) {
			filtered = append(filtered, trimmed)
		}
	}
	rt.baseMountedIDs = filtered
}

func (rt *managedE2BRuntime) syncAllMountedFacts(ctx context.Context, catalogSvc *sandboxcatalog.Service) error {
	if rt == nil || catalogSvc == nil {
		return nil
	}
	rt.mountedSyncMu.Lock()
	defer rt.mountedSyncMu.Unlock()
	merged := make([]string, 0, len(rt.baseMountedIDs)+4)
	for _, id := range append(append([]string(nil), rt.baseMountedIDs...), rt.clusterIDs()...) {
		if id != "" && !slices.Contains(merged, id) {
			merged = append(merged, id)
		}
	}
	if len(merged) == 0 {
		return nil
	}
	return catalogSvc.NoteConnectionFacts(ctx, merged)
}

func (rt *managedE2BRuntime) onClustersChanged(in executionInputs) func(context.Context, []string) {
	if in.sandboxCatalogService == nil {
		return nil
	}
	return func(ctx context.Context, _ []string) {
		if err := rt.syncAllMountedFacts(ctx, in.sandboxCatalogService); err != nil {
			slog.Warn("sync mounted E2B cluster connection facts", "error", err)
		}
	}
}

func (rt *managedE2BRuntime) clusterIDs() []string {
	clusters := rt.pool.ListClusters()
	ids := make([]string, 0, len(clusters))
	for _, c := range clusters {
		ids = append(ids, c.ClusterID)
	}
	return ids
}

func (rt *managedE2BRuntime) lookupMountedInstance(ctx context.Context, catalogSvc *sandboxcatalog.Service, instanceID string) (sandboxcatalog.ProviderInstance, error) {
	id := strings.TrimSpace(instanceID)
	if id == "" || !rt.pool.HasCluster(id) {
		return sandboxcatalog.ProviderInstance{}, fmt.Errorf("%w: E2B cluster %q not mounted", sandboxcatalog.ErrNoMatch, instanceID)
	}
	if inst, ok := rt.catalogInstances[id]; ok {
		return inst, nil
	}
	if catalogSvc == nil {
		return sandboxcatalog.ProviderInstance{}, fmt.Errorf("%w: E2B cluster %q not in catalog", sandboxcatalog.ErrNoMatch, instanceID)
	}
	instances, err := catalogSvc.ListInstancesInternal(ctx)
	if err != nil {
		return sandboxcatalog.ProviderInstance{}, err
	}
	for _, inst := range instances {
		if inst.ID == id && inst.ProviderID == e2bProviderID {
			return inst, nil
		}
	}
	return sandboxcatalog.ProviderInstance{}, fmt.Errorf("%w: E2B cluster %q not found in catalog", sandboxcatalog.ErrNoMatch, instanceID)
}

func (rt *managedE2BRuntime) resolveSandbox(in executionInputs) remotetask.SandboxResolver {
	return func(ctx context.Context, request sandboxcatalog.MatchRequest, runtime remotetask.RuntimeSelection) (sandboxcatalog.Selection, error) {
		instance, err := rt.lookupMountedInstance(ctx, in.sandboxCatalogService, request.InstanceID)
		if err != nil {
			return sandboxcatalog.Selection{}, err
		}
		runtimeReference, runtimeDigest, runtimeErr := splitDigestPinnedImage(runtime.RunnerImage)
		if runtimeErr != nil {
			return sandboxcatalog.Selection{}, runtimeErr
		}
		template := sandboxcatalog.TemplateRelease{
			ID: "e2b-runner", Version: builtinSandboxTemplateVersion(runtimeReference, runtimeDigest, request.Platform), ProviderID: e2bProviderID,
			Artifact:  sandboxcatalog.RuntimeArtifactRef{Kind: sandboxcatalog.ArtifactOCIImage, Reference: runtimeReference, Digest: runtimeDigest, Platform: request.Platform},
			Platforms: []string{request.Platform}, RequiredFeatures: rt.catalogDef.Features,
		}
		if err := in.sandboxCatalogService.Bootstrap(ctx, rt.catalogDef, instance, template, []string{request.WorkspaceID}); err != nil {
			return sandboxcatalog.Selection{}, err
		}
		selection, err := in.sandboxCatalogService.ResolveConfiguredRuntime(ctx, request, sandboxcatalog.TemplateRef{ID: template.ID, Version: template.Version})
		if err != nil {
			return sandboxcatalog.Selection{}, err
		}
		if !rt.pool.HasCluster(selection.InstanceID) {
			return sandboxcatalog.Selection{}, fmt.Errorf("%w: selected E2B cluster %q is not mounted", sandboxcatalog.ErrNoMatch, selection.InstanceID)
		}
		return selection, nil
	}
}

func usesManagedE2BRunner(handle sandboxruntime.Handle, access sandboxruntime.RunnerAccess) bool {
	if handle.ProviderID != e2bProviderID || access.Mode != sandboxruntime.RunnerAccessDirect {
		return false
	}
	_, _, ok := managedrunner.ParseEndpoint(access.Endpoint)
	return ok
}

func (rt *managedE2BRuntime) dialRunnerAccess(in executionInputs) remotetask.RunnerAccessDialer {
	return func(access sandboxruntime.RunnerAccess, token string) (runnerport.Client, error) {
		if err := access.Validate(); err != nil {
			return nil, err
		}
		if clusterID, sandboxID, ok := managedrunner.ParseEndpoint(access.Endpoint); ok {
			return managedrunner.NewClient(managedrunner.ClientConfig{
				Pool:            rt.pool,
				Orchestrator:    rt.orch,
				ClusterID:       clusterID,
				SandboxID:       sandboxID,
				PublishMR:       rt.publishMergeRequest(in),
				ResolveModelKey: os.Getenv,
				SelfPeerURL:     rt.selfPeerURL,
				LivePeerToken:   rt.livePeerToken,
			})
		}
		options := make([]runnerclient.V1Option, 0, 1)
		if access.Mode == sandboxruntime.RunnerAccessRelay {
			options = append(options, runnerclient.WithV1RouteID(access.RouteID))
		}
		return runnerclient.NewV1(access.Endpoint, token, options...)
	}
}

func (rt *managedE2BRuntime) publishMergeRequest(in executionInputs) managedrunner.MergeRequestPublisher {
	return func(ctx context.Context, workspaceID, taskID, branch, headSHA string, publish runnerport.PublishConfig) (runnerport.MergeRequest, error) {
		if in.gitRegistry == nil {
			return runnerport.MergeRequest{}, errors.New("git registry is unavailable")
		}
		rec, err := rt.orch.GetRun(ctx, workspaceID, taskID)
		if err != nil {
			return runnerport.MergeRequest{}, err
		}
		if rec.Spec.Git == nil || strings.TrimSpace(rec.Spec.Git.RepositoryURL) == "" {
			return runnerport.MergeRequest{}, errors.New("task repository URL is required to publish merge request")
		}
		baseBranch := firstNonEmptyValue(rec.Spec.Git.BaseBranch, "main")
		cred, err := resolveTaskGitCredential(ctx, in.gitRegistry, rec.Spec.Git.RepositoryURL, publish)
		if err != nil {
			return runnerport.MergeRequest{}, err
		}
		state, err := in.gitRegistry.CreateMergeRequest(ctx, cred, gitconnector.MergeRequestPublication{
			RepositoryURL: rec.Spec.Git.RepositoryURL, Branch: branch, BaseBranch: baseBranch,
			Head: headSHA, Title: fmt.Sprintf("SkyMythos Task %s", taskID), Body: fmt.Sprintf("Published branch `%s` at commit `%s`.", branch, headSHA),
		})
		if err != nil {
			return runnerport.MergeRequest{}, err
		}
		return runnerport.MergeRequest{Provider: string(state.Provider), Branch: branch, URL: state.URL, Number: state.Number}, nil
	}
}

func resolveTaskGitCredential(ctx context.Context, registry *gitconnector.Registry, repoURL string, publish runnerport.PublishConfig) (gitconnector.ResolvedCredential, error) {
	if principal, ok := identity.PrincipalFromContext(ctx); ok && strings.TrimSpace(principal.SubjectID) != "" {
		if resolved, err := registry.ResolveForTask(ctx, principal.SubjectID, repoURL, nil); err == nil {
			return resolved, nil
		}
	}
	if strings.TrimSpace(publish.GitToken) == "" {
		return gitconnector.ResolvedCredential{}, errors.New("git publish credential is unavailable")
	}
	parsed, err := url.Parse(strings.TrimSpace(repoURL))
	if err != nil || parsed.Host == "" {
		return gitconnector.ResolvedCredential{}, errors.New("invalid repository URL")
	}
	authority := parsed.Host
	if parsed.Port() == "" && parsed.Scheme == "https" {
		authority = parsed.Hostname() + ":443"
	}
	return gitconnector.ResolvedCredential{
		Selection: gitconnector.Selection{
			Provider:            gitconnector.Provider(publish.Provider),
			RepositoryAuthority: authority,
		},
		BaseURL:    parsed.Scheme + "://" + parsed.Host,
		APIBaseURL: publish.APIBaseURL,
		Secret:     publish.GitToken,
	}, nil
}
