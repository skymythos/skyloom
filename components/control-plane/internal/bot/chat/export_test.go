package workspaceagent

import (
	"context"
	"encoding/json"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/conversationpg"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/localconnector"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	observabilityrun "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/observability/run"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	agentconversationv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	repositoryclonev1 "github.com/SkyMythos-ai/fusion-harness/contracts/repositoryclone/v1"
	userquestionv1 "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/clibroker"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"
	observability "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
	sandboxdiagnostic "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
	"github.com/jackc/pgx/v5/pgxpool"
	jsonschema "github.com/santhosh-tekuri/jsonschema/v6"
	"sync"
	"time"
)

const (
	AssistantPageContextEnd           = assistantPageContextEnd
	AssistantPageContextStart         = assistantPageContextStart
	CollaborationReceiptHistoryPrefix = collaborationReceiptHistoryPrefix
	EmployeeDescriptionMaxRunes       = employeeDescriptionMaxRunes
	EmployeeDraftResourceKind         = employeeDraftResourceKind
	EmployeeNameMaxRunes              = employeeNameMaxRunes
	EmployeeResourceKind              = employeeResourceKind
	HostedHistoryContextUsageSQL      = hostedHistoryContextUsageSQL
	HostedHistoryCursorSQL            = hostedHistoryCursorSQL
	HostedHistoryPageBytes            = hostedHistoryPageBytes
	HostedHistoryUsageEventsSQL       = hostedHistoryUsageEventsSQL
	KnowledgeUsageReportName          = knowledgeUsageReportName
	MaxChannelBotDisplayNameRunes     = maxChannelBotDisplayNameRunes
	MaxQueryToolOutputBytes           = maxQueryToolOutputBytes
	MessageReferenceMaxBytes          = messageReferenceMaxBytes
	PlatformAssistantDelegateToolName = platformAssistantDelegateToolName
	PredictionAnthropicDefaultLimit   = predictionAnthropicDefaultLimit
	PrepareWorkflowInputSchema        = prepareWorkflowInputSchema
	ProjectExecutionThreadRolePrompt  = projectExecutionThreadRolePrompt
	ProjectNonCoordinatorRolePrompt   = projectNonCoordinatorRolePrompt
	ProjectThreadPrompt               = projectThreadPrompt
	ProjectThreadRoutingPrompt        = projectThreadRoutingPrompt
	ProjectThreadSummaryPrompt        = projectThreadSummaryPrompt
	SandboxDiagnosticEvent            = sandboxDiagnosticEvent
	SandboxDiagnosticToolName         = sandboxDiagnosticToolName
	SkybotScheduleResourceKind        = skybotScheduleResourceKind
	TurnColumns                       = turnColumns
	WakeIntakeCanceled                = wakeIntakeCanceled
	WakeIntakeFailed                  = wakeIntakeFailed
	WakeIntakeHandedOff               = wakeIntakeHandedOff
	WakeIntakeHandingOff              = wakeIntakeHandingOff
	WakeIntakePending                 = wakeIntakePending
	WorkspaceWideRetrievalScopeID     = workspaceWideRetrievalScopeID
)

type (
	AssistantConversationList        = assistantConversationList
	AssistantDelegationRecorder      = assistantDelegationRecorder
	AssistantFallbackCapabilities    = assistantFallbackCapabilities
	ComposerPredictions              = composerPredictions
	DesignEventTracker               = designEventTracker
	DispatchRecordForTest            = dispatchRecord
	DispatchRepositoryError          = dispatchRepositoryError
	DispatchTurnBinding              = dispatchTurnBinding
	DispatchTurnBindingKey           = dispatchTurnBindingKey
	ExecutionReceipt                 = executionReceipt
	GroupMemoryInput                 = groupMemoryInput
	InboxRead                        = inboxRead
	LocalActionModeSettingsReader    = localActionModeSettingsReader
	LocalConnectorTurnContext        = localConnectorTurnContext
	LocalQuestionWaiter              = localQuestionWaiter
	LocalUserQuestionStore           = localUserQuestionStore
	MainInputContextKey              = mainInputContextKey
	MainTurnStopContextKey           = mainTurnStopContextKey
	NativeSessionTelemetry           = nativeSessionTelemetry
	NativeThreadLoopResolver         = nativeThreadLoopResolver
	PersonalChat                     = personalChat
	PgEventHub                       = pgEventHub
	PgListenConn                     = pgListenConn
	PlanEntry                        = planEntry
	PlanExecution                    = planExecution
	PlanExecutionState               = planExecutionState
	PredictionEntry                  = predictionEntry
	PredictionKey                    = predictionKey
	ProjectMutationScope             = projectMutationScope
	ProjectRepository                = projectRepository
	ProjectRepositoryToolResult      = projectRepositoryToolResult
	ProjectRuntimeCatalogEntry       = projectRuntimeCatalogEntry
	ProjectRuntimeCatalogResult      = projectRuntimeCatalogResult
	ProjectThreadScope               = projectThreadScope
	ProjectWorkContext               = projectWorkContext
	ProjectWorkMessageChunk          = projectWorkMessageChunk
	ProjectWorkRecallArguments       = projectWorkRecallArguments
	ProjectWorkReference             = projectWorkReference
	ProjectWorkSummary               = projectWorkSummary
	ProjectWorkbenchRepository       = projectWorkbenchRepository
	RegisteredQueryTool              = registeredQueryTool
	RepositoryCloneRecord            = repositoryCloneRecord
	RunnerDispatchClaimKey           = runnerDispatchClaimKey
	RunnerDispatchRegistry           = runnerDispatchRegistry
	RuntimeMCPCall                   = runtimeMCPCall
	RuntimeMCPProjection             = runtimeMCPProjection
	SandboxDiagnosticInput           = sandboxDiagnosticInput
	SandboxDiagnosticReceipt         = sandboxDiagnosticReceipt
	SandboxSubscriptionStatus        = sandboxSubscriptionStatus
	Scanner                          = scanner
	ScopedSandboxDiagnosticDelegator = scopedSandboxDiagnosticDelegator
	SessionAuthorizationScope        = sessionAuthorizationScope
	SessionInteractionGate           = sessionInteractionGate
	SessionInteractionKey            = sessionInteractionKey
	SessionToolProfile               = sessionToolProfile
	SkybotScheduleEventEmitter       = skybotScheduleEventEmitter
	SkybotScheduleToolScope          = skybotScheduleToolScope
	SlimCachedThread                 = slimCachedThread
	ThreadPublicationEvents          = threadPublicationEvents
	ToolActivityObserver             = toolActivityObserver
	ToolActivityWriter               = toolActivityWriter
	UserThreadContinuationKey        = userThreadContinuationKey
	WakeIntakeRecord                 = wakeIntakeRecord
	WakeIntakeStatus                 = wakeIntakeStatus
	WakeIntakeStorage                = wakeIntakeStorage
	WorkbenchCycleEvent              = workbenchCycleEvent
	WorkbenchRecord                  = workbenchRecord
	WorkbenchTarget                  = workbenchTarget
)

var (
	DevelopmentToolProfile                  = developmentToolProfile
	ErrWorkbenchSourceRegression            = errWorkbenchSourceRegression
	MigrationFiles                          = migrationFiles
	AcceptedActionModeForTest               = acceptedActionMode
	AddWorkbenchCycleEvent                  = addWorkbenchCycleEvent
	AddWorkbenchDuration                    = addWorkbenchDuration
	AgentSessionFailureMessage              = agentSessionFailureMessage
	AllowsConversationProtocolChange        = allowsConversationProtocolChange
	AppendWorkspaceReferences               = appendWorkspaceReferences
	AssistantAutomationAuthoringPrompt      = assistantAutomationAuthoringPrompt
	AssistantDelegationFailure              = assistantDelegationFailure
	AssistantDelegationHistory              = assistantDelegationHistory
	AssistantDelegationReceipts             = assistantDelegationReceipts
	AssistantErrorCode                      = assistantErrorCode
	AssistantFailureDetails                 = assistantFailureDetails
	AssistantMessageBody                    = assistantMessageBody
	AssistantRuntimeFailureCode             = assistantRuntimeFailureCode
	AuthoringRuntimeBudget                  = authoringRuntimeBudget
	BindMainInputConfiguration              = bindMainInputConfiguration
	BindSandboxDiagnosticTarget             = bindSandboxDiagnosticTarget
	BoundedRuntimeHistory                   = boundedRuntimeHistory
	BuildWakeIntakeRecord                   = buildWakeIntakeRecord
	BuiltinEmployeeObservations             = builtinEmployeeObservations
	CallLocalConversation                   = callLocalConversation
	CanBeLegacyProjectMain                  = canBeLegacyProjectMain
	CanceledWakeResult                      = canceledWakeResult
	CheckProjectWriteTx                     = checkProjectWriteTx
	ClassifyWakeFailure                     = classifyWakeFailure
	CloneInstructionsForTest                = cloneInstructions
	CollaborationContinuation               = collaborationContinuation
	CollaborationContinuationBatchID        = collaborationContinuationBatchID
	ContentJSON                             = contentJSON
	ConvertLocal                            = convertLocal
	CoordinatorCommand                      = coordinatorCommand
	CoordinatorRuntimeTools                 = coordinatorRuntimeTools
	DispatchDigest                          = dispatchDigest
	DispatchHashForTest                     = dispatchHash
	DispatchID                              = dispatchID
	DispatchOrganization                    = dispatchOrganization
	DispatchPayloadForTest                  = dispatchPayload
	DispatchSourceForScope                  = dispatchSourceForScope
	DispatchTerminal                        = dispatchTerminal
	EncodeConversation                      = encodeConversation
	ExcludeConversationIDs                  = excludeConversationIDs
	ExtractJSONObjectID                     = extractJSONObjectID
	FilterInstalledMCPServers               = filterInstalledMCPServers
	FilterInstalledMCPServersWithSkipped    = filterInstalledMCPServersWithSkipped
	EmitInstalledMCPWarnings                = emitInstalledMCPWarnings
	FilterOutConversationIDs                = filterOutConversationIDs
	FindSandboxDiagnostic                   = findSandboxDiagnostic
	FinishWorkbenchCycle                    = finishWorkbenchCycle
	FreezeKnowledgeRetrievalScope           = freezeKnowledgeRetrievalScope
	FrozenGroupMemoryScope                  = frozenGroupMemoryScope
	FrozenSkillTools                        = frozenSkillTools
	GateRuntimeTools                        = gateRuntimeTools
	GroupInstruction                        = groupInstruction
	HasGroupInstruction                     = hasGroupInstruction
	HasKnowledgeRetrievalScope              = hasKnowledgeRetrievalScope
	HasSystemSkill                          = hasSystemSkill
	InstructionPrompt                       = instructionPrompt
	InstructionsJSON                        = instructionsJSON
	IsLocalProjectMemoryTool                = isLocalProjectMemoryTool
	IsPlatformAssistantAssignment           = isPlatformAssistantAssignment
	KnowledgeRetrievalBase                  = knowledgeRetrievalBase
	KnowledgeRetrievalRuntimeTools          = knowledgeRetrievalRuntimeTools
	KnowledgeRetrievalScopeID               = knowledgeRetrievalScopeID
	KnowledgeToolPrincipal                  = knowledgeToolPrincipal
	LastNativeChatModel                     = lastNativeChatModel
	LatestContextUsage                      = latestContextUsage
	LocalInteractionKey                     = localInteractionKey
	LocalQuestionResult                     = localQuestionResult
	LockPostgresEventConversation           = lockPostgresEventConversation
	LockProjectMutation                     = lockProjectMutation
	MainConversationHistory                 = mainConversationHistory
	MainInputSourceTurn                     = mainInputSourceTurn
	MakeWorkbenchTarget                     = makeWorkbenchTarget
	MapLegacyMainLookupError                = mapLegacyMainLookupError
	MapReplayRoleError                      = mapReplayRoleError
	MarkMissingWorkbenchCycleHistory        = markMissingWorkbenchCycleHistory
	MarshalAssistantTaskLogsResult          = marshalAssistantTaskLogsResult
	MatchesEmployeeAssignment               = matchesEmployeeAssignment
	MatchesSharedGroupContext               = matchesSharedGroupContext
	MergeInbox                              = mergeInbox
	MergeMCPServers                         = mergeMCPServers
	MergeRecallPages                        = mergeRecallPages
	MergeSlimCachedConversations            = mergeSlimCachedConversations
	MergeWorkbenchPendingCapacity           = mergeWorkbenchPendingCapacity
	MessageRuntimeText                      = messageRuntimeText
	ModelLockForRuntime                     = modelLockForRuntime
	NativeMCPStatus                         = nativeMCPStatus
	NativePersonalTurnScope                 = nativePersonalTurnScope
	NativeResumeBoundary                    = nativeResumeBoundary
	NativeTurnBaseInstructions              = nativeTurnBaseInstructions
	NewAssistantDelegationRequest           = newAssistantDelegationRequest
	NewConversationRuntime                  = newConversationRuntime
	NewDesignEventTracker                   = newDesignEventTracker
	NewLocalAskUserTool                     = newLocalAskUserTool
	NewNativeInteractionTools               = newNativeInteractionTools
	NewPGEventHubWithConnect                = newPGEventHubWithConnect
	NewPlanExecution                        = newPlanExecution
	NewRuntimeMCPProjection                 = newRuntimeMCPProjection
	NewSandboxWakeWorkerForTest             = newSandboxWakeWorker
	NormalizeDispatch                       = normalizeDispatch
	NotStartedProjectPurgeError             = notStartedProjectPurgeError
	ObserveRuntimeTool                      = observeRuntimeTool
	OverlayLoadedConversation               = overlayLoadedConversation
	ParseProjectPurge                       = parseProjectPurge
	ParseProjectRuntimeCatalogRuntimes      = parseProjectRuntimeCatalogRuntimes
	PendingWakeSubscriptionModel            = pendingWakeSubscriptionModel
	PersonalChatModel                       = personalChatModel
	PersonalModelRuntime                    = personalModelRuntime
	PlatformAssistantAssignment             = platformAssistantAssignment
	PredictionHistory                       = predictionHistory
	PreparationFailureReason                = preparationFailureReason
	PresentationTools                       = presentationTools
	ProjectConversationMessagesForTest      = projectConversationMessages
	ProjectCoordinatorPrompt                = projectCoordinatorPrompt
	ProjectCorrectionTool                   = projectCorrectionTool
	ProjectDiscoveryEnabled                 = projectDiscoveryEnabled
	ProjectDispatchText                     = projectDispatchText
	ProjectImportTool                       = projectImportTool
	ProjectLocalCollaborationReceiptHistory = projectLocalCollaborationReceiptHistory
	ProjectMemoryTools                      = projectMemoryTools
	ProjectScope                            = projectScope
	ProjectThreadSubmission                 = projectThreadSubmission
	ProjectWorkDependencyFromSnapshot       = projectWorkDependencyFromSnapshot
	ProjectWorkMatches                      = projectWorkMatches
	ProjectWorkRecallAnchor                 = projectWorkRecallAnchor
	ProjectWorkText                         = projectWorkText
	ProposalRuntimeToolDefinition           = proposalRuntimeToolDefinition
	QueryAuthorizationForTurn               = queryAuthorizationForTurn
	QuestionResponseFromAcceptance          = questionResponseFromAcceptance
	QuestionResponseText                    = questionResponseText
	ReadPGHistoryConversation               = readPGHistoryConversation
	ReadPGHistoryPage                       = readPGHistoryPage
	RecallCursor                            = recallCursor
	RecallPageForTest                       = recallPage
	RecordPendingConnectorWaitWithStore     = recordPendingConnectorWaitWithStore
	RecoverRunnerDispatchDecisions          = recoverRunnerDispatchDecisions
	RegistrationFingerprint                 = registrationFingerprint
	RemoveRawProjectFromSlice               = removeRawProjectFromSlice
	RenameSlimThreadInSlice                 = renameSlimThreadInSlice
	RepositoryCloneDigest                   = repositoryCloneDigest
	RequestDigest                           = requestDigest
	ResourceReceiptHistory                  = resourceReceiptHistory
	ResourceReceiptLink                     = resourceReceiptLink
	ResumedNativePlan                       = resumedNativePlan
	RetryMessageReference                   = retryMessageReference
	RunnerAuthorityKeyForTest               = runnerAuthorityKey
	RunnerAuthorityOperation                = runnerAuthorityOperation
	RunnerDecisionKeyForTest                = runnerDecisionKey
	RunnerScope                             = runnerScope
	RuntimeContextAndTools                  = runtimeContextAndTools
	RuntimeMCPFinishEvent                   = runtimeMCPFinishEvent
	SameMCPSelection                        = sameMCPSelection
	SameQuestionResponse                    = sameQuestionResponse
	SameRepositoryBindings                  = sameRepositoryBindings
	SameRequestedModel                      = sameRequestedModel
	SameThinking                            = sameThinking
	SandboxDiagnosticHistory                = sandboxDiagnosticHistory
	ScanTurn                                = scanTurn
	SelectedSkillInstructions               = selectedSkillInstructions
	SharedContextDigest                     = sharedContextDigest
	SharedGroupContextForTest               = sharedGroupContext
	SidecarRuntimeTranscript                = sidecarRuntimeTranscript
	SingleSlimCachedThread                  = singleSlimCachedThread
	SliceConversationPage                   = sliceConversationPage
	SlimCachedConversations                 = slimCachedConversations
	SlimCachedProjectThreadsJSON            = slimCachedProjectThreadsJSON
	SnapshotMessageReference                = snapshotMessageReference
	StructuredAskUserToolDefinition         = structuredAskUserToolDefinition
	SubscriptionNativeModel                 = subscriptionNativeModel
	SummarizeProjectWork                    = summarizeProjectWork
	SynthesizeWakeAcceptance                = synthesizeWakeAcceptance
	TelemetryContext                        = telemetryContext
	ThreadPreparationResource               = threadPreparationResource
	ThreadSourceTurnID                      = threadSourceTurnID
	TruncateUTF8                            = truncateUTF8
	UpsertRawProjectSlice                   = upsertRawProjectSlice
	UpsertSlimThreadSlice                   = upsertSlimThreadSlice
	ValidAssetPublishPayload                = validAssetPublishPayload
	ValidAssistantMessageForTest            = validAssistantMessage
	ValidEventHistoryQuery                  = validEventHistoryQuery
	ValidHistoryQuery                       = validHistoryQuery
	ValidResourceParent                     = validResourceParent
	ValidRunnerDispatchDigests              = validRunnerDispatchDigests
	ValidRuntimeMCPStatus                   = validRuntimeMCPStatus
	ValidSandboxSubscriptionLockForRuntime  = validSandboxSubscriptionLockForRuntime
	ValidSharedGroupScope                   = validSharedGroupScope
	ValidToolActivityForTest                = validToolActivity
	ValidatePersonalChat                    = validatePersonalChat
	ValidateSubmissionReplay                = validateSubmissionReplay
	WithLarkAuthorizationReporter           = withLarkAuthorizationReporter
	WithMessageContent                      = withMessageContent
	WithThreadSource                        = withThreadSource
	WithThreadSourceMessage                 = withThreadSourceMessage
	WorkflowCreationFailure                 = workflowCreationFailure
	WorkflowExecutionKey                    = workflowExecutionKey
	WorkflowProposalTarget                  = workflowProposalTarget
)

