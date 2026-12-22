package autopilot

import (
	"errors"
	"testing"
)

func TestCheckOBOMCPContextDistinguishesUnattendedAndOpenGroup(t *testing.T) {
	unattended := WithGroupExecutionOptions(t.Context(), GroupExecutionOptions{TriggerMode: "scheduled", GroupID: "grp-1"})
	err := checkOBOMCPContext(unattended, CredentialModeOBO)
	if !errors.Is(err, ErrForbidden) || errors.Is(err, ErrOBOAccountLinkRequired) {
		t.Fatalf("scheduled unattended err = %v, want plain ErrForbidden", err)
	}

	openGroup := WithGroupExecutionOptions(t.Context(), GroupExecutionOptions{GroupID: "grp-1", OpenExternalCaller: true})
	err = checkOBOMCPContext(openGroup, CredentialModeOBO)
	if !errors.Is(err, ErrOBOAccountLinkRequired) || !errors.Is(err, ErrForbidden) {
		t.Fatalf("open group err = %v, want ErrOBOAccountLinkRequired wrapping ErrForbidden", err)
	}

	if err := checkOBOMCPContext(openGroup, CredentialModeWorkspace); err != nil {
		t.Fatalf("workspace mode should pass, got %v", err)
	}
}

func TestIMAppAlreadyBoundErrorFormattingAndUnwrap(t *testing.T) {
	agentErr := &IMAppAlreadyBoundError{AppID: "cli_123", HolderKind: "managed_agent", HolderName: "账单查询助手", HolderID: "agent-1"}
	if !errors.Is(agentErr, ErrIMAppAlreadyBound) || !errors.Is(agentErr, ErrConflict) {
		t.Fatalf("expected unwrap to ErrIMAppAlreadyBound/ErrConflict: %v", agentErr)
	}
	if got := agentErr.Error(); got == "" || got == ErrIMAppAlreadyBound.Error() {
		t.Fatalf("expected agent name in error message, got %q", got)
	}
	platformErr := &IMAppAlreadyBoundError{AppID: "cli_123", HolderKind: "platform_bot", HolderID: "cfg-1"}
	if got := platformErr.Error(); got == "" || got == ErrIMAppAlreadyBound.Error() {
		t.Fatalf("expected platform connector hint in error message, got %q", got)
	}
}
