package workspaceagent

import (
	"context"
	"encoding/json"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
)

type sessionKnowledgeReporter interface {
	ReportSessionUsage(context.Context, knowledge.Principal, knowledge.SessionQualityUsageRequest) (knowledge.QualityReceipt, error)
}

const knowledgeUsageReportName = "knowledge_usage_report__v1"

// knowledgeUsageDefinition 只记录本轮检索的使用反馈，不写知识正文或触发人工质量评分。
func knowledgeUsageDefinition() agentruntime.RuntimeToolDefinition {
	return agentruntime.RuntimeToolDefinition{
		Kind: agentruntime.RuntimeToolCommand, Name: "knowledge_usage_report", Version: "v1",
		Description:  "Report how this Turn actually used an evidenceId returned by knowledge_recall. Only the exact returned document/revision/chunk references are accepted. Keep reportId stable on retries. This records agent self-report, not objective precision, recall or answer accuracy. No document or answer content is accepted.",
		InputSchema:  json.RawMessage(`{"type":"object","required":["reportId","evidenceId","helpfulness","uses","issueCodes"],"properties":{"reportId":{"type":"string","minLength":1,"maxLength":200},"evidenceId":{"type":"string","minLength":1,"maxLength":200},"helpfulness":{"enum":["helpful","partial","unhelpful","unknown"]},"uses":{"type":"array","maxItems":20,"items":{"type":"object","required":["knowledgeBaseId","documentId","revisionId","usage"],"properties":{"knowledgeBaseId":{"type":"string"},"documentId":{"type":"string"},"revisionId":{"type":"string"},"chunkId":{"type":"string"},"usage":{"enum":["used","cited","rejected"]}},"additionalProperties":false}},"issueCodes":{"type":"array","maxItems":10,"items":{"enum":["missing_detail","outdated","conflict","irrelevant","incorrect","incomplete","knowledge_gap"]}}},"additionalProperties":false}`),
		OutputSchema: json.RawMessage(`{"type":"object","required":["status"],"properties":{"status":{"enum":["accepted","disabled","error"]},"id":{"type":"string"},"eventId":{"type":"string"},"duplicate":{"type":"boolean"},"code":{"type":"string"}},"additionalProperties":false}`),
		Timeout:      30 * time.Second, MaxOutputBytes: 64 << 10,
	}
}

func (scope knowledgeToolScope) usageDefinitions() []agentruntime.RuntimeToolDefinition {
	_, available := scope.service.(sessionKnowledgeReporter)
	if !available || scope.workspaceOnly || scope.turn.ConversationID == "" {
		return nil
	}
	return []agentruntime.RuntimeToolDefinition{knowledgeUsageDefinition()}
}

func (scope knowledgeToolScope) reportUsage(ctx context.Context, actor knowledge.Principal, arguments json.RawMessage) (json.RawMessage, error) {
	reporter, ok := scope.service.(sessionKnowledgeReporter)
	if !ok || scope.workspaceOnly || scope.turn.ConversationID == "" {
		return nil, ErrCapabilityUnavailable
	}
	var input knowledge.QualityUsageRequest
	if json.Unmarshal(arguments, &input) != nil {
		return nil, ErrInvalid
	}
	input.Skill = "skymythos-kg-query"
	receipt, err := reporter.ReportSessionUsage(ctx, actor, knowledge.SessionQualityUsageRequest{
		WorkspaceID: scope.turn.WorkspaceID, ConversationID: scope.turn.ConversationID,
		TurnID: scope.turn.ID, QualityUsageRequest: input,
	})
	if err != nil {
		return knowledgeToolResult(nil, err)
	}
	return json.Marshal(receipt)
}
