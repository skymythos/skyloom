package workspaceagent_test

import (
	"context"
	"errors"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	workspaceedit "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/edit/v1"
)

type editableWorkspace struct {
	fakeConversationWorkspace
	edits    int
	controls []string
}

func (w *editableWorkspace) EditFile(_ context.Context, _ identity.Principal, v conversationworkspace.FileEditRequest) (conversationworkspace.FileEditResult, error) {
	w.edits++
	return conversationworkspace.FileEditResult{Path: v.Path, Revision: "next"}, nil
}

func (w *editableWorkspace) GetEditControl(_ context.Context, _ identity.Principal, _ workspaceedit.ControlRequest) (workspaceedit.Control, error) {
	w.controls = append(w.controls, "get")
	return workspaceedit.Control{State: "idle"}, nil
}
func (w *editableWorkspace) AcquireEditControl(_ context.Context, _ identity.Principal, _ workspaceedit.ControlRequest) (workspaceedit.Control, error) {
	w.controls = append(w.controls, "acquire")
	return workspaceedit.Control{State: "held"}, nil
}
func (w *editableWorkspace) RenewEditControl(_ context.Context, _ identity.Principal, _ workspaceedit.ControlRequest) (workspaceedit.Control, error) {
	w.controls = append(w.controls, "renew")
	return workspaceedit.Control{State: "held"}, nil
}
func (w *editableWorkspace) ReleaseEditControl(_ context.Context, _ identity.Principal, _ workspaceedit.ControlRequest) (workspaceedit.Control, error) {
	w.controls = append(w.controls, "release")
	return workspaceedit.Control{State: "idle"}, nil
}
func (w *editableWorkspace) GetFileEditStatus(_ context.Context, _ identity.Principal, _ workspaceedit.StatusRequest) (workspaceedit.FileEditResult, error) {
	w.controls = append(w.controls, "status")
	return workspaceedit.FileEditResult{Phase: workspaceedit.PhaseUnknown}, nil
}
func (w *editableWorkspace) ReconcileFileEdit(_ context.Context, _ identity.Principal, _ workspaceedit.ReconcileRequest) (workspaceedit.FileEditResult, error) {
	w.controls = append(w.controls, "reconcile")
	return workspaceedit.FileEditResult{Phase: workspaceedit.PhaseUnknown}, nil
}

type editOnlyWorkspace struct{ fakeConversationWorkspace }

func (*editOnlyWorkspace) EditFile(_ context.Context, _ identity.Principal, value conversationworkspace.FileEditRequest) (conversationworkspace.FileEditResult, error) {
	return conversationworkspace.FileEditResult{Path: value.Path}, nil
}

