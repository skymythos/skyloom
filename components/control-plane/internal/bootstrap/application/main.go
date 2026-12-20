package application

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	flowplanner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning"
	planningstore "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning/store"
	remotetask "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/orchestration"
	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/toolchain"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	sandboxcatalog "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/catalog"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	sandboxruntime "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

type controlPlaneAuthenticator interface {
	Middleware(http.Handler) http.Handler
	LoginHandler() http.Handler
	LogoutHandler() http.Handler
}

type connectorTaskAccess func(context.Context, string, string, string) error

type roleAgentConversationGate struct{ chat *workspaceagent.Application }

func (gate roleAgentConversationGate) AuthorizeRoleAgentConversation(ctx context.Context, principal identity.Principal, workspaceID, conversationID string) error {
	if gate.chat == nil {
		return collaboration.ErrAgentUnavailable
	}
	err := gate.chat.AuthorizeRoleAgentConversation(ctx, principal, workspaceID, conversationID)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, workspaceagent.ErrForbidden), errors.Is(err, workspaceagent.ErrWorkspaceMismatch), errors.Is(err, workspaceagent.ErrCapabilityUnavailable):
		return collaboration.ErrForbidden
	case errors.Is(err, workspaceagent.ErrNotFound):
		return collaboration.ErrNotFound
	default:
		return err
	}
}

type repositoryCloneCredentialResolver struct{ registry *gitconnector.Registry }

func (resolver repositoryCloneCredentialResolver) ResolveRepositoryBinding(ctx context.Context, principal identity.Principal, input api.RepositoryBinding) (api.RepositoryBinding, error) {
	remote, err := resolver.registry.ResolveRemoteRepository(identity.WithPrincipal(ctx, principal), input.ConnectorID, input.RepositoryURL)
	if err != nil {
		if errors.Is(err, gitconnector.ErrRemoteUnavailable) {
			return api.RepositoryBinding{}, workspaceagent.ErrCapabilityUnavailable
		}
		if errors.Is(err, gitconnector.ErrInvalid) {
			return api.RepositoryBinding{}, workspaceagent.ErrInvalid
		}
		return api.RepositoryBinding{}, workspaceagent.ErrForbidden
	}
	return api.RepositoryBinding{ConnectorID: remote.ConnectorID, RepositoryURL: remote.CloneURL, Provider: string(remote.Provider), FullName: remote.FullName, DirectoryName: input.DirectoryName}, nil
}

func (resolver repositoryCloneCredentialResolver) ResolveRepositoryCloneCredential(ctx context.Context, userID, repositoryURL, connectorID string) (conversationworkspace.RepositoryCloneCredential, error) {
	credential, err := resolver.registry.ResolveForClone(ctx, userID, repositoryURL, connectorID)
	if errors.Is(err, gitconnector.ErrNotFound) && connectorID == "" {
		return conversationworkspace.RepositoryCloneCredential{}, nil
	}
	if errors.Is(err, gitconnector.ErrSecretUnavailable) || errors.Is(err, gitconnector.ErrNotFound) || errors.Is(err, gitconnector.ErrRemoteUnauthorized) {
		return conversationworkspace.RepositoryCloneCredential{}, conversationworkspace.ErrCloneAuthentication
	}
	if err != nil {
		return conversationworkspace.RepositoryCloneCredential{}, conversationworkspace.ErrInvalid
	}
	if credential.Anonymous {
		return conversationworkspace.RepositoryCloneCredential{}, nil
	}
	username := "oauth2"
	if credential.Provider == gitconnector.ProviderGitHub {
		username = "x-access-token"
	}
	return conversationworkspace.RepositoryCloneCredential{Username: username, Token: credential.Secret}, nil
}

func (f connectorTaskAccess) AuthorizeConnectorRead(ctx context.Context, taskID, userID, workspaceID string) error {
	return f(ctx, taskID, userID, workspaceID)
}

func uniquePlanningAssetReferences(values []flowplanner.PlanningAssetReference) []flowplanner.PlanningAssetReference {
	seen := make(map[string]struct{}, len(values))
	result := make([]flowplanner.PlanningAssetReference, 0, len(values))
	for _, value := range values {
		key := string(value.Kind) + "\x00" + value.Name + "\x00" + value.Version + "\x00" + value.Digest
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		result = append(result, value)
	}
	return result
}

// StartupError 保留旧入口的启动失败退出码；调用方在清理完成后退出进程。
type StartupError int

func (e StartupError) Error() string { return "Control Plane startup failed" }
func (e StartupError) ExitCode() int { return int(e) }

// migrateForStartup 执行一次启动迁移。skipMigrations 为 true 时（一次性升级命令）跳过。
func migrateForStartup(skipMigrations bool, migrate func(context.Context) error) error {
	if skipMigrations {
		return nil
	}
	return migrate(context.Background())
}

type readinessChecker interface {
	Ready(context.Context) error
}

