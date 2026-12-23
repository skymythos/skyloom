package agentsession

import (
	"os"
	"testing"
)

func TestDiagnosticRejectsStartupArgumentsThatCanOverridePermissions(t *testing.T) {
	for _, runtimeID := range []string{"codex", "claude"} {
		t.Run(runtimeID, func(t *testing.T) {
			for _, test := range []struct {
				name      string
				arguments []string
				native    string
				inlineACP bool
			}{
				{name: "dangerous-sandbox", arguments: []string{"--dangerously-bypass-approvals-and-sandbox"}},
				{name: "skip-permissions", arguments: []string{"--dangerously-skip-permissions"}},
				{name: "bypass-mode", arguments: []string{"--permission-mode=bypassPermissions"}},
				{name: "config-override", arguments: []string{"-c", `sandbox_mode="danger-full-access"`}},
				{name: "yolo", arguments: []string{"--yolo"}},
				{name: "unapproved-safe-looking-flag", arguments: []string{"--sandbox=read-only"}},
				{name: "native-inline-arguments", native: "native --dangerously-skip-permissions"},
				{name: "native-tab-arguments", native: "native\t--yolo"},
				{name: "ACP-inline-arguments", inlineACP: true},
			} {
				t.Run(test.name, func(t *testing.T) {
					manager, _, record := diagnosticTestManager(t, runtimeID)
					manager.cfg.Commands[runtimeID] = append(manager.cfg.Commands[runtimeID], test.arguments...)
					if test.inlineACP {
						manager.cfg.Commands[runtimeID][0] += " --yolo"
					}
					manager.cfg.NativeCommands = map[string]string{runtimeID: test.native}
					request := diagnosticRequest("inspect")
					if runtimeID == "claude" {
						request.Model.Protocol = "anthropic-messages"
					}
					if report, err := manager.Diagnose(t.Context(), request); err == nil || report.Status == "completed" {
						t.Fatalf("unsafe launch accepted: report=%+v err=%v", report, err)
					}
					if _, err := os.Stat(record); !os.IsNotExist(err) {
						t.Fatalf("unsafe launch started native fixture: %v", err)
					}
				})
			}
		})
	}
}
