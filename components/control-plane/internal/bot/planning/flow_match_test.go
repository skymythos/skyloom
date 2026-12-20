package flowplanner

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
)

const flowMatchTestDigest = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

var flowMatchTestReference = PlanningAssetReference{Kind: PlanningAssetFlow, Name: "review-flow", Version: "1.2.0", Digest: flowMatchTestDigest}

func TestFlowMatchSessionAcceptsSuccessfulEmptySearchAsGenerate(t *testing.T) {
	inner := newFlowMatchTestSession(func(agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		return json.RawMessage(`[]`), nil
	})
	session := newFlowMatchSession(inner)
	if definitions := session.ToolDefinitions(); len(definitions) != 2 || definitions[0].Name != PlanningToolFlowSearch || definitions[1].Name != PlanningToolFlowGet {
		t.Fatalf("definitions = %#v", definitions)
	}
	if _, err := session.ExecuteRuntimeTool(t.Context(), flowMatchCall(PlanningToolFlowSearch, `{}`)); err != nil {
		t.Fatalf("search: %v", err)
	}
	decision := FlowDecision{Mode: "generate", Assessments: []FlowAssessment{}, Reason: "目录中没有候选", Confidence: 1, Risk: RiskLow}
	if err := session.ValidateDecision(decision); err != nil {
		t.Fatalf("validate empty search: %v", err)
	}
}

func TestFlowMatchSessionRejectsNonCanonicalSearchReferences(t *testing.T) {
	tests := []string{
		`[{"reference":{"kind":"flow","name":"review-flow","version":"latest","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}}]`,
		`[{"reference":{"kind":"flow","name":"review-flow","version":"1.2.0","digest":"short"}}]`,
		`[{"reference":{"kind":"worknode","name":"review-flow","version":"1.2.0","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}}]`,
	}
	for _, output := range tests {
		t.Run(output, func(t *testing.T) {
			session := newFlowMatchSession(newFlowMatchTestSession(func(agentruntime.RuntimeToolCall) (json.RawMessage, error) {
				return json.RawMessage(output), nil
			}))
			if _, err := session.ExecuteRuntimeTool(t.Context(), flowMatchCall(PlanningToolFlowSearch, `{}`)); err == nil {
				t.Fatal("expected invalid search reference rejection")
			}
			if err := session.ValidateDecision(FlowDecision{Mode: "generate", Reason: "无匹配", Confidence: 1, Risk: RiskLow}); err == nil {
				t.Fatal("invalid search output must poison decision")
			}
		})
	}
}

func TestFlowMatchSessionRequiresSearchAndExactAssessmentEvidence(t *testing.T) {
	tests := []struct {
		name     string
		prepare  func(*testing.T, *flowMatchSession)
		decision FlowDecision
	}{
		{name: "未搜索", decision: FlowDecision{Mode: "generate", Reason: "无匹配", Confidence: 1, Risk: RiskLow}},
		{name: "伪造引用", prepare: searchOneFlow, decision: FlowDecision{Mode: "generate", Reason: "无匹配", Confidence: 1, Risk: RiskLow, Assessments: []FlowAssessment{{Reference: PlanningAssetReference{Kind: PlanningAssetFlow, Name: "fake", Version: "1", Digest: "fake"}, Reason: "不适合"}}}},
		{name: "漏评估", prepare: searchOneFlow, decision: FlowDecision{Mode: "generate", Reason: "无匹配", Confidence: 1, Risk: RiskLow}},
		{name: "digest 不匹配", prepare: searchOneFlow, decision: FlowDecision{Mode: "generate", Reason: "无匹配", Confidence: 1, Risk: RiskLow, Assessments: []FlowAssessment{{Reference: PlanningAssetReference{Kind: PlanningAssetFlow, Name: flowMatchTestReference.Name, Version: flowMatchTestReference.Version, Digest: "other"}, Reason: "不适合"}}}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			session := newFlowMatchSession(newFlowMatchTestSession(flowMatchTestExecutor))
			if test.prepare != nil {
				test.prepare(t, session)
			}
			if err := session.ValidateDecision(test.decision); err == nil {
				t.Fatal("expected evidence rejection")
			}
		})
	}
}

