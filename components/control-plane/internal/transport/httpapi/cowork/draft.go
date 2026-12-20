package agentshttp

import (
	"net/http"
	"strconv"

	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func (h Handler) saveDefinition(r *http.Request, principal iam.Principal, request command) (agentsservice.FlowRecord, error) {
	ctx := r.Context()
	if request.RestoreDraftRevision != 0 {
		if !request.DraftOnly || request.ConversionSourceDigest != "" {
			return agentsservice.FlowRecord{}, agentsservice.ErrInvalid
		}
		return h.Service.RestoreFlowDraft(ctx, principal, request.WorkspaceID, request.Definition.ID,
			request.ExpectedRevision, request.RestoreDraftRevision, r.Header.Get("Idempotency-Key"))
	}
	if request.DraftOnly {
		return h.Service.SaveFlow(ctx, principal, request.Definition.Definition, request.ExpectedRevision, request.ConversionSourceDigest)
	}
	return h.Service.SaveCurrentFlow(ctx, principal, request.Definition.Definition, request.ExpectedRevision, request.ConversionSourceDigest)
}

func (h Handler) assignNode(r *http.Request, p iam.Principal, workspace string, request command) (automation.Definition, error) {
	if (request.AgentRef == nil) == (request.ManagedAgentRef == nil) {
		return automation.Definition{}, agentsservice.ErrInvalid
	}
	key := r.Header.Get("Idempotency-Key")
	if request.ManagedAgentRef != nil {
		return h.Service.AssignManagedAgent(r.Context(), p, key, agentsservice.ManagedAssignment{
			WorkspaceID: workspace, DefinitionID: request.DefinitionID, NodeID: request.NodeID,
			ManagedAgentRef: *request.ManagedAgentRef, ExpectedRevision: request.ExpectedRevision,
		})
	}
	return h.Service.AssignHubAgent(r.Context(), p, key, agentsservice.Assignment{
		WorkspaceID: workspace, DefinitionID: request.DefinitionID, NodeID: request.NodeID,
		AgentRef: *request.AgentRef, ExpectedRevision: request.ExpectedRevision,
	})
}

func (h Handler) getDefinition(r *http.Request, p iam.Principal, workspace string) (agentsservice.FlowRecord, error) {
	query := r.URL.Query()
	id := query.Get("definitionId")
	if query.Get("conversionPreview") != "true" {
		return h.Service.GetFlow(r.Context(), p, workspace, id)
	}
	var source uint64
	if revision := query.Get("sourceRevision"); revision != "" {
		var err error
		source, err = strconv.ParseUint(revision, 10, 64)
		if err != nil || source == 0 {
			return agentsservice.FlowRecord{}, agentsservice.ErrInvalid
		}
	}
	return h.Service.GetFlowConversionPreview(r.Context(), p, workspace, id, source)
}

func (h Handler) publishDefinition(r *http.Request, p iam.Principal, workspace string, request command) (automation.Revision, error) {
	if request.RestoreRevision != 0 {
		return h.Service.RestoreFlowRevision(r.Context(), p, workspace, request.DefinitionID, request.ExpectedRevision, request.RestoreRevision, r.Header.Get("Idempotency-Key"))
	}
	return h.Service.Publish(r.Context(), p, workspace, request.DefinitionID, request.ExpectedRevision)
}
