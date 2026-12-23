package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	goruntime "runtime"
	"strings"
	"time"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	appknowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/knowledgesync"
	flowplanner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning"
	capabilityprovisioner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning/capabilityprovisioner"
	planningstore "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning/store"
	remotetask "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/orchestration"
	taskpolicy "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/policy"
	enterprise "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise/larkcli"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/toolchain"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/platformcli"
	sandboxsettings "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/settings"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/userstate"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	sandboxruntime "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

// 下面的接口只列出任务解析函数用到的方法，测试用假实现替换真实服务。
type capabilityBlobOpener interface {
	Open(context.Context, string) (io.ReadCloser, capabilityregistry.Blob, error)
}

type taskAccountDirectory interface {
	taskpolicy.PrincipalResolver
	taskpolicy.OrganizationGuard
	GetAccountProfile(context.Context, identity.Principal) (identity.AccountProfile, error)
}

type taskNotificationSink interface {
	CreateNotification(context.Context, userstate.CreateNotificationRequest) (userstate.Notification, error)
}

type taskRuntimeProfiles interface {
	ResolveWorkflow(context.Context, string) (sandboxsettings.Profile, error)
	ResolveAgents(context.Context, string) (sandboxsettings.Profile, error)
	RequireRunnableTaskCluster(context.Context, string) error
}

type taskToolchainCatalog interface {
	Bootstrap(context.Context, []toolchain.Release, toolchain.SourceProfile) error
	EnsureWorkspacePolicy(context.Context, string, []toolchain.Release, string) (toolchain.WorkspacePolicy, error)
	Resolve(context.Context, toolchain.ResolveRequest) (toolchain.Lock, error)
}

type taskRepositoryFiles interface {
	ReadFilesAtRevisionForTask(context.Context, gitconnector.ResolvedCredential, string, string, []string) (map[string][]byte, error)
}

type taskKnowledgeBase interface {
	QualityPolicy(context.Context, knowledge.Principal, string) (knowledge.QualityPolicy, error)
	BindTaskAccess(context.Context, *knowledge.TaskAccessSigner, knowledge.Principal, string, string, time.Duration, ...string) (knowledge.TaskBinding, error)
	RefreshTaskAccess(context.Context, *knowledge.TaskAccessSigner, knowledge.Principal, string, string, string, string, time.Duration, ...string) (knowledge.TaskBinding, error)
}

type taskArtifactConfiguration interface {
	ResolveRuntime(context.Context, identity.Principal, string, string, *artifactruntime.Selection) (artifactruntime.Payload, error)
}

type taskCapabilityProvisioner interface {
	Prepare(context.Context, identity.Principal, capabilityprovisioner.Request) (capabilityprovisioner.Result, error)
	PrepareFrozen(context.Context, identity.Principal, string, string, sandboxruntime.CapabilityLock) (capabilityprovisioner.Result, error)
}

// taskRuntimeResolvers 实现任务管理器在创建和运行 Task 时调用的解析函数。
type taskRuntimeResolvers struct {
	blobs                   capabilityBlobOpener
	accounts                taskAccountDirectory
	notifications           taskNotificationSink
	runtimes                taskRuntimeProfiles
	toolchains              taskToolchainCatalog
	repositories            taskRepositoryFiles
	knowledge               taskKnowledgeBase
	knowledgeSigner         *knowledge.TaskAccessSigner
	platformCLISigner       *platformcli.Signer
	artifacts               taskArtifactConfiguration
	capabilities            taskCapabilityProvisioner
	plans                   planningstore.GeneratedStore
	cli                     larkcli.CredentialService
	taskMountedID           string
	extraTaskClusterMounted func(string) bool
	onChildTaskTerminal     func(context.Context, remotetask.TaskTerminalNotification) error
}

func newTaskRuntimeResolvers(in executionInputs, sandboxes executionSandboxes, tasks taskServices) taskRuntimeResolvers {
	if tasks.capabilityProvisioner != nil {
		tasks.capabilityProvisioner.UseMarketplace(in.marketplaceAssetService, os.Getenv("FUSION_MCP_GATEWAY_URL"))
	}
	var onChildTerminal func(context.Context, remotetask.TaskTerminalNotification) error
	if in.managedE2B != nil {
		onChildTerminal = in.managedE2B.onChildTaskTerminal
	}
	return taskRuntimeResolvers{
		cli:   in.enterpriseConnectorService,
		blobs: in.capabilityBlobs, accounts: in.identityService, notifications: in.userStateService, runtimes: in.sandboxRuntimeService,
		toolchains: in.toolchainService, repositories: in.gitRegistry, knowledge: in.knowledgeBaseService, knowledgeSigner: tasks.knowledgeSigner, platformCLISigner: tasks.platformCLISigner,
		artifacts: in.environmentConfigService, capabilities: tasks.capabilityProvisioner, plans: in.planningRepository,
		taskMountedID: sandboxes.taskMountedID, extraTaskClusterMounted: sandboxes.extraTaskClusterMounted,
		onChildTaskTerminal: onChildTerminal,
	}
}

