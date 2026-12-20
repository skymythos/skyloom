package sandboxdiagnostics

import (
	"context"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/diagnosticexecution"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
)

func (s *Service) CollectionEvidence(ctx context.Context, request sandboxdiagnostic.Request) ([]sandboxdiagnostic.Evidence, error) {
	if s.Executions == nil || request.Origin == nil {
		return nil, nil
	}
	receipts, err := s.Executions.List(ctx, diagnosticexecution.ScopeOf(request), "", 8)
	if err != nil {
		return nil, err
	}
	var evidence []sandboxdiagnostic.Evidence
	for _, receipt := range receipts {
		if receipt.Phase != "terminal" || !receipt.Ready {
			continue
		}
		evidence = append(evidence, sandboxdiagnostic.Evidence{Source: "diagnostic-execution:" + receipt.ExecutionID, Text: "执行源码和终态已持久受理，执行状态：" + receipt.Outcome + "。如已独立核实诊断结论，可在当前会话下一条消息首行输入：诊断验证通过 " + receipt.ExecutionID + "；不成立时输入：诊断验证不通过 " + receipt.ExecutionID + "。执行完成本身不证明诊断正确。"})
	}
	return evidence, nil
}