func TestFlowMatchSessionRequiresGetForSuitableAndCapturesSelectedContent(t *testing.T) {
	session := newFlowMatchSession(newFlowMatchTestSession(flowMatchTestExecutor))
	searchOneFlow(t, session)
	decision := FlowDecision{Mode: "reuse", Selected: &flowMatchTestReference, Reason: "合同满足任务", Confidence: .9, Risk: RiskLow, Assessments: []FlowAssessment{{Reference: flowMatchTestReference, Suitable: true, Reason: "交付物和验收条件一致"}}}
	if err := session.ValidateDecision(decision); err == nil {
		t.Fatal("suitable candidate without get must be rejected")
	}
	if _, err := session.ExecuteRuntimeTool(t.Context(), flowMatchCall(PlanningToolFlowGet, `{"name":"review-flow","version":"1.2.0","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`)); err != nil {
		t.Fatalf("get: %v", err)
	}
	if err := session.ValidateDecision(decision); err != nil {
		t.Fatalf("validate reuse: %v", err)
	}
	content, ok := session.SelectedFlow(flowMatchTestReference)
	if !ok || string(content) != `{"title":"Review","description":"review code","worknodes":[],"policy":{}}` {
		t.Fatalf("selected content = %s, %v", content, ok)
	}
}

func TestFlowMatchSessionAcceptsAssessedCandidateAsNoMatch(t *testing.T) {
	session := newFlowMatchSession(newFlowMatchTestSession(flowMatchTestExecutor))
	searchOneFlow(t, session)
	decision := FlowDecision{Mode: "generate", Reason: "候选缺少必要能力", Confidence: .8, Risk: RiskMedium, Assessments: []FlowAssessment{{Reference: flowMatchTestReference, Reason: "没有任务要求的发布能力"}}}
	if err := session.ValidateDecision(decision); err != nil {
		t.Fatalf("validate no match: %v", err)
	}
}

func TestFlowMatchSessionRejectsGetBeforeSearchWithoutCallingInner(t *testing.T) {
	inner := newFlowMatchTestSession(flowMatchTestExecutor)
	session := newFlowMatchSession(inner)
	if _, err := session.ExecuteRuntimeTool(t.Context(), flowMatchCall(PlanningToolFlowGet, `{"name":"review-flow","version":"1.2.0","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`)); err == nil {
		t.Fatal("expected get-before-search rejection")
	}
	if inner.calls != 0 {
		t.Fatalf("inner calls = %d", inner.calls)
	}
}

func TestFlowMatchSessionRejectsGetWithMismatchedDigestWithoutCallingInner(t *testing.T) {
	inner := newFlowMatchTestSession(flowMatchTestExecutor)
	session := newFlowMatchSession(inner)
	searchOneFlow(t, session)
	before := inner.calls
	if _, err := session.ExecuteRuntimeTool(t.Context(), flowMatchCall(PlanningToolFlowGet, `{"name":"review-flow","version":"1.2.0","digest":"sha256:other"}`)); err == nil {
		t.Fatal("expected digest mismatch rejection")
	}
	if inner.calls != before {
		t.Fatalf("inner calls = %d, want %d", inner.calls, before)
	}
}

func TestFlowMatchSessionRejectsNonFlowToolWithoutCallingInner(t *testing.T) {
	inner := newFlowMatchTestSession(flowMatchTestExecutor)
	session := newFlowMatchSession(inner)
	if _, err := session.ExecuteRuntimeTool(t.Context(), flowMatchCall(PlanningToolSkillSearch, `{}`)); err == nil {
		t.Fatal("expected non-flow rejection")
	}
	if inner.calls != 0 {
		t.Fatalf("inner calls = %d", inner.calls)
	}
}