type TestApplication struct {
	SandboxSubscriptions          sandboxSubscriptionStatus
	SandboxDiagnostics            SandboxDiagnosticDelegator
	ToolPolicy                    AgentToolPolicy
	DispatchRootAdmission         func(context.Context, identity.Principal, Turn, string) error
	Dispatches                    ProjectDispatchRepository
	DispatchPrincipals            ProjectDispatchPrincipalResolver
	ResolveProjectDispatchMachine func(context.Context, string, string, string, string) (string, error)
	SelectedMCP                   SelectedMCPResolver
	InstalledCapabilities         InstalledCapabilitiesResolver
	MemberMCPAccess               MemberMCPUsageAuthorizer
	ResolveEmployeeAssignment     func(context.Context, identity.Principal, string, string, string) (EmployeeAssignment, error)
	IsSharedConversation          func(context.Context, identity.Principal, string, string) (bool, error)
	HandleCollaborationBatch      func(context.Context, identity.Principal, agentconversationv1.CollaborationBatch) (bool, error)
	GroupMemories                 GroupMemoryService
	Instructions                  InstructionResolver
	ValidateRuntimeTarget         func(context.Context, identity.Principal, string, string, string) error
	ValidateProjectTarget         func(context.Context, identity.Principal, string, string) error
	Skills                        SkillReferenceResolver
	Turns                         *Service
	Contexts                      *ContextAssembler
	Proposals                     *ProposalService
	Models                        ModelResolver
	DesignSessions                DesignSessionAuthorizer
	ActionModes                   *ActionModeService
	ExecutionPreferences          ExecutionPreferenceRepository
	Workspace                     ConversationWorkspaceService
	AgentSessions                 AgentSessionResolver
	RepositoryCredentials         RepositoryCloneCredentialResolver
	RepositoryCloneJobs           RepositoryCloneJobRepository
	CloneProfiles                 CloneProfileReader
	Sidecar                       *SidecarConfig
	ComposerPredictions           *composerPredictions
	LocalPermissions              LocalPermissionResponder
	SandboxCoordinator            SandboxEnvironmentCoordinator
	WakeStore                     wakeIntakeStorage
	WakeTrigger                   func()
	LocalConnector                LocalConnectorBridge
	AuthWaits                     AuthorizationWaitStore
	AuthPrincipals                PrincipalResolver
}

func ApplicationForTest(cfg TestApplication) Application {
	return Application{
		sandboxSubscriptions:          cfg.SandboxSubscriptions,
		SandboxDiagnostics:            cfg.SandboxDiagnostics,
		toolPolicy:                    cfg.ToolPolicy,
		DispatchRootAdmission:         cfg.DispatchRootAdmission,
		dispatches:                    cfg.Dispatches,
		dispatchPrincipals:            cfg.DispatchPrincipals,
		ResolveProjectDispatchMachine: cfg.ResolveProjectDispatchMachine,
		selectedMCP:                   cfg.SelectedMCP,
		installedCapabilities:         cfg.InstalledCapabilities,
		memberMCPAccess:               cfg.MemberMCPAccess,
		ResolveEmployeeAssignment:     cfg.ResolveEmployeeAssignment,
		IsSharedConversation:          cfg.IsSharedConversation,
		HandleCollaborationBatch:      cfg.HandleCollaborationBatch,
		groupMemories:                 cfg.GroupMemories,
		instructions:                  cfg.Instructions,
		ValidateRuntimeTarget:         cfg.ValidateRuntimeTarget,
		ValidateProjectTarget:         cfg.ValidateProjectTarget,
		skills:                        cfg.Skills,
		turns:                         cfg.Turns,
		contexts:                      cfg.Contexts,
		proposals:                     cfg.Proposals,
		models:                        cfg.Models,
		designSessions:                cfg.DesignSessions,
		actionModes:                   cfg.ActionModes,
		executionPreferences:          cfg.ExecutionPreferences,
		workspace:                     cfg.Workspace,
		agentSessions:                 cfg.AgentSessions,
		repositoryCredentials:         cfg.RepositoryCredentials,
		repositoryCloneJobs:           cfg.RepositoryCloneJobs,
		cloneProfiles:                 cfg.CloneProfiles,
		sidecar:                       cfg.Sidecar,
		composerPredictions:           cfg.ComposerPredictions,
		localPermissions:              cfg.LocalPermissions,
		sandboxCoordinator:            cfg.SandboxCoordinator,
		wakeStore:                     cfg.WakeStore,
		wakeTrigger:                   cfg.WakeTrigger,
		localConnector:                cfg.LocalConnector,
		authWaits:                     cfg.AuthWaits,
		authPrincipals:                cfg.AuthPrincipals,
	}
}

func NewApplicationForTest(cfg TestApplication) *Application {
	v := ApplicationForTest(cfg)
	return &v
}

type TestAuthorizedQueryTool struct {
	Definition   QueryToolDefinition
	Executor     QueryToolExecutor
	InputSchema  *jsonschema.Schema
	OutputSchema *jsonschema.Schema
	Binding      QueryToolAuthorizationRequest
}

func AuthorizedQueryToolForTest(cfg TestAuthorizedQueryTool) AuthorizedQueryTool {
	return AuthorizedQueryTool{
		definition:   cfg.Definition,
		executor:     cfg.Executor,
		inputSchema:  cfg.InputSchema,
		outputSchema: cfg.OutputSchema,
		binding:      cfg.Binding,
	}
}

func NewAuthorizedQueryToolForTest(cfg TestAuthorizedQueryTool) *AuthorizedQueryTool {
	v := AuthorizedQueryToolForTest(cfg)
	return &v
}

type TestComposerPredictions struct {
	Runtime  agentruntime.Runtime
	Cache    map[predictionKey]predictionEntry
	Inflight map[predictionKey]bool
}

func NewComposerPredictionsForTest(cfg TestComposerPredictions) *composerPredictions {
	return &composerPredictions{
		runtime:  cfg.Runtime,
		cache:    cfg.Cache,
		inflight: cfg.Inflight,
	}
}

type TestDesignEventTracker struct {
	Repository         Repository
	Lease              Lease
	Tools              []agentruntime.RuntimeTool
	LeaseTTL           time.Duration
	CheckpointForEvent func(Event) (json.RawMessage, error)
	AuthWaits          AuthorizationWaitStore
	ConversationType   ConversationType
	AgentBotID         string
	RuntimeID          string
}

func NewDesignEventTrackerForTest(cfg TestDesignEventTracker) *designEventTracker {
	return &designEventTracker{
		repository:         cfg.Repository,
		lease:              cfg.Lease,
		tools:              cfg.Tools,
		leaseTTL:           cfg.LeaseTTL,
		checkpointForEvent: cfg.CheckpointForEvent,
		authWaits:          cfg.AuthWaits,
		conversationType:   cfg.ConversationType,
		agentBotID:         cfg.AgentBotID,
		runtimeID:          cfg.RuntimeID,
	}
}

type TestDispatchRepositoryError struct {
	Message   string
	Available []string
}

func DispatchRepositoryErrorForTest(cfg TestDispatchRepositoryError) dispatchRepositoryError {
	return dispatchRepositoryError{
		message:   cfg.Message,
		available: cfg.Available,
	}
}

