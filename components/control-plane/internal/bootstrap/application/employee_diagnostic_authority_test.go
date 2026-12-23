package application

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/employeelearning"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
)

func TestDiagnosticLearningSourceRejectsRevokedAndForeignOriginsAndWorks(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"inactive user", "workspace denied", "foreign owner", "revoked content", "different project", "different audience", "different execution", "foreign conversation", "foreign work owner", "foreign work workspace", "foreign work conversation"} {
		t.Run(scenario, func(t *testing.T) {
			f := newDiagnosticLearningFlow(t)
			source, _ := f.execute(t, "source", "source-work", nil)
			p := f.p
			switch scenario {
			case "inactive user":
				p.Status = "disabled"
			case "workspace denied":
				p.WorkspaceIDs = nil
			case "foreign owner":
				p.SubjectID = "another-owner"
			case "revoked content":
				f.allowed = false
			case "different project":
				source.ProjectID = "foreign-project"
			case "different audience":
				source.AudienceID = "foreign-audience"
			case "different execution":
				source.DiagnosticExecutionID = strings.Repeat("a", 32)
			case "foreign conversation":
				f.chat.detail.Conversation.UserID = "another-owner"
			case "foreign work owner", "foreign work workspace", "foreign work conversation":
				root := f.works["source-work"]
				switch scenario {
				case "foreign work owner":
					root.OwnerUserID = "another-owner"
				case "foreign work workspace":
					root.WorkspaceID = "other-workspace"
				case "foreign work conversation":
					root.ConversationID = "other-conversation"
				}
				f.works["source-work"] = root
			}
			resolved, err := f.sources.Resolve(t.Context(), p, source)
			if err == nil || resolved.Executable != nil || resolved.Text != "" {
				t.Fatalf("foreign source leaked: %+v err=%v", resolved, err)
			}
			if _, err := f.learning.Capture(t.Context(), p, "root", source); err == nil {
				t.Fatal("untrusted source entered learning evidence")
			}
		})
	}
}

func TestDiagnosticLearningExecutableReadPinsSchemaAndAllDigests(t *testing.T) {
	t.Parallel()
	f := newDiagnosticLearningFlow(t)
	_, entry := f.candidate(t)
	for _, scenario := range []string{"schema", "tools", "source digest", "compiled digest", "runtime digest", "SDK", "entry point"} {
		t.Run(scenario, func(t *testing.T) {
			method := *entry.Executable
			switch scenario {
			case "schema":
				method.InputSchema = json.RawMessage(`{"type":"object"}`)
			case "tools":
				method.RequiredTools = []string{"readOther"}
			case "source digest":
				method.SourceDigest = strings.Repeat("a", 64)
			case "compiled digest":
				method.CompiledDigest = strings.Repeat("b", 64)
			case "runtime digest":
				method.RuntimeDigest = strings.Repeat("c", 64)
			case "SDK":
				method.SDKVersion = "different"
			case "entry point":
				method.EntryPoint = "another"
			}
			raw, err := f.sources.ReadExecutable(t.Context(), f.p, method)
			if !errors.Is(err, employee.ErrRevisionConflict) || len(raw) != 0 {
				t.Fatalf("changed method returned source: %q err=%v", raw, err)
			}
		})
	}
	f.allowed = false
	if raw, err := f.learning.ReadExecutable(t.Context(), f.p, *entry.Executable); err == nil || len(raw) != 0 {
		t.Fatalf("revoked source readable: %q err=%v", raw, err)
	}
}

func fixedDiagnosticFlowMethod(f *diagnosticLearningFlow, entry employee.Experience) sandboxdiagnostic.ExecutableScript {
	return sandboxdiagnostic.ExecutableScript{ID: entry.ID, Revision: strconv.FormatUint(entry.Revision, 10), Code: f.code, SourceDigest: entry.Executable.SourceDigest, InputSchema: entry.Executable.InputSchema, RequiredTools: entry.Executable.RequiredTools}
}