func TestFlowMatchSessionCannotIgnoreToolFailure(t *testing.T) {
	inner := newFlowMatchTestSession(func(call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		if call.Arguments != nil && string(call.Arguments) == `{"query":"broken"}` {
			return nil, errors.New("catalog unavailable")
		}
		return json.RawMessage(`[]`), nil
	})
	session := newFlowMatchSession(inner)
	if _, err := session.ExecuteRuntimeTool(t.Context(), flowMatchCall(PlanningToolFlowSearch, `{}`)); err != nil {
		t.Fatalf("initial search: %v", err)
	}
	_, _ = session.ExecuteRuntimeTool(t.Context(), flowMatchCall(PlanningToolFlowSearch, `{"query":"broken"}`))
	if err := session.ValidateDecision(FlowDecision{Mode: "generate", Reason: "无匹配", Confidence: 1, Risk: RiskLow}); err == nil {
		t.Fatal("decision ignored a tool failure")
	}
}

func TestFlowMatchSessionCannotValidateWhileToolCallIsActive(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	session := newFlowMatchSession(newFlowMatchTestSession(func(agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		close(started)
		<-release
		return json.RawMessage(`[]`), nil
	}))
	done := make(chan error, 1)
	go func() {
		_, err := session.ExecuteRuntimeTool(context.Background(), flowMatchCall(PlanningToolFlowSearch, `{}`))
		done <- err
	}()
	<-started
	decision := FlowDecision{Mode: "generate", Reason: "无匹配", Confidence: 1, Risk: RiskLow}
	if err := session.ValidateDecision(decision); err == nil {
		t.Fatal("active search must prevent validation")
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("search: %v", err)
	}
	if err := session.ValidateDecision(decision); err != nil {
		t.Fatalf("validate after search: %v", err)
	}
}

func searchOneFlow(t *testing.T, session *flowMatchSession) {
	t.Helper()
	if _, err := session.ExecuteRuntimeTool(t.Context(), flowMatchCall(PlanningToolFlowSearch, `{}`)); err != nil {
		t.Fatalf("search: %v", err)
	}
}

func flowMatchTestExecutor(call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
	switch call.Name {
	case PlanningToolFlowSearch + "__" + PlanningToolVersion:
		return json.RawMessage(`[{"reference":{"kind":"flow","name":"review-flow","version":"1.2.0","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"title":"Review"}]`), nil
	case PlanningToolFlowGet + "__" + PlanningToolVersion:
		return json.RawMessage(`{"reference":{"kind":"flow","name":"review-flow","version":"1.2.0","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"content":{"title":"Review","description":"review code","worknodes":[],"policy":{}}}`), nil
	default:
		return nil, errors.New("unexpected call")
	}
}

type flowMatchTestSession struct {
	execute func(agentruntime.RuntimeToolCall) (json.RawMessage, error)
	calls   int
}

func newFlowMatchTestSession(execute func(agentruntime.RuntimeToolCall) (json.RawMessage, error)) *flowMatchTestSession {
	return &flowMatchTestSession{execute: execute}
}

func (session *flowMatchTestSession) ToolDefinitions() []agentruntime.RuntimeToolDefinition {
	names := []string{PlanningToolFlowSearch, PlanningToolFlowGet, PlanningToolWorkNodeSearch, PlanningToolWorkNodeGet, PlanningToolSkillSearch, PlanningToolSkillGet, PlanningToolMCPSearch, PlanningToolMCPGet}
	definitions := make([]agentruntime.RuntimeToolDefinition, 0, len(names))
	for _, name := range names {
		definitions = append(definitions, agentruntime.RuntimeToolDefinition{Kind: agentruntime.RuntimeToolQuery, Name: name, Version: PlanningToolVersion, MaxOutputBytes: 64 << 10})
	}
	return definitions
}

func (session *flowMatchTestSession) ExecuteRuntimeTool(_ context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
	session.calls++
	return session.execute(call)
}

func (session *flowMatchTestSession) QueriedAssets() []PlanningAssetReference { return nil }

func flowMatchCall(name string, arguments string) agentruntime.RuntimeToolCall {
	return agentruntime.RuntimeToolCall{Name: name + "__" + PlanningToolVersion, WorkspaceID: "workspace-a", Arguments: json.RawMessage(arguments)}
}

var _ PlanningToolSession = (*flowMatchTestSession)(nil)