func NewDispatchRepositoryErrorForTest(cfg TestDispatchRepositoryError) *dispatchRepositoryError {
	v := DispatchRepositoryErrorForTest(cfg)
	return &v
}

type TestDispatchTurnBinding struct {
	WorkItemID string
	Revision   uint64
}

func DispatchTurnBindingForTest(cfg TestDispatchTurnBinding) dispatchTurnBinding {
	return dispatchTurnBinding{
		workItemID: cfg.WorkItemID,
		revision:   cfg.Revision,
	}
}

func NewDispatchTurnBindingForTest(cfg TestDispatchTurnBinding) *dispatchTurnBinding {
	v := DispatchTurnBindingForTest(cfg)
	return &v
}

type TestInboxRead struct {
	Source string
	Batch  agentconversationv1.InboxBatch
	Err    error
	Reason string
}

func InboxReadForTest(cfg TestInboxRead) inboxRead {
	return inboxRead{
		source: cfg.Source,
		batch:  cfg.Batch,
		err:    cfg.Err,
		reason: cfg.Reason,
	}
}

func NewInboxReadForTest(cfg TestInboxRead) *inboxRead {
	v := InboxReadForTest(cfg)
	return &v
}

type TestLocalConnectorTurnContext struct {
	Companion       bool
	Status          localconnector.Status
	Targets         []agentconversationv1.LocalDirectoryBinding
	ExplicitlyBound bool
}

func LocalConnectorTurnContextForTest(cfg TestLocalConnectorTurnContext) localConnectorTurnContext {
	return localConnectorTurnContext{
		companion:       cfg.Companion,
		status:          cfg.Status,
		targets:         cfg.Targets,
		explicitlyBound: cfg.ExplicitlyBound,
	}
}

func NewLocalConnectorTurnContextForTest(cfg TestLocalConnectorTurnContext) *localConnectorTurnContext {
	v := LocalConnectorTurnContextForTest(cfg)
	return &v
}

type TestLocalConversationRepository struct {
	PersonalChat       *personalChat
	CloneDispatch      func(repositoryCloneRecord)
	PostgresRepository *PostgresRepository
	Transport          LocalConversationTransport
	Prepare            func(context.Context, AcceptRequest) (agentbotv1.RunRequest, error)
	ThreadWork         ThreadWorkAdmission
	PgAuthority        conversationpg.Store
	PgPool             *pgxpool.Pool
	PgHub              *pgEventHub
	CloudExecutor      CloudTurnExecutor
	PgAuthorityLookup  func(string) (string, bool)
	IMOrigins          func(context.Context, string, string) (map[string]struct{}, error)
	GroupExecutions    func(context.Context, string, string) (map[string]struct{}, error)
}

func NewLocalConversationRepositoryForTest(cfg TestLocalConversationRepository) *LocalConversationRepository {
	return &LocalConversationRepository{
		personalChat:       cfg.PersonalChat,
		cloneDispatch:      cfg.CloneDispatch,
		PostgresRepository: cfg.PostgresRepository,
		transport:          cfg.Transport,
		prepare:            cfg.Prepare,
		threadWork:         cfg.ThreadWork,
		pgAuthority:        cfg.PgAuthority,
		pgPool:             cfg.PgPool,
		pgHub:              cfg.PgHub,
		cloudExecutor:      cfg.CloudExecutor,
		pgAuthorityLookup:  cfg.PgAuthorityLookup,
		IMOrigins:          cfg.IMOrigins,
		GroupExecutions:    cfg.GroupExecutions,
	}
}

type TestLocalQuestionWaiter struct {
	Store          localUserQuestionStore
	UserID         string
	WorkspaceID    string
	ConversationID string
	TurnID         string
	WaitOwner      string
	Authorize      func(context.Context) error
}

func LocalQuestionWaiterForTest(cfg TestLocalQuestionWaiter) localQuestionWaiter {
	return localQuestionWaiter{
		store:          cfg.Store,
		userID:         cfg.UserID,
		workspaceID:    cfg.WorkspaceID,
		conversationID: cfg.ConversationID,
		turnID:         cfg.TurnID,
		waitOwner:      cfg.WaitOwner,
		authorize:      cfg.Authorize,
	}
}

func NewLocalQuestionWaiterForTest(cfg TestLocalQuestionWaiter) *localQuestionWaiter {
	v := LocalQuestionWaiterForTest(cfg)
	return &v
}

type TestNativeSessionTelemetry struct {
	Replaying        bool
	StartedAt        time.Time
	TurnUsageAt      time.Time
	StatisticsError  error
	Worker           *Worker
	Lease            Lease
	Model            model.FrozenModel
	SessionID        string
	Snapshot         observability.SnapshotView
	Capture          *observability.ContentCapture
	ActiveTools      map[string]struct{}
	CompletedTools   map[string]struct{}
	UsageEvents      int
	TurnUsage        *agentbotv1.Event
	TerminalRecorded bool
	DeferredStatus   string
}

func NativeSessionTelemetryForTest(cfg TestNativeSessionTelemetry) nativeSessionTelemetry {
	return nativeSessionTelemetry{
		replaying:        cfg.Replaying,
		startedAt:        cfg.StartedAt,
		turnUsageAt:      cfg.TurnUsageAt,
		statisticsError:  cfg.StatisticsError,
		worker:           cfg.Worker,
		lease:            cfg.Lease,
		model:            cfg.Model,
		sessionID:        cfg.SessionID,
		snapshot:         cfg.Snapshot,
		capture:          cfg.Capture,
		activeTools:      cfg.ActiveTools,
		completedTools:   cfg.CompletedTools,
		usageEvents:      cfg.UsageEvents,
		turnUsage:        cfg.TurnUsage,
		terminalRecorded: cfg.TerminalRecorded,
		deferredStatus:   cfg.DeferredStatus,
	}
}

func NewNativeSessionTelemetryForTest(cfg TestNativeSessionTelemetry) *nativeSessionTelemetry {
	v := NativeSessionTelemetryForTest(cfg)
	return &v
}

type TestPredictionEntry struct {
	Text    string
	Expires time.Time
	Context [32]byte
}

func PredictionEntryForTest(cfg TestPredictionEntry) predictionEntry {
	return predictionEntry{
		text:    cfg.Text,
		expires: cfg.Expires,
		context: cfg.Context,
	}
}

func NewPredictionEntryForTest(cfg TestPredictionEntry) *predictionEntry {
	v := PredictionEntryForTest(cfg)
	return &v
}

type TestPredictionKey struct {
	User         string
	Workspace    string
	Conversation string
	Turn         string
	Revision     uint64
}

func PredictionKeyForTest(cfg TestPredictionKey) predictionKey {
	return predictionKey{
		user:         cfg.User,
		workspace:    cfg.Workspace,
		conversation: cfg.Conversation,
		turn:         cfg.Turn,
		revision:     cfg.Revision,
	}
}

func NewPredictionKeyForTest(cfg TestPredictionKey) *predictionKey {
	v := PredictionKeyForTest(cfg)
	return &v
}

type TestProjectThreadScope struct {
	Project      agentconversationv1.Project
	Conversation Conversation
}

func ProjectThreadScopeForTest(cfg TestProjectThreadScope) projectThreadScope {
	return projectThreadScope{
		project:      cfg.Project,
		conversation: cfg.Conversation,
	}
}

func NewProjectThreadScopeForTest(cfg TestProjectThreadScope) *projectThreadScope {
	v := ProjectThreadScopeForTest(cfg)
	return &v
}

type TestScopedSandboxDiagnosticDelegator struct {
	Delegate SandboxDiagnosticDelegator
	Target   *agentbotv1.PlatformAssistantTarget
}

func ScopedSandboxDiagnosticDelegatorForTest(cfg TestScopedSandboxDiagnosticDelegator) scopedSandboxDiagnosticDelegator {
	return scopedSandboxDiagnosticDelegator{
		delegate: cfg.Delegate,
		target:   cfg.Target,
	}
}

func NewScopedSandboxDiagnosticDelegatorForTest(cfg TestScopedSandboxDiagnosticDelegator) *scopedSandboxDiagnosticDelegator {
	v := ScopedSandboxDiagnosticDelegatorForTest(cfg)
	return &v
}

type TestService struct {
	Repository Repository
	Now        func() time.Time
}

func ServiceForTest(cfg TestService) Service {
	return Service{
		repository: cfg.Repository,
		now:        cfg.Now,
	}
}

func NewServiceForTest(cfg TestService) *Service {
	v := ServiceForTest(cfg)
	return &v
}

type TestSessionAuthorizationScope struct {
	Lifetime    context.Context
	Run         agentbotv1.RunRequest
	SubjectID   string
	Fingerprint [32]byte
	Names       []string
	Gate        *sessionInteractionGate
}

func SessionAuthorizationScopeForTest(cfg TestSessionAuthorizationScope) sessionAuthorizationScope {
	return sessionAuthorizationScope{
		lifetime:    cfg.Lifetime,
		run:         cfg.Run,
		subjectID:   cfg.SubjectID,
		fingerprint: cfg.Fingerprint,
		names:       cfg.Names,
		gate:        cfg.Gate,
	}
}

func NewSessionAuthorizationScopeForTest(cfg TestSessionAuthorizationScope) *sessionAuthorizationScope {
	v := SessionAuthorizationScopeForTest(cfg)
	return &v
}

type TestSessionToolProfile struct {
	Prompt        string
	Design        bool
	Collaboration bool
	Workflow      bool
	Projects      bool
}

func SessionToolProfileForTest(cfg TestSessionToolProfile) sessionToolProfile {
	return sessionToolProfile{
		prompt:        cfg.Prompt,
		design:        cfg.Design,
		collaboration: cfg.Collaboration,
		workflow:      cfg.Workflow,
		projects:      cfg.Projects,
	}
}

func NewSessionToolProfileForTest(cfg TestSessionToolProfile) *sessionToolProfile {
	v := SessionToolProfileForTest(cfg)
	return &v
}

type TestToolActivityObserver struct {
	Writer  toolActivityWriter
	Lease   Lease
	Next    agentruntime.RuntimeObserver
	Stopped bool
}

func NewToolActivityObserverForTest(cfg TestToolActivityObserver) *toolActivityObserver {
	return &toolActivityObserver{
		writer:  cfg.Writer,
		lease:   cfg.Lease,
		next:    cfg.Next,
		stopped: cfg.Stopped,
	}
}

type TestWorker struct {
	Config WorkerConfig
	Cancel context.CancelFunc
	Done   chan struct{}
}

func NewWorkerForTest(cfg TestWorker) *Worker {
	return &Worker{
		config: cfg.Config,
		cancel: cfg.Cancel,
		done:   cfg.Done,
	}
}

type TestWorkerConfig struct {
	GroupMemories              GroupMemoryService
	SelectedMCP                SelectedMCPResolver
	InstalledCapabilities      InstalledCapabilitiesResolver
	LocalConnector             LocalConnectorBridge
	AgentSessions              AgentSessionRuntime
	RequireAgentSessions       bool
	MCPPolicy                  mcpendpoint.Policy
	ActionModes                *ActionModeService
	SessionCapabilities        AgentSessionCapabilityBridge
	RequireSessionCapabilities bool
	NativeInteractions         bool
	PlanExecution              PlanExecutionPolicy
	Repository                 Repository
	Runtime                    agentruntime.Runtime
	Principals                 PrincipalResolver
	PersonalMemory             SnapshotReader
	Models                     ModelResolver
	QueryTools                 *QueryToolRegistry
	ToolAuthorizer             QueryToolAuthorizer
	PlatformAssistant          PlatformAssistantDelegator
	SandboxDiagnostics         SandboxDiagnosticDelegator
	AssistantOperations        TurnToolResolver
	Proposals                  *ProposalService
	DesignTools                DesignToolResolver
	CollaborationTools         TurnToolResolver
	WorkflowTools              WorkflowToolResolver
	ProjectTools               ProjectToolResolver
	ThreadPublisher            ThreadMergeRequestPublisher
	Schedules                  SkybotScheduleStore
	SchedulePoller             *SkybotSchedulePoller
	KnowledgeTools             KnowledgeToolResolver
	LarkCLI                    LarkCLIResolver
	AuthorizationWaits         AuthorizationWaitStore
	ObservabilityRuns          *observabilityrun.Service
	Telemetry                  observability.Recorder
	CaptureObservationContent  bool
	WorkerID                   string
	LeaseTTL                   time.Duration
	PollInterval               time.Duration
	RuntimeBudget              agentruntime.RuntimeBudget
	RuntimeSettings            TurnTimeoutProvider
	ConsolePublicBaseURL       func(context.Context) (string, error)
	SystemPrompt               string
}

