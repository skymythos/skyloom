package agentsservice

import (
	"errors"
	"testing"
)

func TestFlowRequestSourceRejectsCrossFlowToken(t *testing.T) {
	caller := FlowCaller{
		Kind: "token", TokenID: "token-a", WorkspaceID: "workspace-a",
		DefinitionID: "flow-a", Owner: "member-a",
	}
	if _, err := flowRequestSource(caller, "workspace-a", "flow-b"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("flowRequestSource error = %v", err)
	}
}
