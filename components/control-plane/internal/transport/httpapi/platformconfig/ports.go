package platformconfighttp

import (
	"context"
	"net/http"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	customconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/custom"
	connectordefinition "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/definition"
	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/toolchain"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	knowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	distillationconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/distillationconfig"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	modelpolicy "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/policy"
	sandboxcatalog "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/catalog"
	sandboxsettings "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/settings"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/skybotpersonal"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/userstate"
)

type LLMGateway interface {
	EmbeddingOptions(context.Context) (llmgateway.EmbeddingGatewayOptions, error)
	SaveEmbeddingConnection(context.Context, llmgateway.SaveEmbeddingConnectionRequest) (llmgateway.EmbeddingConnectionResult, error)
	DiscoverEmbeddingModels(context.Context, llmgateway.DiscoverModelsRequest) ([]llmgateway.DiscoveredModel, error)
	ListAvailable(context.Context) ([]llmgateway.AvailableGateway, error)
	ListPersonalProviderGateways(context.Context, string) ([]llmgateway.AvailableGateway, error)
	DefaultModelReference(context.Context) (llmgateway.ModelRef, error)
	ListAdmin(context.Context) ([]llmgateway.Gateway, error)
	GetAdmin(context.Context, string) (llmgateway.Gateway, error)
	SaveActivatedModels(context.Context, llmgateway.SaveRequest) (llmgateway.Gateway, error)
	KeyManagementStatus(context.Context, string) (llmgateway.KeyManagementStatus, error)
	VerifyKeyManagement(context.Context, llmgateway.KeyManagementRequest) (llmgateway.KeyManagementStatus, error)
	SaveKeyManagement(context.Context, llmgateway.KeyManagementRequest) (llmgateway.KeyManagementStatus, error)
	Delete(context.Context, llmgateway.DeleteGatewayRequest) error
	ListEmbeddingAdmin(context.Context) ([]llmgateway.Gateway, error)
	GetEmbeddingAdmin(context.Context, string) (llmgateway.Gateway, error)
	SaveEmbedding(context.Context, llmgateway.SaveRequest) (llmgateway.Gateway, error)
	StatusCurrent(context.Context, string) ([]llmgateway.CredentialStatus, error)
	StatusPersonalModelKeys(context.Context) ([]llmgateway.CredentialStatus, error)
	SetPersonalModelKey(context.Context, llmgateway.SetCredentialRequest) (llmgateway.CredentialStatus, error)
	DeletePersonalModelKey(context.Context, llmgateway.DeleteCredentialRequest) (llmgateway.CredentialStatus, error)
	SetPlatform(context.Context, llmgateway.SetPlatformCredentialRequest) (llmgateway.PlatformCredentialStatus, error)
	StatusPlatform(context.Context, string) ([]llmgateway.PlatformCredentialStatus, error)
	DeletePlatform(context.Context, llmgateway.DeletePlatformCredentialRequest) (llmgateway.PlatformCredentialStatus, error)
	SetEmbeddingPlatform(context.Context, llmgateway.SetPlatformCredentialRequest) (llmgateway.PlatformCredentialStatus, error)
	StatusEmbeddingPlatform(context.Context, string) ([]llmgateway.PlatformCredentialStatus, error)
	DeleteEmbeddingPlatform(context.Context, llmgateway.DeletePlatformCredentialRequest) (llmgateway.PlatformCredentialStatus, error)
	SetWorkspace(context.Context, llmgateway.SetWorkspaceCredentialRequest) (llmgateway.WorkspaceCredentialStatus, error)
	StatusWorkspace(context.Context, string, string) ([]llmgateway.WorkspaceCredentialStatus, error)
	DeleteWorkspace(context.Context, llmgateway.DeleteWorkspaceCredentialRequest) (llmgateway.WorkspaceCredentialStatus, error)
	DiscoverModels(context.Context, llmgateway.DiscoverModelsRequest) ([]llmgateway.DiscoveredModel, error)
	ProbeEmbedding(context.Context, llmgateway.ProbeEmbeddingRequest) (llmgateway.EmbeddingProbeResult, error)
	GetPlatformAgentModel(context.Context) (llmgateway.PlatformAgentModelSelection, error)
	SelectPlatformAgentModel(context.Context, llmgateway.SelectPlatformAgentModelRequest) (llmgateway.PlatformAgentModelSelection, error)
	ListDeveloperAgentCLIProfiles(context.Context) ([]llmgateway.DeveloperAgentCLIProfile, error)
	ConfigureDeveloperAgentCLIProfile(context.Context, llmgateway.ConfigureDeveloperAgentCLIProfileRequest) (llmgateway.DeveloperAgentCLIProfile, error)
}

