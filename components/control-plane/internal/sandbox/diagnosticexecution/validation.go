package diagnosticexecution

import (
	"encoding/hex"
	"encoding/json"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic/codemode"
)

func validScope(scope Scope) bool {
	for _, value := range []string{scope.UserID, scope.Target.WorkspaceID, scope.Target.ID, scope.DelegationID, scope.ContextID, scope.Origin.ConversationID, scope.Origin.TurnID, scope.Origin.AudienceKind, scope.Origin.AudienceID} {
		if len(value) == 0 || len(value) > 512 {
			return false
		}
	}
	return scope.Target.Generation > 0
}

func retentionPeriod(retention time.Duration) (time.Duration, error) {
	if retention == 0 {
		return 7 * 24 * time.Hour, nil
	}
	if retention < time.Minute || retention > 30*24*time.Hour {
		return 0, ErrInvalid
	}
	return retention, nil
}

func validateArtifact(scope Scope, artifact sandboxdiagnostic.ExecutionArtifact) (codemode.Record, error) {
	var record codemode.Record
	if len(artifact.Body) == 0 || len(artifact.Body) > MaxBodyBytes || digestBytes(artifact.Body) != artifact.Digest {
		return record, ErrInvalid
	}
	if json.Unmarshal(artifact.Body, &record) != nil {
		return record, ErrInvalid
	}
	if err := validateRecord(record, artifact.ExecutionID); err != nil {
		return record, err
	}
	var identity Scope
	if json.Unmarshal([]byte(record.Identity), &identity) != nil || identity != scope {
		return record, ErrDenied
	}
	return record, validatePhase(record, artifact.Phase)
}

func validateRecord(record codemode.Record, executionID string) error {
	if record.ID != executionID || len(record.ID) != 32 || record.Version != 1 || record.Request.Code == "" {
		return ErrInvalid
	}
	if _, err := hex.DecodeString(record.ID); err != nil {
		return ErrInvalid
	}
	if !json.Valid(record.Request.Input) || record.RuntimeDigest == "" || record.SDKVersion == "" || record.AcceptedAt.IsZero() {
		return ErrInvalid
	}
	return nil
}

func validatePhase(record codemode.Record, phase string) error {
	switch phase {
	case "accepted":
		if record.State != "accepted" || record.Execution != nil {
			return ErrInvalid
		}
		return nil
	case "terminal":
		return validateTerminalRecord(record)
	default:
		return ErrInvalid
	}
}

func validateTerminalRecord(record codemode.Record) error {
	if record.Execution == nil {
		return ErrInvalid
	}
	if record.Execution.SourceCode != record.Request.Code || record.Execution.SourceDigest != codemode.Digest(record.Request.Code) || record.Execution.Status != record.State {
		return ErrInvalid
	}
	if record.Execution.CompiledCode != "" && record.Execution.CompiledDigest != codemode.Digest(record.Execution.CompiledCode) {
		return ErrInvalid
	}
	switch record.State {
	case "completed", "failed", "canceled", "interrupted":
		return nil
	default:
		return ErrInvalid
	}
}

func readableReceipt(receipt Receipt, scope Scope, now time.Time) bool {
	return receipt.Scope == scope && receipt.Ready && receipt.State != "revoked" && receipt.ExpiresAt.After(now)
}

func validClaim(worker string, lease time.Duration, limit int) bool {
	return len(worker) > 0 && len(worker) <= 128 && lease >= time.Second && lease <= 5*time.Minute && limit >= 1 && limit <= 100
}
