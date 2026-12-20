package workspaceagent

// DispatchRecord exposes dispatchRecord for internal/testsupport/chattest.
type DispatchRecord = dispatchRecord

const ArchivedConversationPreviewMaxRunes = archivedConversationPreviewMaxRunes

var (
	CloneExecutionPreferences                  = cloneExecutionPreferences
	NormalizeUpdateExecutionPreferencesRequest = normalizeUpdateExecutionPreferencesRequest
	AcceptedActionMode                         = acceptedActionMode
	ValidAgentRuntime                          = validAgentRuntime
	ValidAccept                                = validAccept
	AcceptanceActionMode                       = acceptanceActionMode
	SameSkillReferences                        = sameSkillReferences
	ValidateQuestionContinuation               = validateQuestionContinuation
	AppendAssistantFeature                     = appendAssistantFeature
	FirstAssistantFeature                      = firstAssistantFeature
	CloneSkillReferences                       = cloneSkillReferences
	FreezeAcceptedActionMode                   = freezeAcceptedActionMode
	CloneMessageContent                        = cloneMessageContent
	ProjectConversationMessages                = projectConversationMessages
	ValidLeaseTTL                              = validLeaseTTL
	PGMessageCursor                            = pgMessageCursor
	NextMonotonicDeliveredAt                   = nextMonotonicDeliveredAt
	ValidAssistantMessage                      = validAssistantMessage
	EnrichTurnEventData                        = enrichTurnEventData
	CloneThinking                              = cloneThinking
	CloneMCPSelection                          = cloneMCPSelection
	CloneInstructions                          = cloneInstructions
	CloneDesignSession                         = cloneDesignSession
	ContextResetKey                            = contextResetKey
	ValidRecallQuery                           = validRecallQuery
	RecallBefore                               = recallBefore
	ProjectRecallTurn                          = projectRecallTurn
	RecallPage                                 = recallPage
	QueueStateTransition                       = queueStateTransition
	NormalizeRuntimeSettings                   = normalizeRuntimeSettings
	ValidAssistantTurnTimeoutMinutes           = validAssistantTurnTimeoutMinutes
	IsQuickChatRecord                          = isQuickChatRecord
	ValidToolActivity                          = validToolActivity
	NormalizeWaitRecordForInsert               = normalizeWaitRecordForInsert
	NormalizeGrant                             = normalizeGrant
	GrantMatchesWait                           = grantMatchesWait
	ClampRevisionInt64                         = clampRevisionInt64
	NewScheduleID                              = newID
	DispatchScopeKey                           = dispatchScopeKey
	DispatchWorkKey                            = dispatchWorkKey
	ValidNextDispatch                          = validNextDispatch
	ValidateDispatchDependencies               = validateDispatchDependencies
	DispatchRunnable                           = dispatchRunnable
	DispatchSaveRevision                       = dispatchSaveRevision
	DispatchHash                               = dispatchHash
	DispatchPayload                            = dispatchPayload
	RunnerAuthorityKey                         = runnerAuthorityKey
	RunnerDecisionKey                          = runnerDecisionKey
	NormalizeFinalTriage                       = normalizeFinalTriage
	ApplyNextFireState                         = applyNextFireState
	ValidUpdate                                = validUpdate
	Token                                      = token
	CloneJSON                                  = cloneJSON
)