func runtimeReadinessHandler(checker readinessChecker) http.HandlerFunc {
	return func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		if checker == nil || checker.Ready(request.Context()) != nil {
			writer.WriteHeader(http.StatusServiceUnavailable)
			_, _ = writer.Write([]byte("{\"status\":\"unavailable\"}\n"))
			return
		}
		_, _ = writer.Write([]byte("{\"status\":\"ready\"}\n"))
	}
}

func validateExecutionMode(mode string) error {
	if strings.TrimSpace(mode) != "kubernetes" {
		return fmt.Errorf("execution mode %q is unsupported; local fake/opencode modes were removed, use kubernetes Runner V1", mode)
	}
	return nil
}

func existingTaskFlowSnapshot(ctx context.Context, registry planningstore.GeneratedStore, workspaceID, taskID string, revision uint64) (flowplanner.Snapshot, bool, error) {
	generated, err := registry.GetGenerated(ctx, workspaceID, taskID, revision)
	if errors.Is(err, planningstore.ErrNotFound) {
		return flowplanner.Snapshot{}, false, nil
	}
	if err != nil {
		return flowplanner.Snapshot{}, false, err
	}
	return generated.Snapshot, true, nil
}

func autoApproveTaskFlowSnapshot(ctx context.Context, registry planningstore.GeneratedStore, snapshot flowplanner.Snapshot) (bool, error) {
	// 智能编排方案默认批准。使用持久化版本和摘要进行 CAS，保留旧快照及审批审计。
	generated, err := registry.ApproveGenerated(ctx, planningstore.ApproveRequest{
		WorkspaceID:    snapshot.WorkspaceID,
		TaskID:         snapshot.TaskID,
		Revision:       snapshot.Revision,
		ExpectedSHA256: snapshot.SHA256,
		ApprovedBy:     "system:flow-auto-approve",
	})
	if err != nil {
		return false, err
	}
	return generated.Approved && generated.Snapshot.SHA256 == snapshot.SHA256, nil
}

func defaultToolchainBaseline(runnerImage, platform string) ([]toolchain.Release, toolchain.SourceProfile, error) {
	_, digest, err := splitDigestPinnedImage(runnerImage)
	if err != nil {
		return nil, toolchain.SourceProfile{}, err
	}
	javaPath := func(version string) map[string]string {
		return map[string]string{
			"JAVA_HOME": "/opt/java/jdk-" + version,
			"PATH":      "/opt/java/jdk-" + version + "/bin:/opt/maven/bin:/opt/gradle/bin:/usr/local/cargo/bin:/usr/local/go/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
		}
	}
	releaseID := func(base string) string { return base + "-" + strings.TrimPrefix(digest, "sha256:")[:12] }
	releases := []toolchain.Release{
		{ID: releaseID("java-17-0-19"), Kind: toolchain.Java, Version: "17.0.19", Platform: platform, RunnerImageDigest: digest, Activation: javaPath("17")},
		{ID: releaseID("java-25-0-3"), Kind: toolchain.Java, Version: "25.0.3", Platform: platform, RunnerImageDigest: digest, Activation: javaPath("25")},
		{ID: releaseID("java-21-0-11"), Kind: toolchain.Java, Version: "21.0.11", Platform: platform, RunnerImageDigest: digest, Activation: javaPath("21")},
		{ID: releaseID("go-1-26-5"), Kind: toolchain.Go, Version: "1.26.5", Platform: platform, RunnerImageDigest: digest},
		{ID: releaseID("rust-1-89-0"), Kind: toolchain.Rust, Version: "1.89.0", Platform: platform, RunnerImageDigest: digest},
		{ID: releaseID("python-3-13-15"), Kind: toolchain.Python, Version: "3.13.15", Platform: platform, RunnerImageDigest: digest},
		{ID: releaseID("nodejs-24-19-0"), Kind: toolchain.NodeJS, Version: "24.19.0", Platform: platform, RunnerImageDigest: digest},
		{ID: releaseID("maven-3-9-11"), Kind: toolchain.Maven, Version: "3.9.11", Platform: platform, RunnerImageDigest: digest},
		{ID: releaseID("gradle-9-0-0"), Kind: toolchain.Gradle, Version: "9.0.0", Platform: platform, RunnerImageDigest: digest},
	}
	profile := toolchain.SourceProfile{ID: "public-oss", Name: "Public open-source defaults", PublicFallback: true, Endpoints: map[toolchain.Kind]string{
		toolchain.Java: "https://repo.maven.apache.org/maven2", toolchain.Maven: "https://repo.maven.apache.org/maven2", toolchain.Gradle: "https://repo.maven.apache.org/maven2",
		toolchain.Go: "https://proxy.golang.org", toolchain.Rust: "https://index.crates.io", toolchain.Python: "https://pypi.org/simple", toolchain.NodeJS: "https://registry.npmjs.org",
	}}
	return releases, profile, nil
}

func mapValues(values map[string]string) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	result := make([]string, 0, len(keys))
	for _, key := range keys {
		result = append(result, values[key])
	}
	return result
}