type GitConnector interface {
	ListAvailable(context.Context) ([]gitconnector.AvailableConnector, error)
	ListRemoteRepositories(context.Context, string) ([]gitconnector.RemoteRepository, error)
	ListRemoteBranches(context.Context, string, string) ([]gitconnector.RemoteBranch, error)
	GetRemoteIssue(context.Context, string, string) (gitconnector.RemoteIssue, error)
	ListAdmin(context.Context) ([]gitconnector.Connector, error)
	Save(context.Context, gitconnector.SaveRequest) (gitconnector.Connector, error)
	StatusCurrent(context.Context, string) ([]gitconnector.CredentialStatus, error)
	DeleteCurrent(context.Context, gitconnector.DeleteCredentialRequest) (gitconnector.CredentialStatus, error)
	SetWorkspace(context.Context, gitconnector.SetWorkspaceCredentialRequest) (gitconnector.WorkspaceCredentialStatus, error)
	StatusWorkspace(context.Context, string, string) ([]gitconnector.WorkspaceCredentialStatus, error)
	DeleteWorkspace(context.Context, gitconnector.DeleteWorkspaceCredentialRequest) (gitconnector.WorkspaceCredentialStatus, error)
}

type EnterpriseConnector interface {
	ListProviderConfigs(context.Context, enterpriseconnector.Principal, string) ([]enterpriseconnector.ProviderConfig, error)
	SaveProviderConfig(context.Context, enterpriseconnector.Principal, enterpriseconnector.SaveProviderConfigRequest) (enterpriseconnector.ProviderConfig, error)
	ActivateProvider(context.Context, enterpriseconnector.Principal, enterpriseconnector.ActivateProviderRequest) (enterpriseconnector.OrganizationIMPolicy, error)
	BeginContentGrant(context.Context, enterpriseconnector.Principal, enterpriseconnector.BeginContentGrantRequest) (enterpriseconnector.AuthorizationRedirect, error)
	ListConnections(context.Context, enterpriseconnector.Principal, string) ([]enterpriseconnector.ContentConnection, error)
	RevokeConnection(context.Context, enterpriseconnector.Principal, string) error
	SyncURL(context.Context, enterpriseconnector.Principal, enterpriseconnector.SyncURLRequest) (enterpriseconnector.SyncResult, error)
	VerifyProviderCredentials(context.Context, enterpriseconnector.Principal, enterpriseconnector.VerifyProviderCredentialsRequest) (enterpriseconnector.VerifiedTenant, error)
}

// MessageChannels reports the in-process bot long connection held for an
// organization's message-enabled provider. Authorization is decided by the
// handler through EnterpriseConnector before this port is consulted.
type MessageChannels interface {
	MessageChannelStatus(context.Context, string) imgateway.ChannelStatus
}

type SandboxRuntime interface {
	Get(context.Context, iam.Principal, string) (sandboxsettings.Catalog, error)
	Options(context.Context, iam.Principal, string) (sandboxsettings.Catalog, error)
	Save(context.Context, iam.Principal, sandboxsettings.SaveRequest) (sandboxsettings.Catalog, error)
}

type SandboxCatalog interface {
	ListDefinitions(context.Context, iam.Principal) ([]sandboxcatalog.ProviderDefinition, error)
	ListInstances(context.Context, iam.Principal) ([]sandboxcatalog.ProviderInstance, error)
	SaveInstance(context.Context, iam.Principal, sandboxcatalog.SaveInstanceRequest) (sandboxcatalog.ProviderInstance, error)
}