func WorkerConfigForTest(cfg TestWorkerConfig) WorkerConfig {
	return WorkerConfig{
		GroupMemories:              cfg.GroupMemories,
		SelectedMCP:                cfg.SelectedMCP,
		InstalledCapabilities:      cfg.InstalledCapabilities,
		LocalConnector:             cfg.LocalConnector,
		AgentSessions:              cfg.AgentSessions,
		RequireAgentSessions:       cfg.RequireAgentSessions,
		MCPPolicy:                  cfg.MCPPolicy,
		ActionModes:                cfg.ActionModes,
		SessionCapabilities:        cfg.SessionCapabilities,
		RequireSessionCapabilities: cfg.RequireSessionCapabilities,
		NativeInteractions:         cfg.NativeInteractions,
		PlanExecution:              cfg.PlanExecution,
		Repository:                 cfg.Repository,
		Runtime:                    cfg.Runtime,
		Principals:                 cfg.Principals,
		PersonalMemory:             cfg.PersonalMemory,
		Models:                     cfg.Models,
		QueryTools:                 cfg.QueryTools,
		ToolAuthorizer:             cfg.ToolAuthorizer,
		PlatformAssistant:          cfg.PlatformAssistant,
		SandboxDiagnostics:         cfg.SandboxDiagnostics,
		AssistantOperations:        cfg.AssistantOperations,
		Proposals:                  cfg.Proposals,
		DesignTools:                cfg.DesignTools,
		CollaborationTools:         cfg.CollaborationTools,
		WorkflowTools:              cfg.WorkflowTools,
		ProjectTools:               cfg.ProjectTools,
		ThreadPublisher:            cfg.ThreadPublisher,
		Schedules:                  cfg.Schedules,
		SchedulePoller:             cfg.SchedulePoller,
		KnowledgeTools:             cfg.KnowledgeTools,
		LarkCLI:                    cfg.LarkCLI,
		AuthorizationWaits:         cfg.AuthorizationWaits,
		ObservabilityRuns:          cfg.ObservabilityRuns,
		Telemetry:                  cfg.Telemetry,
		CaptureObservationContent:  cfg.CaptureObservationContent,
		WorkerID:                   cfg.WorkerID,
		LeaseTTL:                   cfg.LeaseTTL,
		PollInterval:               cfg.PollInterval,
		RuntimeBudget:              cfg.RuntimeBudget,
		RuntimeSettings:            cfg.RuntimeSettings,
		ConsolePublicBaseURL:       cfg.ConsolePublicBaseURL,
		SystemPrompt:               cfg.SystemPrompt,
	}
}

func NewWorkerConfigForTest(cfg TestWorkerConfig) *WorkerConfig {
	v := WorkerConfigForTest(cfg)
	return &v
}

type TestWorkflowProposalTools struct {
	Config WorkflowProposalToolsConfig
}

func WorkflowProposalToolsForTest(cfg TestWorkflowProposalTools) WorkflowProposalTools {
	return WorkflowProposalTools{
		config: cfg.Config,
	}
}

func NewWorkflowProposalToolsForTest(cfg TestWorkflowProposalTools) *WorkflowProposalTools {
	v := WorkflowProposalToolsForTest(cfg)
	return &v
}

func (r *ActionModeService) RepositoryForTest() ActionModeRepository     { return r.repository }
func (r *ActionModeService) RepositoryPtrForTest() *ActionModeRepository { return &r.repository }
func (r *ActionModeService) SetRepositoryForTest(v ActionModeRepository) { r.repository = v }

func (r *Application) DispatchesForTest() ProjectDispatchRepository     { return r.dispatches }
func (r *Application) DispatchesPtrForTest() *ProjectDispatchRepository { return &r.dispatches }
func (r *Application) SetDispatchesForTest(v ProjectDispatchRepository) { r.dispatches = v }

func (r *Application) DispatchPrincipalsForTest() ProjectDispatchPrincipalResolver {
	return r.dispatchPrincipals
}
func (r *Application) DispatchPrincipalsPtrForTest() *ProjectDispatchPrincipalResolver {
	return &r.dispatchPrincipals
}
func (r *Application) SetDispatchPrincipalsForTest(v ProjectDispatchPrincipalResolver) {
	r.dispatchPrincipals = v
}

func (r *Application) InstalledCapabilitiesForTest() InstalledCapabilitiesResolver {
	return r.installedCapabilities
}
func (r *Application) InstalledCapabilitiesPtrForTest() *InstalledCapabilitiesResolver {
	return &r.installedCapabilities
}
func (r *Application) SetInstalledCapabilitiesForTest(v InstalledCapabilitiesResolver) {
	r.installedCapabilities = v
}

func (r *Application) MemberMCPAccessForTest() MemberMCPUsageAuthorizer { return r.memberMCPAccess }
func (r *Application) MemberMCPAccessPtrForTest() *MemberMCPUsageAuthorizer {
	return &r.memberMCPAccess
}
func (r *Application) SetMemberMCPAccessForTest(v MemberMCPUsageAuthorizer) { r.memberMCPAccess = v }

func (r *Application) GroupMemoriesForTest() GroupMemoryService     { return r.groupMemories }
func (r *Application) GroupMemoriesPtrForTest() *GroupMemoryService { return &r.groupMemories }
func (r *Application) SetGroupMemoriesForTest(v GroupMemoryService) { r.groupMemories = v }

func (r *Application) InstructionsForTest() InstructionResolver     { return r.instructions }
func (r *Application) InstructionsPtrForTest() *InstructionResolver { return &r.instructions }
func (r *Application) SetInstructionsForTest(v InstructionResolver) { r.instructions = v }

func (r *Application) SkillsForTest() SkillReferenceResolver     { return r.skills }
func (r *Application) SkillsPtrForTest() *SkillReferenceResolver { return &r.skills }
func (r *Application) SetSkillsForTest(v SkillReferenceResolver) { r.skills = v }

func (r *Application) TurnsForTest() *Service     { return r.turns }
func (r *Application) TurnsPtrForTest() **Service { return &r.turns }
func (r *Application) SetTurnsForTest(v *Service) { r.turns = v }

func (r *Application) ContextsForTest() *ContextAssembler     { return r.contexts }
func (r *Application) ContextsPtrForTest() **ContextAssembler { return &r.contexts }
func (r *Application) SetContextsForTest(v *ContextAssembler) { r.contexts = v }

func (r *Application) ModelsForTest() ModelResolver     { return r.models }
func (r *Application) ModelsPtrForTest() *ModelResolver { return &r.models }
func (r *Application) SetModelsForTest(v ModelResolver) { r.models = v }

func (r *Application) ActionModesForTest() *ActionModeService     { return r.actionModes }
func (r *Application) ActionModesPtrForTest() **ActionModeService { return &r.actionModes }
func (r *Application) SetActionModesForTest(v *ActionModeService) { r.actionModes = v }

func (r *Application) WorkspaceForTest() ConversationWorkspaceService     { return r.workspace }
func (r *Application) WorkspacePtrForTest() *ConversationWorkspaceService { return &r.workspace }
func (r *Application) SetWorkspaceForTest(v ConversationWorkspaceService) { r.workspace = v }

func (r *Application) AgentSessionsForTest() AgentSessionResolver     { return r.agentSessions }
func (r *Application) AgentSessionsPtrForTest() *AgentSessionResolver { return &r.agentSessions }
func (r *Application) SetAgentSessionsForTest(v AgentSessionResolver) { r.agentSessions = v }

func (r *Application) RepositoryCredentialsForTest() RepositoryCloneCredentialResolver {
	return r.repositoryCredentials
}
func (r *Application) RepositoryCredentialsPtrForTest() *RepositoryCloneCredentialResolver {
	return &r.repositoryCredentials
}
func (r *Application) SetRepositoryCredentialsForTest(v RepositoryCloneCredentialResolver) {
	r.repositoryCredentials = v
}

func (r *Application) RepositoryCloneJobsForTest() RepositoryCloneJobRepository {
	return r.repositoryCloneJobs
}
func (r *Application) RepositoryCloneJobsPtrForTest() *RepositoryCloneJobRepository {
	return &r.repositoryCloneJobs
}
func (r *Application) SetRepositoryCloneJobsForTest(v RepositoryCloneJobRepository) {
	r.repositoryCloneJobs = v
}

func (r *Application) CloneProfilesForTest() CloneProfileReader     { return r.cloneProfiles }
func (r *Application) CloneProfilesPtrForTest() *CloneProfileReader { return &r.cloneProfiles }
func (r *Application) SetCloneProfilesForTest(v CloneProfileReader) { r.cloneProfiles = v }

func (r *Application) SidecarForTest() *SidecarConfig     { return r.sidecar }
func (r *Application) SidecarPtrForTest() **SidecarConfig { return &r.sidecar }
func (r *Application) SetSidecarForTest(v *SidecarConfig) { r.sidecar = v }

func (r *Application) SandboxCoordinatorForTest() SandboxEnvironmentCoordinator {
	return r.sandboxCoordinator
}
func (r *Application) SandboxCoordinatorPtrForTest() *SandboxEnvironmentCoordinator {
	return &r.sandboxCoordinator
}
func (r *Application) SetSandboxCoordinatorForTest(v SandboxEnvironmentCoordinator) {
	r.sandboxCoordinator = v
}

func (r *Application) WakeStoreForTest() wakeIntakeStorage     { return r.wakeStore }
func (r *Application) WakeStorePtrForTest() *wakeIntakeStorage { return &r.wakeStore }
func (r *Application) SetWakeStoreForTest(v wakeIntakeStorage) { r.wakeStore = v }

func (r *Application) WakeTriggerForTest() func()     { return r.wakeTrigger }
func (r *Application) WakeTriggerPtrForTest() *func() { return &r.wakeTrigger }
func (r *Application) SetWakeTriggerForTest(v func()) { r.wakeTrigger = v }

func (r *AuthorizedQueryTool) DefinitionForTest() QueryToolDefinition     { return r.definition }
func (r *AuthorizedQueryTool) DefinitionPtrForTest() *QueryToolDefinition { return &r.definition }
func (r *AuthorizedQueryTool) SetDefinitionForTest(v QueryToolDefinition) { r.definition = v }

func (r *AuthorizedQueryTool) ExecutorForTest() QueryToolExecutor     { return r.executor }
func (r *AuthorizedQueryTool) ExecutorPtrForTest() *QueryToolExecutor { return &r.executor }
func (r *AuthorizedQueryTool) SetExecutorForTest(v QueryToolExecutor) { r.executor = v }

func (r *LocalConversationRepository) CloneDispatchForTest() func(repositoryCloneRecord) {
	return r.cloneDispatch
}
func (r *LocalConversationRepository) CloneDispatchPtrForTest() *func(repositoryCloneRecord) {
	return &r.cloneDispatch
}
func (r *LocalConversationRepository) SetCloneDispatchForTest(v func(repositoryCloneRecord)) {
	r.cloneDispatch = v
}

func (r *LocalConversationRepository) TransportForTest() LocalConversationTransport {
	return r.transport
}
func (r *LocalConversationRepository) TransportPtrForTest() *LocalConversationTransport {
	return &r.transport
}
func (r *LocalConversationRepository) SetTransportForTest(v LocalConversationTransport) {
	r.transport = v
}

func (r *LocalConversationRepository) PrepareForTest() func(context.Context, AcceptRequest) (agentbotv1.RunRequest, error) {
	return r.prepare
}
func (r *LocalConversationRepository) PreparePtrForTest() *func(context.Context, AcceptRequest) (agentbotv1.RunRequest, error) {
	return &r.prepare
}
func (r *LocalConversationRepository) SetPrepareForTest(v func(context.Context, AcceptRequest) (agentbotv1.RunRequest, error)) {
	r.prepare = v
}

func (r *LocalRequestPreparer) PrincipalsForTest() PrincipalResolver     { return r.principals }
func (r *LocalRequestPreparer) PrincipalsPtrForTest() *PrincipalResolver { return &r.principals }
func (r *LocalRequestPreparer) SetPrincipalsForTest(v PrincipalResolver) { r.principals = v }

func (r *LocalRequestPreparer) ModelsForTest() ModelResolver     { return r.models }
func (r *LocalRequestPreparer) ModelsPtrForTest() *ModelResolver { return &r.models }
func (r *LocalRequestPreparer) SetModelsForTest(v ModelResolver) { r.models = v }

func (r *LocalRequestPreparer) MemoryForTest() SnapshotReader     { return r.memory }
func (r *LocalRequestPreparer) MemoryPtrForTest() *SnapshotReader { return &r.memory }
func (r *LocalRequestPreparer) SetMemoryForTest(v SnapshotReader) { r.memory = v }

func (r *LocalRequestPreparer) ActionModesForTest() localActionModeSettingsReader {
	return r.actionModes
}
func (r *LocalRequestPreparer) ActionModesPtrForTest() *localActionModeSettingsReader {
	return &r.actionModes
}
func (r *LocalRequestPreparer) SetActionModesForTest(v localActionModeSettingsReader) {
	r.actionModes = v
}

func (r *LocalRequestPreparer) TransportForTest() LocalConversationTransport     { return r.transport }
func (r *LocalRequestPreparer) TransportPtrForTest() *LocalConversationTransport { return &r.transport }
func (r *LocalRequestPreparer) SetTransportForTest(v LocalConversationTransport) { r.transport = v }

func (r *MemoryEvidenceRelay) MemoryForTest() personalmemory.Service     { return r.memory }
func (r *MemoryEvidenceRelay) MemoryPtrForTest() *personalmemory.Service { return &r.memory }
func (r *MemoryEvidenceRelay) SetMemoryForTest(v personalmemory.Service) { r.memory = v }

func (r *MemoryEvidenceRelay) LeaseForTest() time.Duration     { return r.lease }
func (r *MemoryEvidenceRelay) LeasePtrForTest() *time.Duration { return &r.lease }
func (r *MemoryEvidenceRelay) SetLeaseForTest(v time.Duration) { r.lease = v }

