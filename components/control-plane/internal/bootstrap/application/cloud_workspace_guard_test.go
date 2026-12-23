package application

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	executionenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type guardStore struct{ getErr, bindErr error }

func (s guardStore) Get(context.Context, string, string, string) (executionenvironment.Binding, bool, error) {
	return executionenvironment.Binding{}, false, s.getErr
}
func (s guardStore) Bind(context.Context, string, string, string, executionenvironment.Binding) error {
	return s.bindErr
}
func TestCloudGuardRejectsRetiredScopeAndNeverCreatesReplacementBinding(t *testing.T) {
	t.Parallel()
	p := iam.Principal{SubjectID: integrationOwner, WorkspaceIDs: []string{integrationWorkspace}}
	cases := []struct {
		name      string
		operation string
		value     json.RawMessage
		accept    *api.Accept
		ctx       context.Context
		want      error
	}{
		{name: "foreign accept", operation: "accept", accept: &api.Accept{Conversation: api.Conversation{UserID: "other", WorkspaceID: integrationWorkspace}}, want: conversationworkspace.ErrForbidden},
		{name: "foreign prepare", operation: "prepare", value: json.RawMessage(`{"userId":"other","workspaceId":"` + integrationWorkspace + `"}`), want: conversationworkspace.ErrForbidden},
		{name: "invalid prepare", operation: "prepare", value: json.RawMessage(`{`), want: conversationworkspace.ErrForbidden},
		{name: "retired explicit selection", operation: "project.create", ctx: executionenvironment.WithMachine(t.Context(), integrationMachine), want: conversationworkspace.ErrUnavailable},
		{name: "foreign runtime fence", operation: "accept", ctx: executionenvironment.WithRuntimeConstraint(t.Context(), executionenvironment.RuntimeConstraint{OwnerID: "other", Generation: 1}), want: conversationworkspace.ErrUnavailable},
		{name: "retired runtime fence", operation: "accept", ctx: executionenvironment.WithRuntimeConstraint(t.Context(), executionenvironment.RuntimeConstraint{OwnerID: p.SubjectID, MachineID: integrationMachine, Generation: 1}), want: conversationworkspace.ErrUnavailable},
		{name: "empty runtime fence", operation: "accept", ctx: executionenvironment.WithRuntimeConstraint(t.Context(), executionenvironment.RuntimeConstraint{OwnerID: p.SubjectID}), want: conversationworkspace.ErrUnavailable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := &integrationBindings{values: map[string]executionenvironment.Binding{}}
			g := cloudWorkspaceGuard{router: &executionenvironment.Router{Store: store}}
			ctx := tc.ctx
			if ctx == nil {
				ctx = t.Context()
			}
			err := g.ValidateConversation(ctx, p, api.Request{Operation: tc.operation, WorkspaceID: integrationWorkspace, ConversationID: "new-conversation", ProjectID: "new-project", Value: tc.value, Accept: tc.accept})
			if !errors.Is(err, tc.want) {
				t.Fatalf("err=%v want=%v", err, tc.want)
			}
			if len(store.values) != 0 {
				t.Fatal("rejected source created replacement bindings")
			}
		})
	}
}
func TestCloudGuardMapsStorageFailuresWithoutRebinding(t *testing.T) {
	t.Parallel()
	p := iam.Principal{SubjectID: integrationOwner, WorkspaceIDs: []string{integrationWorkspace}}
	dependency := errors.New("storage unavailable")
	cases := []struct {
		name  string
		store executionenvironment.Store
		want  error
	}{
		{"read conflict", guardStore{getErr: executionenvironment.ErrConflict}, conversationworkspace.ErrConflict},
		{"read unavailable", guardStore{getErr: dependency}, conversationworkspace.ErrUnavailable},
		{"bind conflict", guardStore{bindErr: executionenvironment.ErrConflict}, conversationworkspace.ErrConflict},
		{"bind unavailable", guardStore{bindErr: dependency}, conversationworkspace.ErrUnavailable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			g := cloudWorkspaceGuard{router: &executionenvironment.Router{Store: tc.store}}
			if err := g.ValidateConversation(t.Context(), p, api.Request{Operation: "project.create", WorkspaceID: integrationWorkspace, ProjectID: "project"}); !errors.Is(err, tc.want) {
				t.Fatalf("err=%v", err)
			}
		})
	}
	if err := (cloudWorkspaceGuard{}).ValidateTarget(t.Context(), p, integrationWorkspace, "c", "p"); !errors.Is(err, workspaceagent.ErrAgentServerUnavailable) {
		t.Fatalf("missing router=%v", err)
	}
}
func TestCloudGuardWorkspaceReadsAndPreparationUseTheSameSource(t *testing.T) {
	t.Parallel()
	p := iam.Principal{SubjectID: integrationOwner, WorkspaceIDs: []string{integrationWorkspace}}
	store := &integrationBindings{values: map[string]executionenvironment.Binding{}}
	g := cloudWorkspaceGuard{router: &executionenvironment.Router{Store: store}}
	query := url.Values{"workspaceId": {integrationWorkspace}, "conversationId": {"conversation"}, "projectId": {"project"}}
	if err := g.ValidateWorkspace(t.Context(), p, "/internal/v1/session-workspaces/read", query, nil); err != nil {
		t.Fatal(err)
	}
	if len(store.values) != 0 {
		t.Fatal("a read created resource bindings")
	}
	if err := g.ValidateWorkspace(t.Context(), p, "/internal/v1/session-workspaces/prepare", query, nil); err != nil {
		t.Fatal(err)
	}
	if len(store.values) != 2 {
		t.Fatal("cloud prepare did not bind both source identities")
	}
	if err := g.ValidateWorkspace(t.Context(), p, "read", query, []byte(`{`)); !errors.Is(err, conversationworkspace.ErrInvalid) {
		t.Fatalf("invalid body=%v", err)
	}
	body, _ := json.Marshal(map[string]string{"workspaceId": integrationWorkspace, "projectId": "body-project", "conversationId": "body-conversation"})
	if err := g.ValidateWorkspace(t.Context(), p, "/internal/v1/session-workspaces/prepare", nil, body); err != nil {
		t.Fatal(err)
	}
	value, _ := json.Marshal(api.Conversation{UserID: p.SubjectID, WorkspaceID: integrationWorkspace, ID: "prepared", ProjectID: "body-project"})
	if err := g.ValidateConversation(t.Context(), p, api.Request{Operation: "prepare", WorkspaceID: integrationWorkspace, Value: value}); err != nil {
		t.Fatal(err)
	}
	if err := g.ValidateProject(t.Context(), p, integrationWorkspace, "body-project"); err != nil {
		t.Fatal(err)
	}
}

