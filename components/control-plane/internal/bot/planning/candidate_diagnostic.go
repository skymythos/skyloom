package flowplanner

import (
	"errors"

	planningquality "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning/quality"
)

// CandidateDiagnostic 以稳定规则与字段定位缺陷。原因文本只用于解释，不参与收敛判定。
type CandidateDiagnostic struct {
	RuleID    string `json:"ruleId"`
	NodeKey   string `json:"nodeKey,omitempty"`
	FieldPath string `json:"fieldPath"`
	Message   string `json:"message"`
	cause     error
}

func (d *CandidateDiagnostic) Error() string { return d.Message }
func (d *CandidateDiagnostic) Unwrap() error { return d.cause }
func candidateError(rule, node, path string, cause error) error {
	return &CandidateDiagnostic{RuleID: rule, NodeKey: node, FieldPath: path, Message: cause.Error(), cause: cause}
}
func diagnosticFor(err error) CandidateDiagnostic {
	var diagnostic *CandidateDiagnostic
	if errors.As(err, &diagnostic) {
		return *diagnostic
	}
	return CandidateDiagnostic{RuleID: "proposal.contract", FieldPath: "$", Message: err.Error(), cause: err}
}
func (d CandidateDiagnostic) finding(requestID string) planningquality.Finding {
	return planningquality.Finding{RuleID: d.RuleID, RequirementID: requestID, NodeKey: d.NodeKey, FieldPath: d.FieldPath, EvidenceSubject: "candidate", Severity: planningquality.SeverityBlocking}
}

// candidateDiagnostics 展开共享校验器一次发现的独立问题；同一规则/节点/字段只计一次。
func candidateDiagnostics(err error) []CandidateDiagnostic {
	if err == nil {
		return nil
	}
	var result []CandidateDiagnostic
	if diagnostic, ok := err.(*CandidateDiagnostic); ok {
		result = append(result, *diagnostic)
	} else if joined, ok := err.(interface{ Unwrap() []error }); ok {
		for _, cause := range joined.Unwrap() {
			result = append(result, candidateDiagnostics(cause)...)
		}
	} else if wrapped, ok := err.(interface{ Unwrap() error }); ok {
		result = append(result, candidateDiagnostics(wrapped.Unwrap())...)
	} else {
		result = append(result, diagnosticFor(err))
	}
	seen := map[string]bool{}
	unique := make([]CandidateDiagnostic, 0, len(result))
	for _, finding := range result {
		key := finding.RuleID + "\x00" + finding.NodeKey + "\x00" + finding.FieldPath
		if !seen[key] {
			seen[key] = true
			unique = append(unique, finding)
		}
	}
	return unique
}