func (r *MemoryEvidenceRelay) NowForTest() func() time.Time     { return r.now }
func (r *MemoryEvidenceRelay) NowPtrForTest() *func() time.Time { return &r.now }
func (r *MemoryEvidenceRelay) SetNowForTest(v func() time.Time) { r.now = v }

func (r *PlatformModelResolver) ModelsForTest() PlatformAgentModelResolver     { return r.models }
func (r *PlatformModelResolver) ModelsPtrForTest() *PlatformAgentModelResolver { return &r.models }
func (r *PlatformModelResolver) SetModelsForTest(v PlatformAgentModelResolver) { r.models = v }

func (r *PostgresAuthorizationWaitStore) PoolForTest() *pgxpool.Pool     { return r.pool }
func (r *PostgresAuthorizationWaitStore) PoolPtrForTest() **pgxpool.Pool { return &r.pool }
func (r *PostgresAuthorizationWaitStore) SetPoolForTest(v *pgxpool.Pool) { r.pool = v }

func (r *PostgresAuthorizationWaitStore) NowForTest() func() time.Time     { return r.now }
func (r *PostgresAuthorizationWaitStore) NowPtrForTest() *func() time.Time { return &r.now }
func (r *PostgresAuthorizationWaitStore) SetNowForTest(v func() time.Time) { r.now = v }

func (r *PostgresRepository) PoolForTest() *pgxpool.Pool     { return r.pool }
func (r *PostgresRepository) PoolPtrForTest() **pgxpool.Pool { return &r.pool }
func (r *PostgresRepository) SetPoolForTest(v *pgxpool.Pool) { r.pool = v }

func (r *PostgresScheduleStore) PoolForTest() *pgxpool.Pool     { return r.pool }
func (r *PostgresScheduleStore) PoolPtrForTest() **pgxpool.Pool { return &r.pool }
func (r *PostgresScheduleStore) SetPoolForTest(v *pgxpool.Pool) { r.pool = v }

func (r *ProposalService) RepositoryForTest() ProposalRepository     { return r.repository }
func (r *ProposalService) RepositoryPtrForTest() *ProposalRepository { return &r.repository }
func (r *ProposalService) SetRepositoryForTest(v ProposalRepository) { r.repository = v }

func (r *ProposalService) NowForTest() func() time.Time     { return r.now }
func (r *ProposalService) NowPtrForTest() *func() time.Time { return &r.now }
func (r *ProposalService) SetNowForTest(v func() time.Time) { r.now = v }

func (r *QueryToolRegistry) RegistrationsForTest() map[QueryToolRef]registeredQueryTool {
	return r.registrations
}
func (r *QueryToolRegistry) RegistrationsPtrForTest() *map[QueryToolRef]registeredQueryTool {
	return &r.registrations
}
func (r *QueryToolRegistry) SetRegistrationsForTest(v map[QueryToolRef]registeredQueryTool) {
	r.registrations = v
}

func (r *RepositoryCloneWorker) ConfigForTest() RepositoryCloneWorkerConfig     { return r.config }
func (r *RepositoryCloneWorker) ConfigPtrForTest() *RepositoryCloneWorkerConfig { return &r.config }
func (r *RepositoryCloneWorker) SetConfigForTest(v RepositoryCloneWorkerConfig) { r.config = v }

func (r *RuntimeSettingsService) RepositoryForTest() RuntimeSettingsRepository { return r.repository }
func (r *RuntimeSettingsService) RepositoryPtrForTest() *RuntimeSettingsRepository {
	return &r.repository
}
func (r *RuntimeSettingsService) SetRepositoryForTest(v RuntimeSettingsRepository) { r.repository = v }

func (r *SandboxWakeStore) PoolForTest() *pgxpool.Pool     { return r.pool }
func (r *SandboxWakeStore) PoolPtrForTest() **pgxpool.Pool { return &r.pool }
func (r *SandboxWakeStore) SetPoolForTest(v *pgxpool.Pool) { r.pool = v }

func (r *SandboxWakeWorker) StoreForTest() wakeIntakeStorage     { return r.store }
func (r *SandboxWakeWorker) StorePtrForTest() *wakeIntakeStorage { return &r.store }
func (r *SandboxWakeWorker) SetStoreForTest(v wakeIntakeStorage) { r.store = v }

func (r *SandboxWakeWorker) PrincipalsForTest() PrincipalResolver     { return r.principals }
func (r *SandboxWakeWorker) PrincipalsPtrForTest() *PrincipalResolver { return &r.principals }
func (r *SandboxWakeWorker) SetPrincipalsForTest(v PrincipalResolver) { r.principals = v }

func (r *SandboxWakeWorker) NowForTest() func() time.Time     { return r.now }
func (r *SandboxWakeWorker) NowPtrForTest() *func() time.Time { return &r.now }
func (r *SandboxWakeWorker) SetNowForTest(v func() time.Time) { r.now = v }

func (r *Service) RepositoryForTest() Repository     { return r.repository }
func (r *Service) RepositoryPtrForTest() *Repository { return &r.repository }
func (r *Service) SetRepositoryForTest(v Repository) { r.repository = v }

func (r *Service) NowForTest() func() time.Time     { return r.now }
func (r *Service) NowPtrForTest() *func() time.Time { return &r.now }
func (r *Service) SetNowForTest(v func() time.Time) { r.now = v }

func (r *SkybotSchedulePoller) StoreForTest() SkybotScheduleStore     { return r.store }
func (r *SkybotSchedulePoller) StorePtrForTest() *SkybotScheduleStore { return &r.store }
func (r *SkybotSchedulePoller) SetStoreForTest(v SkybotScheduleStore) { r.store = v }

func (r *SkybotSchedulePoller) PrincipalsForTest() PrincipalResolver     { return r.principals }
func (r *SkybotSchedulePoller) PrincipalsPtrForTest() *PrincipalResolver { return &r.principals }
func (r *SkybotSchedulePoller) SetPrincipalsForTest(v PrincipalResolver) { r.principals = v }

func (r *SkybotSchedulePoller) ActionModesForTest() WorkspaceActionModeReader { return r.actionModes }
func (r *SkybotSchedulePoller) ActionModesPtrForTest() *WorkspaceActionModeReader {
	return &r.actionModes
}
func (r *SkybotSchedulePoller) SetActionModesForTest(v WorkspaceActionModeReader) { r.actionModes = v }

func (r *SkybotSchedulePoller) SandboxCoordinatorForTest() SandboxEnvironmentCoordinator {
	return r.sandboxCoordinator
}
func (r *SkybotSchedulePoller) SandboxCoordinatorPtrForTest() *SandboxEnvironmentCoordinator {
	return &r.sandboxCoordinator
}
func (r *SkybotSchedulePoller) SetSandboxCoordinatorForTest(v SandboxEnvironmentCoordinator) {
	r.sandboxCoordinator = v
}

func (r *SkybotSchedulePoller) MaxJitterForTest() time.Duration     { return r.maxJitter }
func (r *SkybotSchedulePoller) MaxJitterPtrForTest() *time.Duration { return &r.maxJitter }
func (r *SkybotSchedulePoller) SetMaxJitterForTest(v time.Duration) { r.maxJitter = v }

func (r *SkybotSchedulePoller) NowForTest() func() time.Time     { return r.now }
func (r *SkybotSchedulePoller) NowPtrForTest() *func() time.Time { return &r.now }
func (r *SkybotSchedulePoller) SetNowForTest(v func() time.Time) { r.now = v }

func (r *SkybotScheduleRunReconciler) StoreForTest() SkybotScheduleStore     { return r.store }
func (r *SkybotScheduleRunReconciler) StorePtrForTest() *SkybotScheduleStore { return &r.store }
func (r *SkybotScheduleRunReconciler) SetStoreForTest(v SkybotScheduleStore) { r.store = v }

func (r *SkybotScheduleRunReconciler) PrincipalsForTest() PrincipalResolver     { return r.principals }
func (r *SkybotScheduleRunReconciler) PrincipalsPtrForTest() *PrincipalResolver { return &r.principals }
func (r *SkybotScheduleRunReconciler) SetPrincipalsForTest(v PrincipalResolver) { r.principals = v }

func (r *SkybotScheduleRunReconciler) NowForTest() func() time.Time     { return r.now }
func (r *SkybotScheduleRunReconciler) NowPtrForTest() *func() time.Time { return &r.now }
func (r *SkybotScheduleRunReconciler) SetNowForTest(v func() time.Time) { r.now = v }

func (r *TaskActionExecutor) ConfigForTest() TaskActionExecutorConfig     { return r.config }
func (r *TaskActionExecutor) ConfigPtrForTest() *TaskActionExecutorConfig { return &r.config }
func (r *TaskActionExecutor) SetConfigForTest(v TaskActionExecutorConfig) { r.config = v }

func (r *Worker) ConfigForTest() WorkerConfig     { return r.config }
func (r *Worker) ConfigPtrForTest() *WorkerConfig { return &r.config }
func (r *Worker) SetConfigForTest(v WorkerConfig) { r.config = v }

func (r *Worker) LocalInteractionsPtrForTest() *sync.Map { return &r.localInteractions }

func (r *WorkflowProposalTools) ConfigForTest() WorkflowProposalToolsConfig     { return r.config }
func (r *WorkflowProposalTools) ConfigPtrForTest() *WorkflowProposalToolsConfig { return &r.config }
func (r *WorkflowProposalTools) SetConfigForTest(v WorkflowProposalToolsConfig) { r.config = v }

func (r *assistantFallbackCapabilities) ToolsForTest() []agentruntime.RuntimeTool { return r.tools }
func (r *assistantFallbackCapabilities) ToolsPtrForTest() *[]agentruntime.RuntimeTool {
	return &r.tools
}
func (r *assistantFallbackCapabilities) SetToolsForTest(v []agentruntime.RuntimeTool) { r.tools = v }

func (r *assistantFallbackCapabilities) PromptForTest() string     { return r.prompt }
func (r *assistantFallbackCapabilities) PromptPtrForTest() *string { return &r.prompt }
func (r *assistantFallbackCapabilities) SetPromptForTest(v string) { r.prompt = v }

func (r *assistantFallbackCapabilities) TrackerForTest() *designEventTracker     { return r.tracker }
func (r *assistantFallbackCapabilities) TrackerPtrForTest() **designEventTracker { return &r.tracker }
func (r *assistantFallbackCapabilities) SetTrackerForTest(v *designEventTracker) { r.tracker = v }

func (r *composerPredictions) MuPtrForTest() *sync.Mutex { return &r.mu }

func (r *composerPredictions) CacheForTest() map[predictionKey]predictionEntry     { return r.cache }
func (r *composerPredictions) CachePtrForTest() *map[predictionKey]predictionEntry { return &r.cache }
func (r *composerPredictions) SetCacheForTest(v map[predictionKey]predictionEntry) { r.cache = v }

func (r *composerPredictions) InflightForTest() map[predictionKey]bool     { return r.inflight }
func (r *composerPredictions) InflightPtrForTest() *map[predictionKey]bool { return &r.inflight }
func (r *composerPredictions) SetInflightForTest(v map[predictionKey]bool) { r.inflight = v }

func (r *designEventTracker) MuPtrForTest() *sync.Mutex { return &r.mu }

func (r *designEventTracker) RepositoryForTest() Repository     { return r.repository }
func (r *designEventTracker) RepositoryPtrForTest() *Repository { return &r.repository }
func (r *designEventTracker) SetRepositoryForTest(v Repository) { r.repository = v }

func (r *designEventTracker) LeaseForTest() Lease     { return r.lease }
func (r *designEventTracker) LeasePtrForTest() *Lease { return &r.lease }
func (r *designEventTracker) SetLeaseForTest(v Lease) { r.lease = v }

func (r *designEventTracker) ToolsForTest() []agentruntime.RuntimeTool     { return r.tools }
func (r *designEventTracker) ToolsPtrForTest() *[]agentruntime.RuntimeTool { return &r.tools }
func (r *designEventTracker) SetToolsForTest(v []agentruntime.RuntimeTool) { r.tools = v }

func (r *designEventTracker) LeaseTTLForTest() time.Duration     { return r.leaseTTL }
func (r *designEventTracker) LeaseTTLPtrForTest() *time.Duration { return &r.leaseTTL }
func (r *designEventTracker) SetLeaseTTLForTest(v time.Duration) { r.leaseTTL = v }

func (r *dispatchRepositoryError) MessageForTest() string     { return r.message }
func (r *dispatchRepositoryError) MessagePtrForTest() *string { return &r.message }
func (r *dispatchRepositoryError) SetMessageForTest(v string) { r.message = v }

func (r *dispatchRepositoryError) AvailableForTest() []string     { return r.available }
func (r *dispatchRepositoryError) AvailablePtrForTest() *[]string { return &r.available }
func (r *dispatchRepositoryError) SetAvailableForTest(v []string) { r.available = v }

func (r *dispatchTurnBinding) WorkItemIDForTest() string     { return r.workItemID }
func (r *dispatchTurnBinding) WorkItemIDPtrForTest() *string { return &r.workItemID }
func (r *dispatchTurnBinding) SetWorkItemIDForTest(v string) { r.workItemID = v }

func (r *dispatchTurnBinding) RevisionForTest() uint64     { return r.revision }
func (r *dispatchTurnBinding) RevisionPtrForTest() *uint64 { return &r.revision }
func (r *dispatchTurnBinding) SetRevisionForTest(v uint64) { r.revision = v }

