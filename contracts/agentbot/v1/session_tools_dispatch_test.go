package agentbotv1

import (
	"encoding/json"
	"strings"
	"testing"
)

func dispatchSessionToolsFixture() SessionTools {
	grant := sessionToolsFixture()
	grant.Version = SessionToolsDispatchVersion
	grant.Tools = []string{SessionToolPresentUI, SessionToolProjectThreadDispatch, SessionToolProjectThreadDispatchGet, SessionToolProjectThreadDispatchStop}
	grant.Dispatch = &ProjectDispatchAuthority{OrganizationID: "org", UserID: "user", WorkspaceID: "ws", ProjectID: "project", ParentConversationID: "main", Epoch: 1}
	return grant
}

func TestDispatchSessionToolsRejectsUnboundOrExpandedScope(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*SessionTools)
	}{
		{"missing authority", func(v *SessionTools) { v.Dispatch = nil }},
		{"old protocol", func(v *SessionTools) { v.Version = SessionToolsProjectVersion }},
		{"old tools with authority", func(v *SessionTools) { v.Tools = []string{SessionToolPresentUI} }},
		{"missing epoch", func(v *SessionTools) { v.Dispatch.Epoch = 0 }},
		{"missing organization", func(v *SessionTools) { v.Dispatch.OrganizationID = "" }},
		{"missing user", func(v *SessionTools) { v.Dispatch.UserID = "" }},
		{"workspace path", func(v *SessionTools) { v.Dispatch.WorkspaceID = "other/workspace" }},
		{"project whitespace", func(v *SessionTools) { v.Dispatch.ProjectID = " project" }},
		{"foreign parent encoding", func(v *SessionTools) { v.Dispatch.ParentConversationID = "main\x00other" }},
		{"oversized identity", func(v *SessionTools) { v.Dispatch.ProjectID = strings.Repeat("p", 201) }},
		{"machine path", func(v *SessionTools) { v.Dispatch.MachineID = "other/machine" }},
		{"oversized machine", func(v *SessionTools) { v.Dispatch.MachineID = strings.Repeat("m", 201) }},
		{"local approval", func(v *SessionTools) { v.Tools = append(v.Tools, "project_thread_dispatch_approve__v1") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			grant := dispatchSessionToolsFixture()
			tc.change(&grant)
			if ValidSessionTools(&grant) {
				t.Fatal("unbound or expanded local dispatch authority accepted")
			}
		})
	}
}

func TestDispatchSessionToolsRoundTripAndLegacyCompatibility(t *testing.T) {
	grant := dispatchSessionToolsFixture()
	grant.Dispatch.MachineID = "machine"
	raw, err := json.Marshal(RunRequest{SessionTools: &grant})
	if err != nil {
		t.Fatal(err)
	}
	var request RunRequest
	if err = json.Unmarshal(raw, &request); err != nil || !ValidSessionTools(request.SessionTools) || *request.SessionTools.Dispatch != *grant.Dispatch {
		t.Fatalf("dispatch scope lost over transport: %+v %v", request.SessionTools, err)
	}
	for _, version := range []int{SessionToolsVersion, SessionToolsProjectVersion, SessionToolsDispatchVersion} {
		legacy := sessionToolsFixture()
		legacy.Version = version
		if !ValidSessionTools(&legacy) {
			t.Fatalf("legacy tools rejected in protocol %d", version)
		}
	}
}