func uniqueStrings(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	result := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if _, exists := seen[value]; exists {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	sort.Strings(result)
	return result
}

func personalMemoryTaskSnapshot(value personalmemory.Snapshot) remotetask.PersonalMemorySnapshot {
	snapshot := remotetask.PersonalMemorySnapshot{SnapshotID: value.ID, SHA256: value.SHA256, RecallEventID: value.RecallEventID, Paused: value.Paused, WorkflowLearningPaused: value.WorkflowLearningPaused, Summary: value.Summary, Entries: make([]remotetask.PersonalMemoryEntrySnapshot, 0, len(value.Entries))}
	if value.Profile != nil {
		snapshot.Profile = &remotetask.PersonalAgentProfileSnapshot{ProfileID: value.Profile.ProfileID, Revision: value.Profile.Revision, Name: value.Profile.Name, Role: value.Profile.Role, BehaviorInstructions: value.Profile.BehaviorInstructions, LongTermGoals: append([]string{}, value.Profile.LongTermGoals...)}
	}
	for _, entry := range value.Entries {
		snapshot.Entries = append(snapshot.Entries, remotetask.PersonalMemoryEntrySnapshot{MemoryID: entry.MemoryID, Revision: entry.Revision, Layer: string(entry.Layer), Category: string(entry.Category), Title: entry.Title, Content: entry.Content, SourceKind: entry.Source.Kind, SourceLabel: entry.Source.Label, SourceURI: entry.Source.URI, Reason: entry.Reason})
	}
	return snapshot
}

// larkBootstrapConfiguration only treats Lark credentials as a request to seed
// the managed connector. FUSION_PUBLIC_BASE_URL is shared by other features,
// so a public Control Plane URL alone must not enable Lark bootstrap.
func larkBootstrapConfiguration(appID, appSecret, publicBaseURL string) (bool, error) {
	appID = strings.TrimSpace(appID)
	appSecret = strings.TrimSpace(appSecret)
	publicBaseURL = strings.TrimSpace(publicBaseURL)
	if appID == "" && appSecret == "" {
		return false, nil
	}
	if appID == "" || appSecret == "" || publicBaseURL == "" {
		return true, errors.New("app id, app secret and public base URL must be configured together")
	}
	return true, nil
}

func parseOptionalRequirementSources(raw string) ([]string, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	seen := make(map[string]bool)
	sources := make([]string, 0, 2)
	for _, value := range strings.Split(raw, ",") {
		id := strings.ToLower(strings.TrimSpace(value))
		if id != "lark" && id != "feishu" && id != "slack" {
			return nil, fmt.Errorf("unsupported requirement source %q; allowed values are lark, feishu and slack", value)
		}
		if !seen[id] {
			sources = append(sources, id)
			seen[id] = true
		}
	}
	return sources, nil
}

func splitDigestPinnedImage(image string) (string, string, error) {
	trimmed := strings.TrimSpace(image)
	separator := strings.LastIndex(trimmed, "@")
	if separator <= 0 || !sandboxruntime.DigestPinnedImage(trimmed) {
		return "", "", errors.New("runner image must be pinned by sha256 digest")
	}
	return trimmed[:separator], trimmed[separator+1:], nil
}

func builtinMountedInstanceID() string { return "fusion-agent-sandbox-local" }

func builtinSandboxCatalogBaseline(reference, digest, platform string) (sandboxcatalog.ProviderDefinition, sandboxcatalog.ProviderInstance, sandboxcatalog.TemplateRelease) {
	const providerID = sandboxcatalog.PersistentWorkspaceProviderID
	features := []sandboxcatalog.Feature{{Name: "bootstrap", Version: 1}, {Name: "lifecycle", Version: 1}, {Name: "runner-access", Version: 1}, {Name: "secret-lease", Version: 1}}
	definition := sandboxcatalog.ProviderDefinition{ID: providerID, Name: "Kubernetes Agent Sandbox", ProtocolVersions: []string{sandboxcatalog.ProtocolVersion}, Features: features, ArtifactKinds: []sandboxcatalog.ArtifactKind{sandboxcatalog.ArtifactOCIImage}, Platforms: []string{platform}}
	instance := sandboxcatalog.ProviderInstance{ID: builtinMountedInstanceID(), Name: definition.Name, ProviderID: providerID, Endpoint: sandboxcatalog.PersistentWorkspaceEndpoint, ProtocolVersions: definition.ProtocolVersions, Features: features, ArtifactKinds: definition.ArtifactKinds, Platforms: definition.Platforms, RunnerAccessModes: []sandboxcatalog.RunnerAccessMode{sandboxcatalog.RunnerAccessRelay}, State: sandboxcatalog.InstanceEnabled, Capacity: sandboxcatalog.CapacityAvailable}
	template := sandboxcatalog.TemplateRelease{ID: providerID + "-runner", Version: builtinSandboxTemplateVersion(reference, digest, platform), ProviderID: providerID, Artifact: sandboxcatalog.RuntimeArtifactRef{Kind: sandboxcatalog.ArtifactOCIImage, Reference: reference, Digest: digest, Platform: platform}, Platforms: []string{platform}, RequiredFeatures: features}
	return definition, instance, template
}