func (r *inboxRead) SourceForTest() string     { return r.source }
func (r *inboxRead) SourcePtrForTest() *string { return &r.source }
func (r *inboxRead) SetSourceForTest(v string) { r.source = v }

func (r *inboxRead) BatchForTest() agentconversationv1.InboxBatch     { return r.batch }
func (r *inboxRead) BatchPtrForTest() *agentconversationv1.InboxBatch { return &r.batch }
func (r *inboxRead) SetBatchForTest(v agentconversationv1.InboxBatch) { r.batch = v }

func (r *inboxRead) ErrForTest() error     { return r.err }
func (r *inboxRead) ErrPtrForTest() *error { return &r.err }
func (r *inboxRead) SetErrForTest(v error) { r.err = v }

func (r *knowledgeQueryGuard) TurnForTest() Turn     { return r.turn }
func (r *knowledgeQueryGuard) TurnPtrForTest() *Turn { return &r.turn }
func (r *knowledgeQueryGuard) SetTurnForTest(v Turn) { r.turn = v }

func (r *knowledgeToolScope) TurnForTest() Turn     { return r.turn }
func (r *knowledgeToolScope) TurnPtrForTest() *Turn { return &r.turn }
func (r *knowledgeToolScope) SetTurnForTest(v Turn) { r.turn = v }

func (r *localConnectorTurnContext) CompanionForTest() bool     { return r.companion }
func (r *localConnectorTurnContext) CompanionPtrForTest() *bool { return &r.companion }
func (r *localConnectorTurnContext) SetCompanionForTest(v bool) { r.companion = v }

func (r *localConnectorTurnContext) StatusForTest() localconnector.Status     { return r.status }
func (r *localConnectorTurnContext) StatusPtrForTest() *localconnector.Status { return &r.status }
func (r *localConnectorTurnContext) SetStatusForTest(v localconnector.Status) { r.status = v }

func (r *localQuestionWaiter) StoreForTest() localUserQuestionStore     { return r.store }
func (r *localQuestionWaiter) StorePtrForTest() *localUserQuestionStore { return &r.store }
func (r *localQuestionWaiter) SetStoreForTest(v localUserQuestionStore) { r.store = v }

func (r *localQuestionWaiter) AuthorizeForTest() func(context.Context) error     { return r.authorize }
func (r *localQuestionWaiter) AuthorizePtrForTest() *func(context.Context) error { return &r.authorize }
func (r *localQuestionWaiter) SetAuthorizeForTest(v func(context.Context) error) { r.authorize = v }

func (r *nativeSessionPlan) ContextForTest() string     { return r.context }
func (r *nativeSessionPlan) ContextPtrForTest() *string { return &r.context }
func (r *nativeSessionPlan) SetContextForTest(v string) { r.context = v }

func (r *nativeSessionTelemetry) WorkerForTest() *Worker     { return r.worker }
func (r *nativeSessionTelemetry) WorkerPtrForTest() **Worker { return &r.worker }
func (r *nativeSessionTelemetry) SetWorkerForTest(v *Worker) { r.worker = v }

func (r *nativeSessionTelemetry) LeaseForTest() Lease     { return r.lease }
func (r *nativeSessionTelemetry) LeasePtrForTest() *Lease { return &r.lease }
func (r *nativeSessionTelemetry) SetLeaseForTest(v Lease) { r.lease = v }

func (r *nativeSessionTelemetry) ModelForTest() model.FrozenModel     { return r.model }
func (r *nativeSessionTelemetry) ModelPtrForTest() *model.FrozenModel { return &r.model }
func (r *nativeSessionTelemetry) SetModelForTest(v model.FrozenModel) { r.model = v }

func (r *personalChat) ContextForTest() context.Context     { return r.context }
func (r *personalChat) ContextPtrForTest() *context.Context { return &r.context }
func (r *personalChat) SetContextForTest(v context.Context) { r.context = v }

func (r *pgDetailRecords) TurnsForTest() []conversationpg.Turn     { return r.turns }
func (r *pgDetailRecords) TurnsPtrForTest() *[]conversationpg.Turn { return &r.turns }
func (r *pgDetailRecords) SetTurnsForTest(v []conversationpg.Turn) { r.turns = v }

func (r *pgDetailRecords) EventsForTest() []conversationpg.Event     { return r.events }
func (r *pgDetailRecords) EventsPtrForTest() *[]conversationpg.Event { return &r.events }
func (r *pgDetailRecords) SetEventsForTest(v []conversationpg.Event) { r.events = v }

func (r *pgEventHub) MuPtrForTest() *sync.Mutex { return &r.mu }

func (r *pgEventHub) IdleDelayForTest() time.Duration     { return r.idleDelay }
func (r *pgEventHub) IdleDelayPtrForTest() *time.Duration { return &r.idleDelay }
func (r *pgEventHub) SetIdleDelayForTest(v time.Duration) { r.idleDelay = v }

func (r *pgEventHub) BackoffBaseForTest() time.Duration     { return r.backoffBase }
func (r *pgEventHub) BackoffBasePtrForTest() *time.Duration { return &r.backoffBase }
func (r *pgEventHub) SetBackoffBaseForTest(v time.Duration) { r.backoffBase = v }

func (r *pgEventHub) BackoffMaxForTest() time.Duration     { return r.backoffMax }
func (r *pgEventHub) BackoffMaxPtrForTest() *time.Duration { return &r.backoffMax }
func (r *pgEventHub) SetBackoffMaxForTest(v time.Duration) { r.backoffMax = v }

func (r *pgHistoryMessage) MessageForTest() Message     { return r.message }
func (r *pgHistoryMessage) MessagePtrForTest() *Message { return &r.message }
func (r *pgHistoryMessage) SetMessageForTest(v Message) { r.message = v }

func (r *planExecution) MuPtrForTest() *sync.Mutex { return &r.mu }

func (r *planExecution) StateForTest() planExecutionState     { return r.state }
func (r *planExecution) StatePtrForTest() *planExecutionState { return &r.state }
func (r *planExecution) SetStateForTest(v planExecutionState) { r.state = v }

func (r *planExecution) TrackerForTest() *designEventTracker     { return r.tracker }
func (r *planExecution) TrackerPtrForTest() **designEventTracker { return &r.tracker }
func (r *planExecution) SetTrackerForTest(v *designEventTracker) { r.tracker = v }

func (r *planExecution) RefreshContextForTest() func(context.Context) (context.Context, error) {
	return r.refreshContext
}
func (r *planExecution) RefreshContextPtrForTest() *func(context.Context) (context.Context, error) {
	return &r.refreshContext
}
func (r *planExecution) SetRefreshContextForTest(v func(context.Context) (context.Context, error)) {
	r.refreshContext = v
}

func (r *predictionEntry) TextForTest() string     { return r.text }
func (r *predictionEntry) TextPtrForTest() *string { return &r.text }
func (r *predictionEntry) SetTextForTest(v string) { r.text = v }

func (r *predictionEntry) ExpiresForTest() time.Time     { return r.expires }
func (r *predictionEntry) ExpiresPtrForTest() *time.Time { return &r.expires }
func (r *predictionEntry) SetExpiresForTest(v time.Time) { r.expires = v }

func (r *predictionEntry) ContextForTest() [32]byte     { return r.context }
func (r *predictionEntry) ContextPtrForTest() *[32]byte { return &r.context }
func (r *predictionEntry) SetContextForTest(v [32]byte) { r.context = v }

func (r *predictionKey) WorkspaceForTest() string     { return r.workspace }
func (r *predictionKey) WorkspacePtrForTest() *string { return &r.workspace }
func (r *predictionKey) SetWorkspaceForTest(v string) { r.workspace = v }

func (r *predictionKey) ConversationForTest() string     { return r.conversation }
func (r *predictionKey) ConversationPtrForTest() *string { return &r.conversation }
func (r *predictionKey) SetConversationForTest(v string) { r.conversation = v }

func (r *predictionKey) TurnForTest() string     { return r.turn }
func (r *predictionKey) TurnPtrForTest() *string { return &r.turn }
func (r *predictionKey) SetTurnForTest(v string) { r.turn = v }

func (r *predictionKey) RevisionForTest() uint64     { return r.revision }
func (r *predictionKey) RevisionPtrForTest() *uint64 { return &r.revision }
func (r *predictionKey) SetRevisionForTest(v uint64) { r.revision = v }

func (r *presentationContent) MuPtrForTest() *sync.Mutex { return &r.mu }

func (r *projectThreadScope) ProjectForTest() agentconversationv1.Project     { return r.project }
func (r *projectThreadScope) ProjectPtrForTest() *agentconversationv1.Project { return &r.project }
func (r *projectThreadScope) SetProjectForTest(v agentconversationv1.Project) { r.project = v }

func (r *projectThreadScope) ConversationForTest() Conversation     { return r.conversation }
func (r *projectThreadScope) ConversationPtrForTest() *Conversation { return &r.conversation }
func (r *projectThreadScope) SetConversationForTest(v Conversation) { r.conversation = v }

func (r *proposalFormTool) DefinitionForTest() agentruntime.RuntimeToolDefinition {
	return r.definition
}
func (r *proposalFormTool) DefinitionPtrForTest() *agentruntime.RuntimeToolDefinition {
	return &r.definition
}
func (r *proposalFormTool) SetDefinitionForTest(v agentruntime.RuntimeToolDefinition) {
	r.definition = v
}

func (r *proposalFormTool) ExecutorForTest() agentruntime.RuntimeToolExecutor     { return r.executor }
func (r *proposalFormTool) ExecutorPtrForTest() *agentruntime.RuntimeToolExecutor { return &r.executor }
func (r *proposalFormTool) SetExecutorForTest(v agentruntime.RuntimeToolExecutor) { r.executor = v }

func (r *registeredQueryTool) RegistrationForTest() QueryToolRegistration     { return r.registration }
func (r *registeredQueryTool) RegistrationPtrForTest() *QueryToolRegistration { return &r.registration }
func (r *registeredQueryTool) SetRegistrationForTest(v QueryToolRegistration) { r.registration = v }

func (r *runtimeMCPCall) TurnForTest() string     { return r.turn }
func (r *runtimeMCPCall) TurnPtrForTest() *string { return &r.turn }
func (r *runtimeMCPCall) SetTurnForTest(v string) { r.turn = v }

func (r *runtimeMCPCall) StatusForTest() string     { return r.status }
func (r *runtimeMCPCall) StatusPtrForTest() *string { return &r.status }
func (r *runtimeMCPCall) SetStatusForTest(v string) { r.status = v }

func (r *runtimeMCPProjection) TurnsForTest() map[string]TurnStatus     { return r.turns }
func (r *runtimeMCPProjection) TurnsPtrForTest() *map[string]TurnStatus { return &r.turns }
func (r *runtimeMCPProjection) SetTurnsForTest(v map[string]TurnStatus) { r.turns = v }

func (r *scopedSandboxDiagnosticDelegator) DelegateForTest() SandboxDiagnosticDelegator {
	return r.delegate
}
func (r *scopedSandboxDiagnosticDelegator) DelegatePtrForTest() *SandboxDiagnosticDelegator {
	return &r.delegate
}
func (r *scopedSandboxDiagnosticDelegator) SetDelegateForTest(v SandboxDiagnosticDelegator) {
	r.delegate = v
}

func (r *scopedSandboxDiagnosticDelegator) TargetForTest() *agentbotv1.PlatformAssistantTarget {
	return r.target
}
func (r *scopedSandboxDiagnosticDelegator) TargetPtrForTest() **agentbotv1.PlatformAssistantTarget {
	return &r.target
}
func (r *scopedSandboxDiagnosticDelegator) SetTargetForTest(v *agentbotv1.PlatformAssistantTarget) {
	r.target = v
}

func (r *sessionAuthorizationScope) RunForTest() agentbotv1.RunRequest     { return r.run }
func (r *sessionAuthorizationScope) RunPtrForTest() *agentbotv1.RunRequest { return &r.run }
func (r *sessionAuthorizationScope) SetRunForTest(v agentbotv1.RunRequest) { r.run = v }

func (r *sessionInteractionGate) MuPtrForTest() *sync.Mutex { return &r.mu }

func (r *sessionInteractionKey) WorkspaceForTest() string     { return r.workspace }
func (r *sessionInteractionKey) WorkspacePtrForTest() *string { return &r.workspace }
func (r *sessionInteractionKey) SetWorkspaceForTest(v string) { r.workspace = v }

func (r *sessionInteractionKey) ConversationForTest() string     { return r.conversation }
func (r *sessionInteractionKey) ConversationPtrForTest() *string { return &r.conversation }
func (r *sessionInteractionKey) SetConversationForTest(v string) { r.conversation = v }

func (r *sessionInteractionKey) TurnForTest() string     { return r.turn }
func (r *sessionInteractionKey) TurnPtrForTest() *string { return &r.turn }
func (r *sessionInteractionKey) SetTurnForTest(v string) { r.turn = v }

func (r *sessionToolProfile) PromptForTest() string     { return r.prompt }
func (r *sessionToolProfile) PromptPtrForTest() *string { return &r.prompt }
func (r *sessionToolProfile) SetPromptForTest(v string) { r.prompt = v }

func (r *threadPublicationTool) RunForTest() agentbotv1.RunRequest     { return r.run }
func (r *threadPublicationTool) RunPtrForTest() *agentbotv1.RunRequest { return &r.run }
func (r *threadPublicationTool) SetRunForTest(v agentbotv1.RunRequest) { r.run = v }