// attach 把解析函数写入任务管理器配置。
func (r taskRuntimeResolvers) attach(config *remotetask.Config) {
	config.NotifyTaskTerminal = r.notifyTaskTerminal
	config.ResolveTaskRuntimeForRequest = r.resolveTaskRuntime
	config.ResolveTaskToolchain = r.resolveTaskToolchain
	config.ResolveKnowledgeQualityHooks = r.resolveKnowledgeQualityHooks
	config.ResolveTaskKnowledge = r.resolveTaskKnowledge
	config.ResolveArtifactConfiguration = r.resolveArtifactConfiguration
	config.AuthorizeCreation = r.authorizeCreation
	config.AuthorizeTaskFlow = r.authorizeTaskFlow
	config.RefreshTaskCapabilities = r.refreshTaskCapabilities
	config.ResolveTaskCapabilities = r.resolveTaskCapabilities
	config.SignPlatformCLIToken = r.signPlatformCLIToken
}

// notifyTaskTerminal 在用户开启任务通知时，为结束的 Task 创建站内通知，并唤醒等待中的托管子任务。
func (r taskRuntimeResolvers) notifyTaskTerminal(ctx context.Context, event remotetask.TaskTerminalNotification) error {
	var wakeErr error
	if r.onChildTaskTerminal != nil {
		wakeErr = r.onChildTaskTerminal(ctx, event)
	}
	principal, resolveErr := r.accounts.ResolveActivePrincipal(ctx, event.OwnerUserID)
	if event.SourceKey != "" && errors.Is(resolveErr, identity.ErrNotFound) {
		return wakeErr
	}
	if resolveErr != nil {
		return errors.Join(wakeErr, resolveErr)
	}
	if !principal.CanAccessWorkspace(event.WorkspaceID) {
		return wakeErr
	}
	profile, profileErr := r.accounts.GetAccountProfile(ctx, principal)
	if profileErr != nil && event.SourceKey != "" {
		return errors.Join(wakeErr, profileErr)
	}
	if profileErr == nil && !profile.TaskNotifications {
		return wakeErr
	}
	kind, statusLabel := event.NotificationLabels()
	_, notifyErr := r.notifications.CreateNotification(ctx, userstate.CreateNotificationRequest{SourceKey: event.SourceKey, UserID: event.OwnerUserID, WorkspaceID: event.WorkspaceID, Kind: kind, Title: fmt.Sprintf("任务「%s」%s", event.Title, statusLabel), Detail: fmt.Sprintf("Task %s", event.TaskID), Link: fmt.Sprintf("/w/%s/tasks/%s", event.WorkspaceID, event.TaskID)})
	return errors.Join(wakeErr, notifyErr)
}

func (r taskRuntimeResolvers) resolveTaskRuntime(ctx context.Context, request remotetask.CreateRequest) (remotetask.RuntimeSelection, error) {
	return resolveRequestedTaskRuntimeWithClusters(ctx, request, r.taskMountedID, r.runtimes.ResolveWorkflow, r.runtimes.ResolveAgents, r.runtimes.RequireRunnableTaskCluster, r.extraTaskClusterMounted)
}

// resolveTaskToolchain 为 Task 的仓库版本解析 Toolchain 锁。企业依赖源需要凭据或 CA 时拒绝，因为租约提供方还没有配置。
func (r taskRuntimeResolvers) resolveTaskToolchain(ctx context.Context, request remotetask.CreateRequest, credential gitconnector.ResolvedCredential, repositoryURL, revision string, runtime remotetask.RuntimeSelection) (toolchain.Lock, error) {
	releases, profile, baselineErr := defaultToolchainBaseline(runtime.RunnerImage, "linux/"+goruntime.GOARCH)
	if baselineErr != nil {
		return toolchain.Lock{}, baselineErr
	}
	if bootstrapErr := r.toolchains.Bootstrap(ctx, releases, profile); bootstrapErr != nil {
		return toolchain.Lock{}, bootstrapErr
	}
	if _, policyErr := r.toolchains.EnsureWorkspacePolicy(ctx, request.WorkspaceID, releases, profile.ID); policyErr != nil {
		return toolchain.Lock{}, policyErr
	}
	files, readErr := r.repositories.ReadFilesAtRevisionForTask(ctx, credential, repositoryURL, revision, toolchain.RequirementPaths)
	if readErr != nil {
		return toolchain.Lock{}, readErr
	}
	_, digest, digestErr := splitDigestPinnedImage(runtime.RunnerImage)
	if digestErr != nil {
		return toolchain.Lock{}, digestErr
	}
	lock, resolveErr := r.toolchains.Resolve(ctx, toolchain.ResolveRequest{WorkspaceID: request.WorkspaceID, RepositoryRevision: revision, Platform: "linux/" + goruntime.GOARCH, RunnerImageDigest: digest, Files: files})
	if resolveErr == nil && (lock.SourceProfile.CredentialRef != "" || lock.SourceProfile.CARef != "") {
		return toolchain.Lock{}, errors.New("enterprise dependency source credential/CA lease provider is not configured")
	}
	return lock, resolveErr
}

