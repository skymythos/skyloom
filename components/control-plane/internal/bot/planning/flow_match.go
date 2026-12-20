package flowplanner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
	"sync"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
)

var errInvalidFlowMatch = errors.New("invalid flow match evidence")

const maxFlowMatchReasonBytes = 4096

// flowMatchSession confines the matching model to Flow discovery and keeps a
// deterministic ledger of the evidence needed to authorize its decision.
type flowMatchSession struct {
	inner PlanningToolSession

	mu          sync.Mutex
	definitions []agentruntime.RuntimeToolDefinition
	candidates  map[string]PlanningAssetReference
	details     map[string]json.RawMessage
	responses   map[string]json.RawMessage
	searched    bool
	hadError    bool
	activeCalls int
}

func newFlowMatchSession(inner PlanningToolSession) *flowMatchSession {
	session := &flowMatchSession{
		inner:      inner,
		candidates: make(map[string]PlanningAssetReference),
		details:    make(map[string]json.RawMessage),
		responses:  make(map[string]json.RawMessage),
	}
	if inner == nil {
		session.hadError = true
		return session
	}
	for _, definition := range inner.ToolDefinitions() {
		if definition.Version == PlanningToolVersion &&
			(definition.Name == PlanningToolFlowSearch || definition.Name == PlanningToolFlowGet) {
			definition.InputSchema = bytes.Clone(definition.InputSchema)
			definition.OutputSchema = bytes.Clone(definition.OutputSchema)
			session.definitions = append(session.definitions, definition)
		}
	}
	return session
}

func (session *flowMatchSession) ToolDefinitions() []agentruntime.RuntimeToolDefinition {
	if session == nil {
		return nil
	}
	session.mu.Lock()
	defer session.mu.Unlock()
	result := make([]agentruntime.RuntimeToolDefinition, len(session.definitions))
	for index, definition := range session.definitions {
		definition.InputSchema = bytes.Clone(definition.InputSchema)
		definition.OutputSchema = bytes.Clone(definition.OutputSchema)
		result[index] = definition
	}
	return result
}

func (session *flowMatchSession) ExecuteRuntimeTool(ctx context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
	if session == nil || session.inner == nil {
		return nil, errInvalidFlowMatch
	}
	definition, ok := session.definition(call.Name)
	if !ok {
		session.recordError()
		return nil, errInvalidFlowMatch
	}
	session.mu.Lock()
	session.activeCalls++
	session.mu.Unlock()
	defer func() {
		session.mu.Lock()
		session.activeCalls--
		session.mu.Unlock()
	}()

	var requested PlanningAssetReference
	if call.Name == PlanningToolFlowGet+"__"+PlanningToolVersion {
		var input struct {
			WorkspaceID string `json:"workspaceId"`
			Name        string `json:"name"`
			Version     string `json:"version"`
			Digest      string `json:"digest"`
		}
		if decodeStrict(call.Arguments, &input) != nil {
			session.recordError()
			return nil, errInvalidFlowMatch
		}
		requested = PlanningAssetReference{Kind: PlanningAssetFlow, Name: input.Name, Version: input.Version, Digest: input.Digest}
		if !validFlowMatchReference(requested) || !session.hasCandidate(requested) {
			session.recordError()
			return nil, errInvalidFlowMatch
		}
		if cached, ok := session.cachedResponse(requested); ok {
			return cached, nil
		}
	}

	// The underlying session may perform network I/O. Never hold the ledger lock
	// across this call, so independent searches and exact gets can run in parallel.
	output, err := session.inner.ExecuteRuntimeTool(ctx, call)
	if err != nil || len(output) > definition.MaxOutputBytes {
		session.recordError()
		return nil, errInvalidFlowMatch
	}

	if call.Name == PlanningToolFlowSearch+"__"+PlanningToolVersion {
		var results []map[string]json.RawMessage
		if decodeStrict(output, &results) != nil || results == nil {
			session.recordError()
			return nil, errInvalidFlowMatch
		}
		references := make([]PlanningAssetReference, 0, len(results))
		for _, result := range results {
			var reference PlanningAssetReference
			if decodeStrict(result["reference"], &reference) != nil || !validFlowMatchReference(reference) {
				session.recordError()
				return nil, errInvalidFlowMatch
			}
			references = append(references, reference)
		}
		session.mu.Lock()
		for _, reference := range references {
			session.candidates[flowMatchReferenceKey(reference)] = reference
		}
		session.searched = true
		session.mu.Unlock()
		return bytes.Clone(output), nil
	}

	var detail map[string]json.RawMessage
	var returned PlanningAssetReference
	if decodeStrict(output, &detail) != nil || decodeStrict(detail["reference"], &returned) != nil || returned != requested || !validJSONObject(detail["content"]) {
		session.recordError()
		return nil, errInvalidFlowMatch
	}
	session.mu.Lock()
	session.details[flowMatchReferenceKey(requested)] = bytes.Clone(detail["content"])
	session.responses[flowMatchReferenceKey(requested)] = bytes.Clone(output)
	session.mu.Unlock()
	return bytes.Clone(output), nil
}

