package employeelearning

import (
	"context"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// verifyApplication 将诊断正确性与执行完成分开，模型声明和 Node completed 均不构成证明。
func (s *Service) verifyApplication(ctx context.Context, p iam.Principal, entry employee.Experience, e Evidence, resolved ResolvedSource) error {
	if e.Source.DiagnosticExecutionID == "" && entry.Executable == nil {
		if resolved.Outcome != "success" || resolved.WorkID == "" || !resolved.TestsExecuted {
			return employee.ErrNotReady
		}
		return nil
	}
	if !diagnosticMethodMatches(entry, e, resolved) {
		return employee.ErrNotReady
	}
	authority, ok := s.cfg.Sources.(AdoptionAuthority)
	if !ok {
		return employee.ErrUnavailable
	}
	proof, err := authority.ResolveAdoption(ctx, p, e.Source, entry.ID, entry.Revision)
	if err != nil {
		return err
	}
	if !validDiagnosticProof(proof, entry, e) {
		return employee.ErrNotReady
	}
	return nil
}

func diagnosticMethodMatches(entry employee.Experience, e Evidence, resolved ResolvedSource) bool {
	return validateExecutableSource(e.Source, resolved.Executable) == nil && resolved.WorkID != "" && resolved.WorkID == e.WorkID &&
		entry.Executable != nil && executableRevision(entry.Executable) == executableRevision(resolved.Executable)
}

func validDiagnosticProof(proof AdoptionProof, entry employee.Experience, e Evidence) bool {
	if !proof.Loaded || !proof.Applied || !proof.DiagnosticVerified {
		return false
	}
	if proof.ReceiptID == "" || proof.ArtifactDigest == "" {
		return false
	}
	expected := AdoptionProof{Loaded: true, Applied: true, TestsExecuted: proof.TestsExecuted, DiagnosticVerified: true,
		WorkID: e.WorkID, EntryRevision: entry.Revision, ReceiptID: proof.ReceiptID, ArtifactDigest: proof.ArtifactDigest,
		DiagnosticExecutionID: e.Source.DiagnosticExecutionID, DiagnosticDelegationID: e.Source.DiagnosticDelegationID,
		SourceDigest: entry.Executable.SourceDigest, CompiledDigest: entry.Executable.CompiledDigest,
		RuntimeDigest: entry.Executable.RuntimeDigest, SDKVersion: entry.Executable.SDKVersion}
	return proof == expected
}
