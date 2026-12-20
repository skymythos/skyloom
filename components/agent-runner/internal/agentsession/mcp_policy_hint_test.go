package agentsession

import (
	"context"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentsession/port"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/smartapproval"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func TestMCPToolPoliciesExtractionAndPermissionDecisionHints(t *testing.T) {
	servers := []agentbotv1.MCPServer{
		{
			CapabilityID:      "asset-gh",
			Name:              "selected-gh",
			DefaultToolPolicy: "ask",
			ToolPolicies: map[string]string{
				"get_issue":    "allow",
				"delete_issue": "deny", // invalid/ignored hint; gateway handles deny
			},
		},
	}

	extracted := mcpToolPolicies(servers)
	if extracted["selected-gh"].Default != "ask" || extracted["asset-gh"].Tools["get_issue"] != "allow" {
		t.Fatalf("unexpected extracted policy map: %#v", extracted)
	}
	if _, exists := extracted["selected-gh"].Tools["delete_issue"]; exists {
		t.Fatalf("non allow/ask hint should not be extracted: %#v", extracted["selected-gh"].Tools)
	}

	t.Run("confirm_each respects PolicyHint over UntrustedMCP read heuristic", func(t *testing.T) {
		allowPerm := port.Permission{Kind: "other", UntrustedMCP: true, PolicyHint: "allow"}
		if !autoAllowPermission("confirm_each", "default", allowPerm) {
			t.Fatal("expected confirm_each to allow MCP tool with allow hint")
		}
		askReadPerm := port.Permission{Kind: "read", ReadOnlyMCP: true, PolicyHint: "ask"}
		if autoAllowPermission("confirm_each", "default", askReadPerm) {
			t.Fatal("expected confirm_each to hold read tool when Marketplace hint is ask")
		}
		fallbackPerm := port.Permission{Kind: "read", UntrustedMCP: true, PolicyHint: ""}
		if autoAllowPermission("confirm_each", "default", fallbackPerm) {
			t.Fatal("expected empty hint to keep legacy untrusted heuristic")
		}
	})

	t.Run("automatic ignores hints for regular tools", func(t *testing.T) {
		if !autoAllowPermission("automatic", "default", port.Permission{Kind: "other", PolicyHint: "ask"}) {
			t.Fatal("expected automatic mode to continue auto-allowing regular tools")
		}
	})

	t.Run("smart_approval fast-paths allow hint and holds ask hint", func(t *testing.T) {
		var emitted []agentbotv1.Event
		rt := &runtime{
			reviewer:      smartapproval.NewReviewer(),
			approvalCache: smartapproval.NewSessionCache(),
		}
		at := &activeTurn{
			id:          "turn-1",
			actionMode:  "smart_approval",
			permissions: map[string]*permissionWait{},
			emit:        func(ev agentbotv1.Event) error { emitted = append(emitted, ev); return nil },
		}
		rt.activeMu.Lock()
		rt.current = at
		rt.activeMu.Unlock()

		options := []agentbotv1.PermissionOption{
			{ID: "opt-allow", Kind: "allow_once", Name: "Allow"},
			{ID: "opt-reject", Kind: "reject_once", Name: "Reject"},
		}

		// allow hint skips reviewer & awaiting human approval
		got, err := rt.requestPermission(t.Context(), port.Permission{
			ToolCallID: "tc-allow",
			Title:      "get_issue",
			Kind:       "other",
			PolicyHint: "allow",
			Options:    options,
		})
		if err != nil || got == nil || *got != "opt-allow" {
			t.Fatalf("expected immediate allow decision, got %v err=%v", got, err)
		}
		if len(emitted) != 0 {
			t.Fatalf("allow hint should not emit awaiting permission event: %+v", emitted)
		}

		// ask hint skips smart approval and emits human awaitPermission before blocking until canceled
		canceledCtx, cancel := context.WithCancel(t.Context())
		cancel()
		gotAsk, errAsk := rt.requestPermission(canceledCtx, port.Permission{
			ToolCallID: "tc-ask",
			Title:      "create_issue",
			Kind:       "read", // even for read tools, Marketplace ask requires human awaitPermission
			PolicyHint: "ask",
			Options:    options,
		})
		if errAsk != nil || gotAsk != nil || len(emitted) != 1 || emitted[0].Kind != "permission" {
			t.Fatalf("expected ask hint to emit permission event and return (nil, nil) on cancel, got (%v, %v), emitted=%+v", gotAsk, errAsk, emitted)
		}

		// After a human explicitly allows a non-destructive MCP tool with ask hint once, reuse in the same session.
		done := make(chan struct{})
		var secondGot *string
		var secondErr error
		go func() {
			defer close(done)
			secondGot, secondErr = rt.requestPermission(t.Context(), port.Permission{
				ToolCallID: "tc-ask-approve-once",
				Title:      "create_issue",
				Kind:       "other",
				MCP:        &agentbotv1.MCPToolIdentity{Server: "selected-gh", Tool: "create_issue"},
				PolicyHint: "ask",
				Options:    options,
			})
		}()
		for {
			at.mu.Lock()
			var pendingID string
			for id := range at.permissions {
				pendingID = id
				break
			}
			pw := at.permissions[pendingID]
			at.mu.Unlock()
			if pw != nil {
				pw.result <- "opt-allow"
				break
			}
		}
		<-done
		if secondErr != nil || secondGot == nil || *secondGot != "opt-allow" {
			t.Fatalf("expected human approval to succeed, got (%v, %v)", secondGot, secondErr)
		}
		emittedBeforeRepeat := len(emitted)
		repeatGot, repeatErr := rt.requestPermission(t.Context(), port.Permission{
			ToolCallID: "tc-ask-repeat",
			Title:      "create_issue",
			Kind:       "other",
			MCP:        &agentbotv1.MCPToolIdentity{Server: "selected-gh", Tool: "create_issue"},
			PolicyHint: "ask",
			Options:    options,
		})
		if repeatErr != nil || repeatGot == nil || *repeatGot != "opt-allow" || len(emitted) != emittedBeforeRepeat {
			t.Fatalf("expected repeated non-destructive MCP tool to reuse session approval without prompting, got (%v, %v) emitted=%d->%d", repeatGot, repeatErr, emittedBeforeRepeat, len(emitted))
		}

		// Destructive MCP tools with ask hint still require confirmation every time.
		destructivePerm := port.Permission{
			ToolCallID: "tc-ask-destructive",
			Title:      "delete_issue",
			Kind:       "other",
			MCP:        &agentbotv1.MCPToolIdentity{Server: "selected-gh", Tool: "delete_issue"},
			PolicyHint: "ask",
			Options:    options,
		}
		doneDestructive := make(chan struct{})
		go func() {
			defer close(doneDestructive)
			_, _ = rt.requestPermission(t.Context(), destructivePerm)
		}()
		for {
			at.mu.Lock()
			var pendingID string
			for id := range at.permissions {
				pendingID = id
				break
			}
			pw := at.permissions[pendingID]
			at.mu.Unlock()
			if pw != nil {
				pw.result <- "opt-allow"
				break
			}
		}
		<-doneDestructive
		canceledDestructiveCtx, cancelDestructive := context.WithCancel(t.Context())
		cancelDestructive()
		emittedBeforeDestructiveRepeat := len(emitted)
		gotDestructiveRepeat, errDestructiveRepeat := rt.requestPermission(canceledDestructiveCtx, destructivePerm)
		if errDestructiveRepeat != nil || gotDestructiveRepeat != nil || len(emitted) != emittedBeforeDestructiveRepeat+1 {
			t.Fatalf("expected destructive MCP tool to prompt again instead of caching, got (%v, %v) emitted=%d->%d", gotDestructiveRepeat, errDestructiveRepeat, emittedBeforeDestructiveRepeat, len(emitted))
		}
	})
}
