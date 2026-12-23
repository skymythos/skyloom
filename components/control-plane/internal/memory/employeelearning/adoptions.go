package employeelearning

import (
	"context"
	"errors"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// AdoptionProof 来自可信执行回执，Loaded仅证明冻结过该版本，Applied必须有真实方法调用记录。
// 文本/模型声明/指令快照都不能自行把Applied设为真。
type AdoptionProof struct {
	// DiagnosticVerified 是独立诊断结论确认，不代表执行过自动测试。
	DiagnosticVerified     bool
	DiagnosticExecutionID  string
	DiagnosticDelegationID string
	SourceDigest           string
	CompiledDigest         string
	RuntimeDigest          string
	SDKVersion             string
	Loaded                 bool
	Applied                bool
	TestsExecuted          bool
	WorkID                 string
	EntryRevision          uint64
	ArtifactDigest         string
	ReceiptID              string
}
type AdoptionAuthority interface {
	ResolveAdoption(context.Context, iam.Principal, Source, string, uint64) (AdoptionProof, error)
}

func adoptionVerified(source Source, proof AdoptionProof) bool {
	if source.DiagnosticExecutionID != "" {
		return proof.DiagnosticVerified
	}
	return proof.TestsExecuted
}

type AdoptionResult struct {
	EntryID  string `json:"entryId"`
	Revision uint64 `json:"revision"`
	State    string `json:"state"`
}

// ReconcileAdoptions 是终态聚合的可信端口；缺实际方法调用记录时返回loaded_only，保留候选状态。
func (s *Service) ReconcileAdoptions(ctx context.Context, p iam.Principal, emp string, source Source) ([]AdoptionResult, error) {
	authority, ok := s.cfg.Sources.(AdoptionAuthority)
	if !ok {
		return nil, employee.ErrUnavailable
	}
	e, err := s.Capture(ctx, p, emp, source)
	if err != nil {
		return nil, err
	}
	values, err := s.experiences(ctx, p, employee.ExperienceQuery{EmployeeID: emp, Kind: "method", ExecutionScope: employee.ExecutionScope{AudienceKind: source.AudienceKind, AudienceID: source.AudienceID}}, false)
	if err != nil {
		return nil, err
	}
	out := []AdoptionResult{}
	for _, v := range values {
		x := v.Experience
		proof, err := authority.ResolveAdoption(ctx, p, source, x.ID, x.Revision)
		if errors.Is(err, employee.ErrNotFound) {
			continue
		}
		if err != nil {
			return out, err
		}
		if !proof.Loaded {
			continue
		}
		result := AdoptionResult{EntryID: x.ID, Revision: x.Revision, State: "loaded_only"}
		if proof.Applied && adoptionVerified(source, proof) && adoptionRevisionEligible(source, proof.EntryRevision, x.Revision) && proof.WorkID != "" && proof.WorkID == e.WorkID && proof.ArtifactDigest != "" && proof.ReceiptID != "" {
			err = s.validateApplication(ctx, p, emp, x.ID, x.Revision, proof.EntryRevision, e)
			if err != nil && !errors.Is(err, employee.ErrNotReady) {
				return out, err
			}
			if err == nil {
				result.State = "applied"
				result.Revision++
			}
		}
		out = append(out, result)
	}
	return out, nil
}