// resolveKnowledgeQualityHooks 返回工作空间启用的知识质量 hook，只保留 WorkNode 完成和出错两个阶段。
func (r taskRuntimeResolvers) resolveKnowledgeQualityHooks(ctx context.Context, workspaceID string) ([]executionmanifest.RuntimeHook, error) {
	principal, ok := identity.PrincipalFromContext(ctx)
	if !ok {
		return nil, knowledge.ErrForbidden
	}
	policy, err := r.knowledge.QualityPolicy(ctx, appknowledge.TaskPrincipal(principal), workspaceID)
	if err != nil {
		return nil, err
	}
	if !policy.Enabled {
		return nil, nil
	}
	hooks := []executionmanifest.RuntimeHook{}
	for _, hook := range policy.Hooks {
		if hook.Enabled && (hook.Phase == "worknode.complete" || hook.Phase == "worknode.error") {
			hooks = append(hooks, executionmanifest.RuntimeHook{Name: "knowledge-quality", Version: "1.0.0", Phase: hook.Phase, Enabled: true, FailurePolicy: "continue", Timeout: remotetask.DefaultKnowledgeQualityHookTimeout})
		}
	}
	return hooks, nil
}

// resolveTaskKnowledge 为 Task 绑定或刷新知识库访问令牌。没有项目时用工作空间作为范围。
func (r taskRuntimeResolvers) resolveTaskKnowledge(ctx context.Context, request remotetask.CreateRequest, taskID string) (remotetask.KnowledgeResolution, error) {
	principal, exists := identity.PrincipalFromContext(ctx)
	if !exists || principal.SubjectID != request.CreatedByUserID {
		return remotetask.KnowledgeResolution{}, knowledge.ErrForbidden
	}
	var binding knowledge.TaskBinding
	var err error
	if request.KnowledgeSnapshotID == "" {
		binding, err = r.knowledge.BindTaskAccess(ctx, r.knowledgeSigner, appknowledge.TaskPrincipal(principal), taskID, request.WorkspaceID, 30*24*time.Hour, request.KnowledgeBaseIDs...)
	} else {
		binding, err = r.knowledge.RefreshTaskAccess(ctx, r.knowledgeSigner, appknowledge.TaskPrincipal(principal), taskID, request.WorkspaceID, request.KnowledgeSnapshotID, request.KnowledgeSnapshotSHA256, 30*24*time.Hour, request.KnowledgeBaseIDs...)
	}
	scopeID := request.ProjectID
	if strings.TrimSpace(scopeID) == "" {
		scopeID = request.WorkspaceID
	}
	var qualityPolicyRaw []byte
	if binding.QualityPolicy != nil {
		qualityPolicyRaw, _ = json.Marshal(binding.QualityPolicy)
	}
	res := remotetask.KnowledgeResolution{
		ProjectID:        scopeID,
		SnapshotID:       binding.PolicyID,
		SnapshotSHA256:   binding.SHA256,
		AccessToken:      binding.AccessToken,
		OrganizationID:   binding.OrganizationID,
		KnowledgeBaseIDs: binding.KnowledgeBaseIDs,
		QualityPolicyRaw: qualityPolicyRaw,
	}
	if err == nil && r.platformCLISigner != nil {
		cliToken, signErr := r.signPlatformCLIToken(ctx, request, taskID, 0, res)
		if signErr != nil {
			return remotetask.KnowledgeResolution{}, signErr
		}
		res.AccessToken = cliToken
	}
	return res, err
}

