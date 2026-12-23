package sandboxdiagnostics

import (
	"context"
	"encoding/json"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	developmentenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/development"
	diagnostics "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/diagnostics"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
)

type PrincipalResolver interface {
	ResolveActivePrincipal(context.Context, string) (iam.Principal, error)
}

type MethodProvider interface {
	Methods(context.Context, iam.Principal, sandboxdiagnostic.Request) ([]sandboxdiagnostic.ExecutableScript, error)
	Recheck(context.Context, iam.Principal, sandboxdiagnostic.Request, sandboxdiagnostic.ExecutionArtifact) error
}

type MethodIdentity struct {
	MethodID           string          `json:"methodId"`
	MethodRevision     string          `json:"methodRevision"`
	MethodSourceDigest string          `json:"methodSourceDigest"`
	InputSchema        json.RawMessage `json:"inputSchema"`
	RequiredTools      []string        `json:"requiredTools"`
}

type Transport interface {
	Diagnose(context.Context, diagnostics.Endpoint, sandboxdiagnostic.Request) (sandboxdiagnostic.Report, error)
}

type Development interface {
	Get(context.Context, iam.Principal) (developmentenvironment.Environment, error)
	ConversationWorkspaceEndpointForTarget(context.Context, iam.Principal, string, uint64) (string, uint64, error)
}

type TaskTargets interface {
	DiagnosticTarget(context.Context, iam.Principal, sandboxdiagnostic.Target) (sandboxdiagnostic.Target, diagnostics.Endpoint, []sandboxdiagnostic.Evidence, error)
}

type Resources interface {
	SavedCloneDiagnosticEvidence(context.Context, iam.Principal, sandboxdiagnostic.Target) ([]sandboxdiagnostic.Evidence, error)
	GetConversation(context.Context, iam.Principal, string, string) (workspaceagent.ConversationDetail, error)
	ProjectOperation(context.Context, iam.Principal, api.Request) (json.RawMessage, error)
}