func (r *threadPublicationTool) ConversationForTest() agentconversationv1.Conversation {
	return r.conversation
}
func (r *threadPublicationTool) ConversationPtrForTest() *agentconversationv1.Conversation {
	return &r.conversation
}
func (r *threadPublicationTool) SetConversationForTest(v agentconversationv1.Conversation) {
	r.conversation = v
}

func (r *threadPublicationTool) RepositoryForTest() projectRepository     { return r.repository }
func (r *threadPublicationTool) RepositoryPtrForTest() *projectRepository { return &r.repository }
func (r *threadPublicationTool) SetRepositoryForTest(v projectRepository) { r.repository = v }

func (r *threadPublicationTool) EventsForTest() threadPublicationEvents     { return r.events }
func (r *threadPublicationTool) EventsPtrForTest() *threadPublicationEvents { return &r.events }
func (r *threadPublicationTool) SetEventsForTest(v threadPublicationEvents) { r.events = v }

func (r *toolActivityObserver) MuPtrForTest() *sync.Mutex { return &r.mu }

func (r *toolActivityObserver) WriterForTest() toolActivityWriter     { return r.writer }
func (r *toolActivityObserver) WriterPtrForTest() *toolActivityWriter { return &r.writer }
func (r *toolActivityObserver) SetWriterForTest(v toolActivityWriter) { r.writer = v }

func (r *toolActivityObserver) LeaseForTest() Lease     { return r.lease }
func (r *toolActivityObserver) LeasePtrForTest() *Lease { return &r.lease }
func (r *toolActivityObserver) SetLeaseForTest(v Lease) { r.lease = v }

func (recv *Application) ProjectHistoryObservationsForTest(ctx context.Context, principal identity.Principal, detail ConversationDetail) (ConversationDetail, error) {
	return recv.projectHistoryObservations(ctx, principal, detail)
}

func (recv *Application) FreezeInstructionsForTest(ctx context.Context, principal identity.Principal, workspaceID string, projectID string, conversationID string, kind ConversationType) (*InstructionSnapshot, error) {
	return recv.freezeInstructions(ctx, principal, workspaceID, projectID, conversationID, kind)
}

func (recv *Application) AuthorizePersonalProviderTurnForTest(ctx context.Context, p identity.Principal, q SubmitTurnRequest, c Conversation, prior []Turn) error {
	return recv.authorizePersonalProviderTurn(ctx, p, q, c, prior)
}

func (recv *Application) ResolveTurnEmployeeAssignmentForTest(ctx context.Context, principal identity.Principal, request SubmitTurnRequest) (EmployeeAssignment, error) {
	return recv.resolveTurnEmployeeAssignment(ctx, principal, request)
}

func (recv *Application) RestorePlatformAssistantRetryForTest(ctx context.Context, principal identity.Principal, request *SubmitTurnRequest) error {
	return recv.restorePlatformAssistantRetry(ctx, principal, request)
}

func (recv *Application) AssistantDelegationToolsForTest(ctx context.Context, principal identity.Principal, request PlatformAssistantDelegationRequest, target *agentbotv1.PlatformAssistantTarget) ([]agentruntime.RuntimeTool, error) {
	return recv.assistantDelegationTools(ctx, principal, request, target)
}

func (recv *Application) FrozenRunnerDispatchSourceForTest(ctx context.Context, p identity.Principal, record agentconversationv1.ProjectDispatchRecord, source Turn) (Turn, error) {
	return recv.frozenRunnerDispatchSource(ctx, p, record, source)
}

func (recv *Application) ProjectRuntimeCatalogToolForTest(ctx context.Context, principal identity.Principal, turn Turn, raw json.RawMessage) (json.RawMessage, error) {
	return recv.projectRuntimeCatalogTool(ctx, principal, turn, raw)
}

func (recv *Application) SendProjectThreadToolForTest(ctx context.Context, principal identity.Principal, turn Turn, thread agentconversationv1.Thread, key string, text string) (json.RawMessage, error) {
	return recv.sendProjectThreadTool(ctx, principal, turn, thread, key, text)
}

func (recv *Application) DispatchDependenciesReadyForTest(ctx context.Context, p identity.Principal, record *dispatchRecord) (bool, error) {
	return recv.dispatchDependenciesReady(ctx, p, record)
}

func (recv *Application) DispatchCapacityAvailableForTest(ctx context.Context, p identity.Principal, o ProjectThreadDispatchOperation) (bool, error) {
	return recv.dispatchCapacityAvailable(ctx, p, o)
}

func (recv *Application) DispatchPredecessorsReadyForTest(ctx context.Context, p identity.Principal, r *dispatchRecord) (bool, error) {
	return recv.dispatchPredecessorsReady(ctx, p, r)
}

func (recv *Application) AdvanceProjectDispatchForTest(ctx context.Context, p identity.Principal, r *dispatchRecord) error {
	return recv.advanceProjectDispatch(ctx, p, r)
}

func (recv *Application) AdmitProjectDispatchForTest(ctx context.Context, p identity.Principal, r *dispatchRecord, source Turn, scope projectThreadScope) error {
	return recv.admitProjectDispatch(ctx, p, r, source, scope)
}

func (recv *Application) CreateDispatchThreadForTest(ctx context.Context, p identity.Principal, r dispatchRecord) (agentconversationv1.Thread, error) {
	return recv.createDispatchThread(ctx, p, r)
}

func (recv *Application) ValidateThreadExecutionForTest(ctx context.Context, principal identity.Principal, request agentconversationv1.Request) error {
	return recv.validateThreadExecution(ctx, principal, request)
}

func (recv *Application) ProjectThreadToolsForTest(ctx context.Context, principal identity.Principal, turn Turn) ([]agentruntime.RuntimeTool, string, error) {
	return recv.projectThreadTools(ctx, principal, turn)
}

func (recv *Application) ReadProjectWorkContextPageForTest(ctx context.Context, p identity.Principal, turn Turn, scope projectThreadScope, q projectWorkRecallArguments) (agentconversationv1.ProjectWorkRecallResponse, error) {
	return recv.readProjectWorkContextPage(ctx, p, turn, scope, q)
}

func (recv *Application) ReadProjectWorkPageForTest(ctx context.Context, p identity.Principal, turn Turn, scope projectThreadScope, q agentconversationv1.ProjectWorkRecallRequest) (agentconversationv1.ProjectWorkRecallResponse, error) {
	return recv.readProjectWorkPage(ctx, p, turn, scope, q)
}

func (recv *Application) ProjectWorkDirectoryForTest(ctx context.Context, p identity.Principal, turn Turn, scope projectThreadScope, q projectWorkRecallArguments, anchor string) ([]projectWorkSummary, bool, error) {
	return recv.projectWorkDirectory(ctx, p, turn, scope, q, anchor)
}

func (recv *Application) RecallDispatchSourceForTest(ctx context.Context, p identity.Principal, turn Turn, scope projectThreadScope, work agentconversationv1.ProjectWorkRecallThread) (string, error) {
	return recv.recallDispatchSource(ctx, p, turn, scope, work)
}

func (recv *Application) WorkbenchAccessForTest(ctx context.Context, p identity.Principal, q ProjectWorkbenchRequest) (context.Context, identity.Principal, workbenchTarget, error) {
	return recv.workbenchAccess(ctx, p, q)
}

func (recv *Application) MergeWorkbenchDispatchCyclesForTest(ctx context.Context, target workbenchTarget, analytics *agentconversationv1.ProjectAnalytics) error {
	return recv.mergeWorkbenchDispatchCycles(ctx, target, analytics)
}

func (recv *Application) WorkbenchRunnerEventsForTest(ctx context.Context, p identity.Principal, t workbenchTarget, after uint64, s agentconversationv1.ProjectThreadSnapshot) ([]agentconversationv1.ProjectSourceEvent, error) {
	return recv.workbenchRunnerEvents(ctx, p, t, after, s)
}

func (recv *Application) PrepareProjectWorkspaceForTest(ctx context.Context, principal identity.Principal, ws string, conversation string, project string) (conversationworkspace.Binding, error) {
	return recv.prepareProjectWorkspace(ctx, principal, ws, conversation, project)
}

func (recv *Application) ResolveRepositoryBindingsForTest(ctx context.Context, principal identity.Principal, input []agentconversationv1.RepositoryBinding) ([]agentconversationv1.RepositoryBinding, error) {
	return recv.resolveRepositoryBindings(ctx, principal, input)
}

func (recv *Application) ResolveCloneBudgetForTest(ctx context.Context, principal identity.Principal, frozen string) (repositoryclonev1.Budget, error) {
	return recv.resolveCloneBudget(ctx, principal, frozen)
}

func (recv *Application) RuntimeUsageForTest(ctx context.Context, principal identity.Principal, detail ConversationDetail) (*agentbotv1.RuntimeUsage, error) {
	return recv.runtimeUsage(ctx, principal, detail)
}

func (recv *Application) DelegatedSandboxToolsForTest(ctx context.Context, p identity.Principal, request PlatformAssistantDelegationRequest, receipt agentbotv1.PlatformAssistantReceipt, detail ConversationDetail) ([]agentruntime.RuntimeTool, error) {
	return recv.delegatedSandboxTools(ctx, p, request, receipt, detail)
}

func (recv *Application) AuthorizeSandboxSubscriptionForTest(ctx context.Context, p identity.Principal, q SubmitTurnRequest, c Conversation, prior []Turn) error {
	return recv.authorizeSandboxSubscription(ctx, p, q, c, prior)
}

func (recv *Application) LockSandboxSubscriptionForTest(ctx context.Context, p identity.Principal, workspace string, ref ModelRef, previous ModelLock) (ModelLock, error) {
	return recv.lockSandboxSubscription(ctx, p, workspace, ref, previous)
}

func (recv *Application) TurnContextForTest(ctx context.Context, p identity.Principal, q SubmitTurnRequest, request AssembleContextRequest) (PersonalContext, error) {
	return recv.turnContext(ctx, p, q, request)
}

func (recv *Application) InstructionProjectForTest(ctx context.Context, principal identity.Principal, workspace string, project string, conversation string) (agentconversationv1.Project, error) {
	return recv.instructionProject(ctx, principal, workspace, project, conversation)
}

func (recv *Application) LoadProjectThreadForTest(ctx context.Context, principal identity.Principal, workspace string, project string, id string) (agentconversationv1.Thread, error) {
	return recv.loadProjectThread(ctx, principal, workspace, project, id)
}

func (recv *LocalConversationRepository) EnsureLegacyClonesForTest(ctx context.Context, user string, workspace string) error {
	return recv.ensureLegacyClones(ctx, user, workspace)
}

func (recv *LocalConversationRepository) RestartQueuedForTest(ctx context.Context, user string, ws string, conversation string) error {
	return recv.restartQueued(ctx, user, ws, conversation)
}

func (recv *LocalConversationRepository) PgConversationPageForTest(ctx context.Context, owner string, ws string, query agentconversationv1.ConversationListQuery) (ConversationPage, error) {
	return recv.pgConversationPage(ctx, owner, ws, query)
}

func (recv *LocalConversationRepository) PreparePGConversationForTest(ctx context.Context, conv Conversation) (Conversation, error) {
	return recv.preparePGConversation(ctx, conv)
}

func (recv *LocalConversationRepository) AdmitThreadWorkForTest(ctx context.Context, q AcceptRequest, source string) (context.Context, ThreadWorkReceipt, error) {
	return recv.admitThreadWork(ctx, q, source)
}

func (recv *LocalConversationRepository) RecordThreadWorkAcceptanceForTest(ctx context.Context, ticket ThreadWorkReceipt, accepted Acceptance, callErr error) error {
	return recv.recordThreadWorkAcceptance(ctx, ticket, accepted, callErr)
}

func (recv *LocalConversationRepository) PrepareUserThreadContinuationForTest(ctx context.Context, q AcceptRequest, request *agentconversationv1.Accept) error {
	return recv.prepareUserThreadContinuation(ctx, q, request)
}

func (recv *LocalRequestPreparer) ContextSummaryForTest(ctx context.Context, principal identity.Principal, q AcceptRequest) (string, error) {
	return recv.contextSummary(ctx, principal, q)
}

func (recv *PostgresRepository) AssistantInboxForTest(ctx context.Context, user string, workspace string, q agentconversationv1.InboxQuery) (agentconversationv1.InboxBatch, error) {
	return recv.assistantInbox(ctx, user, workspace, q)
}

func (recv *PostgresRepository) RegisterWorkbenchForTest(ctx context.Context, t workbenchTarget) error {
	return recv.RegisterWorkbench(ctx, t)
}

func (recv *PostgresRepository) ReadWorkbenchForTest(ctx context.Context, t workbenchTarget, after uint64, limit int) (workbenchRecord, agentconversationv1.ProjectWorkbenchEvents, error) {
	return recv.ReadWorkbench(ctx, t, after, limit)
}

func (recv *PostgresRepository) WorkbenchDispatchEventsForTest(ctx context.Context, t workbenchTarget, after uint64) ([]agentconversationv1.ProjectSourceEvent, uint64, error) {
	return recv.WorkbenchDispatchEvents(ctx, t, after)
}