type Toolchains interface {
	PublishRelease(context.Context, iam.Principal, toolchain.PublishReleaseRequest) (toolchain.Release, error)
	ListSourceProfiles(context.Context, iam.Principal) ([]toolchain.SourceProfile, error)
	SaveSourceProfile(context.Context, iam.Principal, toolchain.SaveSourceProfileRequest) (toolchain.SourceProfile, error)
	GetPolicy(context.Context, iam.Principal, string) (toolchain.WorkspacePolicy, error)
	SavePolicy(context.Context, iam.Principal, toolchain.SavePolicyRequest) (toolchain.WorkspacePolicy, error)
}

type KnowledgeConfiguration interface {
	ListPlatformModels(context.Context, knowledge.Principal) ([]knowledge.PlatformModel, error)
	SavePlatformModel(context.Context, knowledge.Principal, knowledge.SavePlatformModelRequest) (knowledge.PlatformModel, error)
	GetOrganizationRuntime(context.Context, knowledge.Principal, string) (knowledge.OrganizationRuntimeBinding, error)
	ConfigureOrganizationRuntime(context.Context, knowledge.Principal, knowledge.ConfigureOrganizationRuntimeRequest) (knowledge.OrganizationRuntimeBinding, error)
}

type UserState interface {
	ListResourceStates(context.Context, iam.Principal, string, string) ([]userstate.ResourceState, error)
	SaveResourceState(context.Context, iam.Principal, userstate.SaveResourceStateRequest) (userstate.ResourceState, error)
	ListNotifications(context.Context, iam.Principal, string) ([]userstate.Notification, error)
	MarkNotificationsRead(context.Context, iam.Principal, string, []string) error
}

type ModelPolicies interface {
	GetDefault(context.Context, iam.Principal, string) (modelpolicy.ModelPurposeSelection, error)
	SelectDefault(context.Context, iam.Principal, modelpolicy.SelectWorkspaceAgentModelRequest) (modelpolicy.ModelPurposeSelection, error)
	ListModelPolicies(context.Context, iam.Principal, string) ([]modelpolicy.ModelPolicy, error)
	SaveModelPolicy(context.Context, iam.Principal, modelpolicy.SaveModelPolicyRequest) (modelpolicy.ModelPolicy, error)
}

type ConnectorDefinitions interface {
	ListConnectorDefinitions(context.Context, iam.Principal, string) ([]connectordefinition.ConnectorDefinition, error)
	SaveConnectorDefinition(context.Context, iam.Principal, connectordefinition.SaveConnectorDefinitionRequest) (connectordefinition.ConnectorDefinition, error)
	DeleteConnectorDefinition(context.Context, iam.Principal, string, string, uint64) error
}

type TaskModelAuthorizer interface {
	AuthorizeTaskModel(context.Context, iam.Principal, string, string, string) error
}

// MemoryDistillation is the platform-owned configuration surface for the
// asynchronous personal-memory distillation worker.
type MemoryDistillation interface {
	Get(context.Context, iam.Principal) (distillationconfig.Overview, error)
	Save(context.Context, iam.Principal, distillationconfig.SaveRequest) (distillationconfig.Overview, error)
}

type SkybotPersonalSettings interface {
	PlatformSettings(context.Context) (skybotpersonal.Settings, error)
	SavePlatformSettings(context.Context, bool, uint64) (skybotpersonal.Settings, error)
}

type AssistantRuntimeSettings interface {
	Get(context.Context, iam.Principal) (workspaceagent.RuntimeSettings, error)
	Save(context.Context, iam.Principal, workspaceagent.SaveRuntimeSettingsRequest) (workspaceagent.RuntimeSettings, error)
}

type Config struct {
	BrowserSession           func(context.Context, *http.Request) (iam.Principal, bool)
	LLMGateways              LLMGateway
	GitConnectors            GitConnector
	OnGitOAuthAuthorized     func(gitconnector.OAuthOutcome)
	CustomConnectors         customconnector.Service
	Enterprise               EnterpriseConnector
	SandboxRuntime           SandboxRuntime
	SandboxCatalog           SandboxCatalog
	Toolchains               Toolchains
	Knowledge                KnowledgeConfiguration
	UserState                UserState
	ModelPolicies            ModelPolicies
	ConnectorDefinitions     ConnectorDefinitions
	Models                   TaskModelAuthorizer
	SkybotPersonal           SkybotPersonalSettings
	AssistantRuntimeSettings AssistantRuntimeSettings
	MemoryDistillation       MemoryDistillation
	MessageChannels          MessageChannels
}