type appearingLegacyBinding struct{ reads, binds int }

func (s *appearingLegacyBinding) Get(context.Context, string, string, string) (executionenvironment.Binding, bool, error) {
	s.reads++
	if s.reads == 1 {
		return executionenvironment.Binding{}, false, nil
	}
	return executionenvironment.Binding{WorkspaceID: integrationWorkspace, MachineID: integrationMachine}, true, nil
}
func (s *appearingLegacyBinding) Bind(context.Context, string, string, string, executionenvironment.Binding) error {
	s.binds++
	return nil
}

func TestCloudGuardRejectsLegacyBindingAppearingBetweenCheckAndCreate(t *testing.T) {
	t.Parallel()
	store := &appearingLegacyBinding{}
	guard := cloudWorkspaceGuard{router: &executionenvironment.Router{Store: store}}
	p := iam.Principal{SubjectID: integrationOwner, WorkspaceIDs: []string{integrationWorkspace}}
	request := api.Request{Operation: "project.create", WorkspaceID: integrationWorkspace, ProjectID: "project"}
	if err := guard.ValidateConversation(t.Context(), p, request); !errors.Is(err, conversationworkspace.ErrConflict) {
		t.Fatalf("err=%v", err)
	}
	if store.binds != 0 {
		t.Fatal("concurrent retired binding was propagated to a new resource")
	}
}