func TestDiagnosticLearningAdoptionRequiresActualFixedIdentityAndLatestHumanConfirmation(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"dynamic execution", "wrong method revision", "wrong source digest", "schema changed", "same work", "no confirmation", "latest denial", "assistant confirmation", "pending confirmation"} {
		t.Run(scenario, func(t *testing.T) {
			f := newDiagnosticLearningFlow(t)
			_, entry := f.candidate(t)
			method := fixedDiagnosticFlowMethod(f, entry)
			work := "work-independent"
			switch scenario {
			case "wrong method revision":
				method.Revision = strconv.FormatUint(entry.Revision+1, 10)
			case "wrong source digest":
				method.SourceDigest = strings.Repeat("a", 64)
			case "schema changed":
				method.InputSchema = json.RawMessage(`{"type":"object","additionalProperties":true}`)
			case "same work":
				work = "work-original"
			}
			var source employeelearning.Source
			if scenario == "dynamic execution" {
				source, _ = f.execute(t, "independent", work, nil)
				f.chat.detail.Turns[1].Instructions = &workspaceagent.InstructionSnapshot{Sources: []workspaceagent.InstructionSource{{Kind: "employee_experience", ID: entry.ID, Version: method.Revision, Enabled: true}}}
			} else {
				source, _ = f.execute(t, "independent", work, &method)
			}
			if scenario != "no confirmation" {
				f.feedback(source.DiagnosticExecutionID, true, 1)
			}
			switch scenario {
			case "latest denial":
				f.feedback(source.DiagnosticExecutionID, false, 2)
			case "assistant confirmation":
				f.chat.detail.Messages[0].Role = "assistant"
			case "pending confirmation":
				f.chat.detail.Turns[len(f.chat.detail.Turns)-1].Status = workspaceagent.TurnRunning
			}
			proof, err := f.sources.ResolveAdoption(t.Context(), f.p, source, entry.ID, entry.Revision)
			if err != nil {
				t.Fatal(err)
			}
			if scenario == "latest denial" && (proof.DiagnosticVerified || proof.ReceiptID != "feedback-2") {
				t.Fatalf("stale positive confirmation won: %+v", proof)
			}
			if scenario == "wrong method revision" && proof.EntryRevision == entry.Revision {
				t.Fatalf("execution revision was rewritten to requested head: %+v", proof)
			}
			if scenario == "dynamic execution" || scenario == "wrong source digest" {
				if proof.Loaded || proof.Applied {
					t.Fatalf("unmatched execution adopted: %+v", proof)
				}
			}
			results, err := f.learning.ReconcileAdoptions(t.Context(), f.p, "root", source)
			if err != nil {
				t.Fatal(err)
			}
			for _, result := range results {
				if result.State == "applied" {
					t.Fatalf("unsupported adoption applied: %+v", results)
				}
			}
			page, err := f.learning.Experience(t.Context(), f.p, employee.ExperienceQuery{EmployeeID: "root"})
			if err != nil || len(page.Items) != 1 || page.Items[0].State != "candidate" {
				t.Fatalf("candidate activated: %+v err=%v", page, err)
			}
		})
	}
}

func TestDiagnosticLearningMethodInjectionRejectsCrossProjectAndRevocation(t *testing.T) {
	t.Parallel()
	f := newDiagnosticLearningFlow(t)
	_, _ = f.candidate(t)
	request := sandboxdiagnostic.Request{Target: sandboxdiagnostic.Target{WorkspaceID: "ws"}, Origin: &sandboxdiagnostic.Origin{ConversationID: "conversation", TurnID: "original", ProjectID: "different-project"}}
	provider := diagnosticLearningMethods{sources: f.sources, learning: f.learning}
	if methods, err := provider.Methods(t.Context(), f.p, request); err == nil || len(methods) != 0 {
		t.Fatalf("cross-project methods leaked: %+v err=%v", methods, err)
	}
	request.Origin.ProjectID = "project"
	f.allowed = false
	if methods, err := provider.Methods(t.Context(), iam.Principal{SubjectID: "owner", Status: iam.UserActive, WorkspaceIDs: []string{"ws"}}, request); err == nil && len(methods) != 0 {
		t.Fatalf("revoked source methods leaked: %+v", methods)
	}
}