func TestEditConversationFileReauthorizesOwnerAndConversationType(t *testing.T) {
	service, _ := workspaceagent.New(chattest.NewMemoryRepository())
	contexts, _ := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256}})
	application, _ := workspaceagent.NewApplication(service, contexts, workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: testModelLock.BaseURL, APIKey: "test", Model: testModelLock.ModelID}})
	workspace := &editableWorkspace{}
	_ = application.SetConversationWorkspace(workspace)
	_ = application.SetAgentSessionResolver(workspaceagent.BuiltinAgentSessionResolver{})
	owner := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	accepted, err := application.SubmitTurn(t.Context(), owner, workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", Text: "first", IdempotencyKey: "edit-first"})
	if err != nil {
		t.Fatal(err)
	}
	value := conversationworkspace.FileEditRequest{WorkspaceID: "workspace-a", ConversationID: accepted.Conversation.ID, Scope: string(conversationworkspace.ScopeInputs), Action: "write", Path: "file.ts", Revision: "base", ClientID: "client-a", RequestID: "request-a", GrantID: "grant-a", Fence: 1, Generation: 7, SourceFence: "source-a"}
	if _, err = application.EditConversationFile(t.Context(), identity.Principal{SubjectID: "user-b", WorkspaceIDs: []string{"workspace-a"}}, value); !errors.Is(err, workspaceagent.ErrNotFound) {
		t.Fatal(err)
	}
	if workspace.edits != 0 {
		t.Fatal("foreign owner mutated files")
	}
	if _, err = application.EditConversationFile(t.Context(), owner, value); err != nil || workspace.edits != 1 {
		t.Fatal(err, workspace.edits)
	}
	control := workspaceedit.ControlRequest{WorkspaceID: "workspace-a", ConversationID: accepted.Conversation.ID, ClientID: "client-a"}
	status := workspaceedit.StatusRequest{WorkspaceID: control.WorkspaceID, ConversationID: control.ConversationID, ClientID: control.ClientID, Scope: "inputs", RequestID: "request-a"}
	operations := []struct {
		name string
		call func(identity.Principal) error
	}{
		{name: "get", call: func(p identity.Principal) error {
			_, e := application.GetConversationFileEditControl(t.Context(), p, control)
			return e
		}},
		{name: "acquire", call: func(p identity.Principal) error {
			_, e := application.AcquireConversationFileEditControl(t.Context(), p, control)
			return e
		}},
		{name: "renew", call: func(p identity.Principal) error {
			_, e := application.RenewConversationFileEditControl(t.Context(), p, control)
			return e
		}},
		{name: "release", call: func(p identity.Principal) error {
			_, e := application.ReleaseConversationFileEditControl(t.Context(), p, control)
			return e
		}},
		{name: "status", call: func(p identity.Principal) error {
			_, e := application.GetConversationFileEditStatus(t.Context(), p, status)
			return e
		}},
		{name: "reconcile", call: func(p identity.Principal) error {
			_, e := application.ReconcileConversationFileEdit(t.Context(), p, workspaceedit.ReconcileRequest{StatusRequest: status})
			return e
		}},
	}
	for index, operation := range operations {
		if err := operation.call(identity.Principal{SubjectID: "user-b", WorkspaceIDs: []string{"workspace-a"}}); !errors.Is(err, workspaceagent.ErrNotFound) {
			t.Errorf("%s accepted a foreign owner: %v", operation.name, err)
		}
		if len(workspace.controls) != index {
			t.Fatalf("%s forwarded before reauthorization: %v", operation.name, workspace.controls)
		}
		if err := operation.call(owner); err != nil || len(workspace.controls) != index+1 || workspace.controls[index] != operation.name {
			t.Errorf("%s authorized call err=%v forwarded=%v", operation.name, err, workspace.controls)
		}
	}
	assistant, err := application.SubmitTurn(t.Context(), owner, workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", Text: "help", IdempotencyKey: "edit-assistant", ConversationType: workspaceagent.ConversationTypeAssistantChat})
	if err != nil {
		t.Fatal(err)
	}
	value.ConversationID = assistant.Conversation.ID
	if _, err = application.EditConversationFile(t.Context(), owner, value); !errors.Is(err, workspaceagent.ErrCapabilityUnavailable) {
		t.Fatal(err)
	}
	if workspace.edits != 1 {
		t.Fatal("assistant chat mutated files")
	}
	control.ConversationID = assistant.Conversation.ID
	status.ConversationID = assistant.Conversation.ID
	for _, operation := range operations {
		if err := operation.call(owner); !errors.Is(err, workspaceagent.ErrCapabilityUnavailable) {
			t.Errorf("%s authorized a non-Agent conversation: %v", operation.name, err)
		}
	}
	if len(workspace.controls) != len(operations) {
		t.Fatalf("non-Agent operations reached workspace controller: %v", workspace.controls)
	}
}

func TestControlOperationsRequireWorkspaceControlSupport(t *testing.T) {
	service, _ := workspaceagent.New(chattest.NewMemoryRepository())
	contexts, _ := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256}})
	application, _ := workspaceagent.NewApplication(service, contexts, workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: testModelLock.BaseURL, APIKey: "test", Model: testModelLock.ModelID}})
	_ = application.SetConversationWorkspace(&editOnlyWorkspace{})
	_ = application.SetAgentSessionResolver(workspaceagent.BuiltinAgentSessionResolver{})
	owner := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	accepted, err := application.SubmitTurn(t.Context(), owner, workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", Text: "start", IdempotencyKey: "control-unsupported"})
	if err != nil {
		t.Fatal(err)
	}
	control := workspaceedit.ControlRequest{WorkspaceID: "workspace-a", ConversationID: accepted.Conversation.ID, ClientID: "client-a"}
	status := workspaceedit.StatusRequest{WorkspaceID: control.WorkspaceID, ConversationID: control.ConversationID, ClientID: control.ClientID, Scope: "inputs", RequestID: "request-a"}
	checks := []func() error{
		func() error {
			_, callErr := application.GetConversationFileEditControl(t.Context(), owner, control)
			return callErr
		},
		func() error {
			_, callErr := application.AcquireConversationFileEditControl(t.Context(), owner, control)
			return callErr
		},
		func() error {
			_, callErr := application.RenewConversationFileEditControl(t.Context(), owner, control)
			return callErr
		},
		func() error {
			_, callErr := application.ReleaseConversationFileEditControl(t.Context(), owner, control)
			return callErr
		},
		func() error {
			_, callErr := application.GetConversationFileEditStatus(t.Context(), owner, status)
			return callErr
		},
		func() error {
			_, callErr := application.ReconcileConversationFileEdit(t.Context(), owner, workspaceedit.ReconcileRequest{StatusRequest: status})
			return callErr
		},
	}
	for index, check := range checks {
		if err := check(); !errors.Is(err, conversationworkspace.ErrUnavailable) {
			t.Errorf("control operation %d without support err=%v", index, err)
		}
	}
}
