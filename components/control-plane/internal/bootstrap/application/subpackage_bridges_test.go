package application

import (
	"context"
	"strings"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/chatbridge"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/integrations"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	skillbundle "github.com/SkyMythos-ai/fusion-harness/libraries/platform/capabilitybundle"
)

type (
	chatMemberMCPUsageAuthorizer = chatbridge.ChatMemberMCPUsageAuthorizer
	chatSkillResolver            = chatbridge.ChatSkillResolver
	groupSandboxWorks            = chatbridge.GroupSandboxWorks
	larkInteractionBridge        = chatbridge.LarkInteractionBridge
	threadUsageFact              = chatbridge.ThreadUsageFact

	clusterApplier       = integrations.ClusterApplier
	documentSyncHTTP     = integrations.DocumentSyncHTTP
	larkFlowChatBindings = integrations.LarkFlowChatBindings
	larkFlowDeliveries   = integrations.LarkFlowDeliveries
)

const (
	flowIngressRootEnv      = integrations.FlowIngressRootEnv
	trackerOAuthRedirectEnv = integrations.TrackerOAuthRedirectEnv
)

var (
	larkChatAllowlist    = chatbridge.LarkChatAllowlist
	legacyMemberMCPID    = chatbridge.LegacyMemberMCPID
	threadExecutionUsage = chatbridge.ThreadExecutionUsage

	builtinMCPPolicyHandler             = integrations.BuiltinMCPPolicyHandler
	configureFlowScheduler              = integrations.ConfigureFlowScheduler
	flowGroupChats                      = integrations.FlowGroupChats
	flowIngressBaseURL                  = integrations.FlowIngressBaseURL
	flowIngressRootSecret               = integrations.FlowIngressRootSecret
	gitOAuthServiceOption               = integrations.GitOAuthServiceOption
	listWorkspaceTasks                  = integrations.ListWorkspaceTasks
	officialMCPID                       = integrations.OfficialMCPID
	officialMCPs                        = integrations.OfficialMCPs
	personalPlanningModels              = integrations.PersonalPlanningModels
	reconcileRunnerDispatchPreparations = integrations.ReconcileRunnerDispatchPreparations
	startFlowScheduler                  = integrations.StartFlowScheduler
	trackerOAuthServiceOption           = integrations.TrackerOAuthServiceOption
	trackerOAuthSettings                = integrations.TrackerOAuthSettings
	withTaskPlanningModel               = integrations.WithTaskPlanningModel
)

type chatBundleStub struct {
	request capabilityregistry.ReleaseBundleRequest
	bundle  *capabilityregistry.InstallableSkillBundle
	err     error
}

func (s *chatBundleStub) GetInstallableSkillBundle(_ context.Context, _ iam.Principal, q capabilityregistry.ReleaseBundleRequest) (capabilityregistry.InstallableSkillBundle, error) {
	s.request = q
	if s.bundle != nil {
		return *s.bundle, s.err
	}
	return capabilityregistry.InstallableSkillBundle{Name: "真实技能", SHA256: strings.Repeat("f", 64), Files: []skillbundle.File{
		{Path: "SKILL.md", Mode: 0o644, Content: []byte("已发布正文")},
		{Path: "references/contract.md", Mode: 0o644, Content: []byte("冻结引用")},
		{Path: "scripts/check.sh", Mode: 0o755, Content: []byte("#!/bin/sh\nexit 0\n")},
		{Path: "assets/data.bin", Mode: 0o644, Content: []byte{0xff, 0x00}},
	}}, s.err
}

func legacyDocumentPrincipal(role iam.WorkspaceRole) iam.Principal {
	return iam.Principal{SubjectID: "owner", Status: iam.UserActive, WorkspaceIDs: []string{"ws"}, Memberships: []iam.Membership{{UserID: "owner", WorkspaceID: "ws", Role: role}}}
}