func (recv *PostgresRepository) WorkbenchCycleEventsForTest(ctx context.Context, t workbenchTarget) ([]workbenchCycleEvent, error) {
	return recv.WorkbenchCycleEvents(ctx, t)
}

func (recv *PostgresRepository) MarkWorkbenchStaleForTest(ctx context.Context, record workbenchRecord, reason string) error {
	return recv.MarkWorkbenchStale(ctx, record, reason)
}

func (recv *PostgresRepository) CommitWorkbenchForTest(ctx context.Context, old workbenchRecord, s agentconversationv1.ProjectWorkbenchSnapshot, sources []agentconversationv1.ProjectSourceEvent, dispatchCursor uint64) (agentconversationv1.ProjectWorkbenchSnapshot, error) {
	return recv.CommitWorkbench(ctx, old, s, sources, dispatchCursor)
}

func (r workbenchRecord) RefreshedAtForTest() time.Time {
	return r.refreshedAt
}

func (r workbenchRecord) AsClaimedForTest() workbenchRecord {
	r.claimed = true
	return r
}

func (recv *PostgresRepository) ConversationEventsAfterForTest(ctx context.Context, userID string, workspaceID string, conversationID string, afterCursor uint64) ([]Event, error) {
	return recv.conversationEventsAfter(ctx, userID, workspaceID, conversationID, afterCursor)
}

func (recv *ProposalService) ProposeAssetPublishForTest(ctx context.Context, request ProposeActionRequest) (ActionProposal, error) {
	return recv.proposeAssetPublish(ctx, request)
}

func (recv *ProposalService) ProposeWorkflowForTest(ctx context.Context, request ProposeActionRequest) (ActionProposal, error) {
	return recv.proposeWorkflow(ctx, request)
}

func (recv *RepositoryCloneWorker) RunForTest(ctx context.Context) {
	recv.run(ctx)
}

func (recv *SandboxWakeWorker) DrainReadyForTest(ctx context.Context) {
	recv.drainReady(ctx)
}

func (recv *SandboxWakeWorker) ProcessNextForTest(ctx context.Context) (bool, error) {
	return recv.processNext(ctx)
}

func (recv *Worker) ResolveEinoMCPToolsForTest(ctx context.Context, principal identity.Principal, turn Turn) ([]agentruntime.RuntimeTool, string, error) {
	return recv.resolveEinoMCPTools(ctx, principal, turn)
}

func (recv *Worker) EffectiveTurnMCPServersForTest(ctx context.Context, principal identity.Principal, turn Turn) ([]agentbotv1.MCPServer, error) {
	return recv.effectiveTurnMCPServers(ctx, principal, turn)
}

func BuiltinLarkMCPAssetIDForTest() string {
	return builtinLarkMCPAssetID()
}

func (recv *Worker) SessionToolsForTest(ctx context.Context, principal identity.Principal, tracker *designEventTracker, profile sessionToolProfile) ([]agentruntime.RuntimeTool, string, error) {
	return recv.sessionTools(ctx, principal, tracker, profile)
}

func (recv *Worker) GroupMemoryToolsForTest(ctx context.Context, p identity.Principal, turn Turn) ([]agentruntime.RuntimeTool, error) {
	return recv.groupMemoryTools(ctx, p, turn)
}

func (recv *Worker) ExecuteGroupMemoryForTest(ctx context.Context, turn Turn, group string, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
	return recv.executeGroupMemory(ctx, turn, group, call)
}

func (recv *Worker) ListGroupMemoriesForTest(ctx context.Context, p identity.Principal, group string, input groupMemoryInput) (json.RawMessage, error) {
	return recv.listGroupMemories(ctx, p, group, input)
}

func (recv *Worker) RememberGroupMemoryForTest(ctx context.Context, p identity.Principal, turn Turn, group string, input groupMemoryInput, callID string) (json.RawMessage, error) {
	return recv.rememberGroupMemory(ctx, p, turn, group, input, callID)
}

func (recv *Worker) LocalLarkAuthorizationReporterForTest(turn Turn) func(context.Context, clibroker.AuthorizationRequired) error {
	return recv.localLarkAuthorizationReporter(turn)
}

func (recv *Worker) DevelopmentLocalConnectorToolsForTest(ctx context.Context, principal identity.Principal, turn Turn) ([]agentruntime.RuntimeTool, string) {
	return recv.developmentLocalConnectorTools(ctx, principal, turn)
}

func (recv *Worker) ExecuteLocalConnectorToolForTest(ctx context.Context, principal identity.Principal, turn Turn, lcCtx localConnectorTurnContext, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
	return recv.executeLocalConnectorTool(ctx, principal, turn, lcCtx, call)
}

func (recv *Worker) ExecLocalWriteFileForTest(ctx context.Context, userID string, turn Turn, status localconnector.Status, lcCtx localConnectorTurnContext, raw json.RawMessage) (json.RawMessage, error) {
	return recv.execLocalWriteFile(ctx, userID, turn, status, lcCtx, raw)
}

func (recv *Worker) ExecLocalCommandForTest(ctx context.Context, userID string, turn Turn, status localconnector.Status, lcCtx localConnectorTurnContext, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
	return recv.execLocalCommand(ctx, userID, turn, status, lcCtx, call)
}

func (recv *Worker) LocalAssistantOperationToolsForTest(ctx context.Context, p identity.Principal, run agentbotv1.RunRequest, accepted agentconversationv1.Accept, turn Turn, askUser agentruntime.RuntimeTool) ([]agentruntime.RuntimeTool, string, error) {
	return recv.localAssistantOperationTools(ctx, p, run, accepted, turn, askUser)
}

func (recv *Worker) AuthorizeLocalProjectToolForTest(ctx context.Context, scope sessionAuthorizationScope, name string) error {
	return recv.authorizeLocalProjectTool(ctx, scope, name)
}

func (recv *Worker) NativeThreadLoopAllowedForTest(ctx context.Context, principal identity.Principal, turn Turn, coordinator bool) (bool, error) {
	return recv.nativeThreadLoopAllowed(ctx, principal, turn, coordinator)
}

func (recv *Worker) ResolveWorkerQueriesForTest(ctx context.Context, turn Turn, kind ConversationType) ([]AuthorizedQueryTool, error) {
	return recv.resolveWorkerQueries(ctx, turn, kind)
}

func (recv *Worker) FallbackAssistantCapabilitiesForTest(ctx context.Context, kind ConversationType, lease Lease, queries []AuthorizedQueryTool, tracker *designEventTracker) (assistantFallbackCapabilities, error) {
	return recv.fallbackAssistantCapabilities(ctx, kind, lease, queries, tracker)
}

func (recv *Worker) PlatformAssistantToolsForTest(turn Turn, record assistantDelegationRecorder) ([]agentruntime.RuntimeTool, error) {
	return recv.platformAssistantTools(turn, record)
}

func (recv *Worker) ResolveProjectToolsForTest(ctx context.Context, principal identity.Principal, turn Turn) ([]agentruntime.RuntimeTool, string, error) {
	return recv.resolveProjectTools(ctx, principal, turn)
}

func (recv *Worker) BaseRuntimeToolsForTest(ctx context.Context, principal identity.Principal, turn Turn, projects bool) ([]agentruntime.RuntimeTool, string, error) {
	return recv.baseRuntimeTools(ctx, principal, turn, projects)
}

func (recv *Worker) LocalProjectToolsForTest(ctx context.Context, principal identity.Principal, run agentbotv1.RunRequest, turn Turn, project string) ([]agentruntime.RuntimeTool, string, error) {
	return recv.localProjectTools(ctx, principal, run, turn, project)
}

func (recv *Worker) RuntimeObserverForTest(lease Lease, conversation ConversationDetail, model model.FrozenModel, abort context.CancelFunc) (agentruntime.RuntimeObserver, func() error) {
	return recv.runtimeObserver(lease, conversation, model, abort)
}

func (recv *Worker) OpenSandboxDiagnosticQueriesForTest(ctx context.Context, p identity.Principal, turn Turn, request sandboxdiagnostic.Request) (sandboxdiagnostic.Request, func(), error) {
	return recv.openSandboxDiagnosticQueries(ctx, p, turn, request)
}

func (recv *Worker) SandboxDiagnosticToolsForTest(turn Turn, record assistantDelegationRecorder) ([]agentruntime.RuntimeTool, error) {
	return recv.sandboxDiagnosticTools(turn, record)
}

func (recv *Worker) LocalSkybotScheduleToolsForTest(scope skybotScheduleToolScope, scheduledTurn bool, ask agentruntime.RuntimeTool, authorize func(context.Context) error, emit skybotScheduleEventEmitter) ([]agentruntime.RuntimeTool, string, error) {
	return recv.localSkybotScheduleTools(scope, scheduledTurn, ask, authorize, emit)
}

func (recv *Worker) SelectedMCPServersForTest(ctx context.Context, p identity.Principal, turn Turn) ([]agentbotv1.MCPServer, error) {
	return recv.selectedMCPServers(ctx, p, turn)
}

func (recv *Worker) LocalThreadPublicationToolsForTest(principal identity.Principal, run agentbotv1.RunRequest, accepted agentconversationv1.Accept) ([]agentruntime.RuntimeTool, error) {
	return recv.localThreadPublicationTools(principal, run, accepted)
}

func (recv *Worker) TurnMessageForTest(detail ConversationDetail, messageID string) Message {
	return recv.turnMessage(detail, messageID)
}

func (recv *WorkflowProposalTools) ResolveWorkflowModelForTest(ctx context.Context, principal identity.Principal, turn Turn, request *taskcontract.CreateRequest) error {
	return recv.resolveWorkflowModel(ctx, principal, turn, request)
}

func (recv *WorkflowProposalTools) PrepareForTest(ctx context.Context, principal identity.Principal, turn Turn, raw json.RawMessage) (json.RawMessage, error) {
	return recv.prepare(ctx, principal, turn, raw)
}

func (recv *WorkflowProposalTools) MaybeExecuteForTest(ctx context.Context, principal identity.Principal, turn Turn, proposal ActionProposal) (json.RawMessage, error) {
	return recv.maybeExecute(ctx, principal, turn, proposal)
}

func (recv *composerPredictions) AcquireForTest(key predictionKey, fingerprint [32]byte) (string, bool, error) {
	return recv.acquire(key, fingerprint)
}

func (recv *composerPredictions) ReleaseForTest(key predictionKey) {
	recv.release(key)
}

func (recv *composerPredictions) StoreForTest(key predictionKey, fingerprint [32]byte, text string) {
	recv.store(key, fingerprint, text)
}

func (recv *designEventTracker) AppendEventForTest(ctx context.Context, eventType EventType, output json.RawMessage) error {
	return recv.appendEvent(ctx, eventType, output)
}

func (recv *designEventTracker) CurrentLeaseForTest() Lease {
	return recv.currentLease()
}

func (recv *designEventTracker) ReportLarkAuthorizationForTest(ctx context.Context, required clibroker.AuthorizationRequired) error {
	return recv.reportLarkAuthorization(ctx, required)
}

func (recv localQuestionWaiter) InterruptForTest(ctx context.Context, questionID string) {
	recv.interrupt(ctx, questionID)
}

func (recv localQuestionWaiter) WaitForTest(ctx context.Context, question userquestionv1.Question) (userquestionv1.Question, error) {
	return recv.wait(ctx, question)
}

func (recv localQuestionWaiter) RefreshForTest(ctx context.Context, questionID string, heartbeat time.Time) (userquestionv1.Question, time.Time, error) {
	return recv.refresh(ctx, questionID, heartbeat)
}

func (recv *nativeSessionTelemetry) RecordUsageForTest(ctx context.Context, event agentbotv1.Event, at time.Time) {
	recv.recordUsage(ctx, event, at)
}

func (recv *pgEventHub) SubscribeForTest(ctx context.Context, convID string) (<-chan struct{}, func()) {
	return recv.subscribe(ctx, convID)
}

func (recv *pgEventHub) CloseForTest() {
	recv.close()
}

func (recv *pgEventHub) DispatchForTest(payload string) {
	recv.dispatch(payload)
}

func (recv *planExecution) CompletePlanForTest() bool {
	return recv.completePlan()
}

func (recv *planExecution) ToolsForTest(request agentruntime.RuntimeRequest) ([]agentruntime.RuntimeTool, error) {
	return recv.tools(request)
}

func (recv *planExecution) RunForTest(ctx context.Context, runtime agentruntime.Runtime, request agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
	return recv.run(ctx, runtime, request)
}

func (recv *planExecution) ProgressTextForTest() (string, error) {
	return recv.progressText()
}

func (recv *runtimeMCPProjection) ObservePlatformForTest(turn string, event agentbotv1.RuntimeUsageEvent) {
	recv.observePlatform(turn, event)
}

func (recv *runtimeMCPProjection) ObserveForTest(key string, turn string, id string, name string, version string, status string) {
	recv.observe(key, turn, id, name, version, status)
}

func (recv *runtimeMCPProjection) ResultForTest() []agentbotv1.RuntimeMCPUsage {
	return recv.result()
}

func (recv *sessionInteractionGate) AcquireForTest(owner string, retry bool) bool {
	return recv.acquire(owner, retry)
}

func (recv *sessionInteractionGate) ReleaseForTest(owner string) bool {
	return recv.release(owner)
}

func NativeWorkspaceInstructionsForTest(coordinator bool) string {
	return nativeWorkspaceInstructions(coordinator)
}