func (session *flowMatchSession) cachedResponse(reference PlanningAssetReference) (json.RawMessage, bool) {
	session.mu.Lock()
	defer session.mu.Unlock()
	response, ok := session.responses[flowMatchReferenceKey(reference)]
	return bytes.Clone(response), ok
}

func (session *flowMatchSession) QueriedAssets() []PlanningAssetReference {
	if session == nil || session.inner == nil {
		return nil
	}
	return session.inner.QueriedAssets()
}

// SelectedFlow returns the captured content object from a successful exact
// flow_get response. Registry metadata remains represented by reference.
func (session *flowMatchSession) SelectedFlow(reference PlanningAssetReference) (json.RawMessage, bool) {
	if session == nil {
		return nil, false
	}
	session.mu.Lock()
	defer session.mu.Unlock()
	content, ok := session.details[flowMatchReferenceKey(reference)]
	return bytes.Clone(content), ok
}

func (session *flowMatchSession) ValidateDecision(decision FlowDecision) error {
	if session == nil {
		return errInvalidFlowMatch
	}
	session.mu.Lock()
	hadError := session.hadError
	searched := session.searched
	activeCalls := session.activeCalls
	candidates := make(map[string]PlanningAssetReference, len(session.candidates))
	for key, reference := range session.candidates {
		candidates[key] = reference
	}
	details := make(map[string]bool, len(session.details))
	for key := range session.details {
		details[key] = true
	}
	session.mu.Unlock()
	if hadError || !searched || activeCalls != 0 {
		return errInvalidFlowMatch
	}
	if strings.TrimSpace(decision.Reason) == "" || len(decision.Reason) > maxFlowMatchReasonBytes ||
		math.IsNaN(decision.Confidence) || math.IsInf(decision.Confidence, 0) || decision.Confidence < 0 || decision.Confidence > 1 ||
		!validRiskLevel(decision.Risk) {
		return errInvalidFlowMatch
	}
	assessed := make(map[string]bool, len(decision.Assessments))
	anySuitable := false
	for _, assessment := range decision.Assessments {
		key := flowMatchReferenceKey(assessment.Reference)
		_, found := candidates[key]
		if !found || assessed[key] || strings.TrimSpace(assessment.Reason) == "" || len(assessment.Reason) > maxFlowMatchReasonBytes {
			return errInvalidFlowMatch
		}
		if assessment.Suitable && !details[key] {
			return errInvalidFlowMatch
		}
		assessed[key] = true
		anySuitable = anySuitable || assessment.Suitable
	}
	if len(assessed) != len(candidates) {
		return errInvalidFlowMatch
	}
	switch decision.Mode {
	case "reuse":
		if decision.Selected == nil {
			return errInvalidFlowMatch
		}
		key := flowMatchReferenceKey(*decision.Selected)
		if !details[key] || !assessmentSuitable(decision.Assessments, *decision.Selected) {
			return errInvalidFlowMatch
		}
	case "generate":
		if decision.Selected != nil || anySuitable {
			return errInvalidFlowMatch
		}
	default:
		return errInvalidFlowMatch
	}
	return nil
}

func (session *flowMatchSession) definition(providerName string) (agentruntime.RuntimeToolDefinition, bool) {
	session.mu.Lock()
	defer session.mu.Unlock()
	for _, definition := range session.definitions {
		if definition.ProviderName() == providerName {
			return definition, true
		}
	}
	return agentruntime.RuntimeToolDefinition{}, false
}

func (session *flowMatchSession) hasCandidate(reference PlanningAssetReference) bool {
	session.mu.Lock()
	defer session.mu.Unlock()
	_, ok := session.candidates[flowMatchReferenceKey(reference)]
	return ok
}

func (session *flowMatchSession) recordError() {
	session.mu.Lock()
	session.hadError = true
	session.mu.Unlock()
}

func flowMatchReferenceKey(reference PlanningAssetReference) string {
	return string(reference.Kind) + "\x00" + reference.Name + "\x00" + reference.Version + "\x00" + reference.Digest
}

func validFlowMatchReference(reference PlanningAssetReference) bool {
	return reference.Kind == PlanningAssetFlow && strings.TrimSpace(reference.Name) == reference.Name && validPlanningAssetReference(reference)
}

func validJSONObject(raw json.RawMessage) bool {
	var value map[string]json.RawMessage
	return decodeStrict(raw, &value) == nil && value != nil
}

func decodeStrict(raw json.RawMessage, target any) error {
	if len(raw) == 0 {
		return errInvalidFlowMatch
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return fmt.Errorf("%w: trailing JSON", errInvalidFlowMatch)
	}
	return nil
}

func validRiskLevel(risk RiskLevel) bool {
	return risk == RiskLow || risk == RiskMedium || risk == RiskHigh || risk == RiskCritical
}

func assessmentSuitable(assessments []FlowAssessment, reference PlanningAssetReference) bool {
	for _, assessment := range assessments {
		if assessment.Reference == reference {
			return assessment.Suitable
		}
	}
	return false
}

var _ PlanningToolSession = (*flowMatchSession)(nil)