func (r taskRuntimeResolvers) signPlatformCLIToken(
	ctx context.Context,
	request remotetask.CreateRequest,
	taskID string,
	runtimeGeneration int,
	resolvedKnowledge remotetask.KnowledgeResolution,
) (string, error) {
	if r.platformCLISigner == nil {
		return "", nil
	}
	var qp *knowledge.QualityPolicy
	if len(resolvedKnowledge.QualityPolicyRaw) > 0 {
		var parsed knowledge.QualityPolicy
		if json.Unmarshal(resolvedKnowledge.QualityPolicyRaw, &parsed) == nil {
			qp = &parsed
		}
	}
	claims := platformcli.Claims{
		SubjectID:         request.CreatedByUserID,
		OrganizationID:    resolvedKnowledge.OrganizationID,
		WorkspaceID:       request.WorkspaceID,
		ScopeKind:         platformcli.ScopeTask,
		ExecutionID:       taskID,
		RuntimeGeneration: runtimeGeneration,
		ProjectID:         request.ProjectID,
		KnowledgePolicyID: resolvedKnowledge.SnapshotID,
		KnowledgeBaseIDs:  resolvedKnowledge.KnowledgeBaseIDs,
		QualityPolicy:     qp,
	}
	if claims.OrganizationID == "" {
		if principal, ok := identity.PrincipalFromContext(ctx); ok {
			claims.OrganizationID = appknowledge.TaskPrincipal(principal).OrganizationForWorkspace(request.WorkspaceID)
		}
	}
	return r.platformCLISigner.Sign(claims, 30*24*time.Hour)
}

func (r taskRuntimeResolvers) resolveArtifactConfiguration(ctx context.Context, request remotetask.CreateRequest, taskID string, selection artifactruntime.Selection) (artifactruntime.Payload, error) {
	principal, exists := identity.PrincipalFromContext(ctx)
	if !exists || principal.SubjectID != request.CreatedByUserID || !principal.CanAccessWorkspace(request.WorkspaceID) {
		return artifactruntime.Payload{}, identity.ErrAuthenticationFailed
	}
	return r.artifacts.ResolveRuntime(ctx, principal, request.WorkspaceID, taskID, &selection)
}

func (r taskRuntimeResolvers) authorizeCreation(ctx context.Context, request remotetask.CreateRequest) (context.Context, error) {
	authorized, err := (taskpolicy.AccessAuthorizer{Principals: r.accounts, Organizations: r.accounts}).Authorize(ctx, request.CreatedByUserID, request.WorkspaceID)
	if err != nil || request.LarkConnectionID == "" {
		return authorized, err
	}
	selected := request.LarkConnectionID
	if selected != strings.TrimSpace(selected) || len(selected) > 256 || strings.ContainsAny(selected, "\x00\r\n") {
		return nil, taskpolicy.ErrForbidden
	}
	principal, ok := identity.PrincipalFromContext(authorized)
	if !ok {
		return nil, taskpolicy.ErrForbidden
	}
	if err := larkcli.ValidateSelection(authorized, r.cli, principal, request.WorkspaceID, selected); err != nil {
		if errors.Is(err, enterprise.ErrForbidden) {
			return nil, taskpolicy.ErrForbidden
		}
		return nil, err
	}
	return authorized, nil
}

func (r taskRuntimeResolvers) authorizeTaskFlow(ctx context.Context, snapshot flowplanner.Snapshot) (bool, error) {
	return autoApproveTaskFlowSnapshot(ctx, r.plans, snapshot)
}

func (r taskRuntimeResolvers) refreshTaskCapabilities(ctx context.Context, request remotetask.CreateRequest, taskID string, frozen sandboxruntime.CapabilityLock) (remotetask.CapabilityResolution, error) {
	principal, exists := identity.PrincipalFromContext(ctx)
	if !exists || principal.SubjectID != request.CreatedByUserID {
		return remotetask.CapabilityResolution{}, capabilityregistry.ErrForbidden
	}
	resolved, err := r.capabilities.PrepareFrozen(ctx, principal, request.WorkspaceID, taskID, frozen)
	if err != nil {
		return remotetask.CapabilityResolution{}, err
	}
	return remotetask.CapabilityResolution{Lock: resolved.Lock, DownloadToken: resolved.DownloadToken, DownloadExpiresAt: resolved.DownloadExpiresAt, MCPSecrets: resolved.MCPSecrets}, nil
}

func (r taskRuntimeResolvers) resolveTaskCapabilities(ctx context.Context, request remotetask.CreateRequest, taskID string) (remotetask.CapabilityResolution, error) {
	principal, exists := identity.PrincipalFromContext(ctx)
	if !exists || principal.SubjectID != request.CreatedByUserID {
		return remotetask.CapabilityResolution{}, capabilityregistry.ErrForbidden
	}
	resolved, err := r.capabilities.Prepare(ctx, principal, capabilityprovisioner.Request{TaskID: taskID, WorkspaceID: request.WorkspaceID, FlowID: request.FlowID, FlowVersion: request.FlowVersion, FrozenFlow: request.FrozenFlow, ArtifactConfiguration: request.ArtifactConfiguration})
	if err != nil {
		return remotetask.CapabilityResolution{}, err
	}
	return remotetask.CapabilityResolution{Lock: resolved.Lock, DownloadToken: resolved.DownloadToken, DownloadExpiresAt: resolved.DownloadExpiresAt, MCPSecrets: resolved.MCPSecrets}, nil
}
