package remotetask

import (
	"context"
	"errors"
	"testing"

	task "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	policy "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/policy"
	port "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	gateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	queue "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

func TestComposerModelRejectsGatewayCredentialAndQuotaDrift(t *testing.T) {
	m, _, p, record := composerManagerFixture(t)
	ref := &task.ModelRef{GatewayID: record.Model.GatewayID, Model: "different"}
	for _, scenario := range []string{"quota", "missing-policy", "policy-error", "resolve-error", "credential", "protocol"} {
		m.modelPolicies = allowTaskModelsForTest{}
		resolved := gateway.ResolvedModel{GatewayID: record.Model.GatewayID, GatewayRevision: record.Model.GatewayRevision, CredentialRevision: record.Model.CredentialRevision, ProviderID: record.Model.ProviderID, Model: "different", ModelID: "different", Protocol: queue.ModelProtocolOpenAIResponses, SupportedProtocols: []queue.ModelProtocol{queue.ModelProtocolOpenAIResponses}}
		m.resolveModel = func(context.Context, string, gateway.ModelRef) (gateway.ResolvedModel, error) { return resolved, nil }
		switch scenario {
		case "quota":
			m.modelPolicies = limitedSessionModelPolicies{}
		case "missing-policy":
			m.modelPolicies = nil
		case "policy-error":
			m.modelPolicies = &creationModelPolicies{err: errors.New("policy unavailable")}
		case "resolve-error":
			m.resolveModel = func(context.Context, string, gateway.ModelRef) (gateway.ResolvedModel, error) {
				return gateway.ResolvedModel{}, errors.New("personal credential revoked")
			}
		case "credential":
			resolved.CredentialRevision++
		case "protocol":
			resolved.Protocol = queue.ModelProtocolAnthropicMessages
			resolved.SupportedProtocols = []queue.ModelProtocol{queue.ModelProtocolAnthropicMessages}
		}
		if _, _, err := m.composerModel(t.Context(), p, record.Request, record.TaskID, ref); err == nil {
			t.Fatal("model drift accepted", scenario)
		}
	}
	if _, _, err := m.composerModel(t.Context(), p, record.Request, "foreign", nil); !errors.Is(err, ErrTaskNotFound) {
		t.Fatal(err)
	}
	record.Model.Source = "local_cli"
	record.Model.GatewayID = ""
	m.records[record.TaskID] = record
	if _, _, err := m.composerModel(t.Context(), p, record.Request, record.TaskID, ref); !errors.Is(err, task.ErrSessionModelUnavailable) {
		t.Fatal("cloud model accepted by local CLI", err)
	}
	if _, _, err := m.composerModel(t.Context(), p, record.Request, record.TaskID, nil); err != nil {
		t.Fatal(err)
	}
}

func TestComposerUnavailableRouteAndRevokedSelectionsNeverReachRunner(t *testing.T) {
	m, r, p, record := composerManagerFixture(t)
	q := task.SessionComposerMessage{WorkspaceID: record.WorkspaceID, TaskID: record.TaskID, WorkNodeID: "code", SessionID: "native", MessageID: "one", Message: "text"}
	if err := m.SetSessionComposerResolver(nil); err == nil {
		t.Fatal("nil resolver")
	}
	if err := m.SetSessionMembersResolver(nil); err == nil {
		t.Fatal("nil members")
	}
	invalid := q
	invalid.Message = " "
	if _, err := m.SendComposerMessage(t.Context(), p, invalid); err == nil {
		t.Fatal("empty message admitted")
	}
	q.Composer = &native.ComposerSelection{Skills: []native.CapabilityReference{{ID: "skill", Version: "1"}}}
	if _, err := m.SendComposerMessage(t.Context(), p, q); !errors.Is(err, task.ErrSessionModelUnavailable) {
		t.Fatal(err)
	}
	resolver := &composerResolver{err: policy.ErrForbidden}
	m.sessionComposer = resolver
	if _, err := m.SendComposerMessage(t.Context(), p, q); !errors.Is(err, policy.ErrForbidden) {
		t.Fatal(err)
	}
	resolver.err = nil
	q.Composer.Agents = []native.CapabilityReference{{ID: "member", Version: "1"}}
	if _, err := m.SendComposerMessage(t.Context(), p, q); !errors.Is(err, task.ErrSessionModelUnavailable) {
		t.Fatal(err)
	}
	if len(r.commands) != 0 {
		t.Fatal("rejected input reached runner")
	}
	r.state.Items = []queue.SessionQueueItem{{ID: "done", Status: "succeeded"}, {ID: "bad", Status: "queued", Model: []byte(`{`)}}
	control := task.SessionComposerControl{WorkspaceID: q.WorkspaceID, TaskID: q.TaskID, WorkNodeID: q.WorkNodeID}
	control.Action = "resume"
	if _, err := m.ControlSessionQueue(t.Context(), p, control); !errors.Is(err, task.ErrSessionContinuationUnavailable) {
		t.Fatal("malformed frozen model resumed", err)
	}
	if _, err := m.composerGrants(t.Context(), p, r.state); !errors.Is(err, task.ErrSessionModelUnavailable) {
		t.Fatal(err)
	}
	m.routes[record.TaskID].lost = true
	if _, err := m.ReadSessionComposer(t.Context(), p, task.SessionComposerQuery{WorkspaceID: q.WorkspaceID, TaskID: q.TaskID}); !errors.Is(err, task.ErrSessionContinuationUnavailable) {
		t.Fatal(err)
	}
	m.routes[record.TaskID].lost = false
	m.routes[record.TaskID].runner = &struct{ port.Client }{}
	if _, err := m.ReadSessionComposer(t.Context(), p, task.SessionComposerQuery{WorkspaceID: q.WorkspaceID, TaskID: q.TaskID}); !errors.Is(err, task.ErrSessionContinuationUnavailable) {
		t.Fatal(err)
	}
}
