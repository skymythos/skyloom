package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestConversationDirectoryNativeExcludesGroupsBeforePageAndMarksOnlyPage(t *testing.T) {
	rows := []workspaceagent.Conversation{{ID: "group"}, {ID: "one"}, {ID: "two"}, {ID: "three"}}
	calls, imCalls := 0, 0
	r := workspaceagent.NewLocalConversationRepositoryForTest(workspaceagent.TestLocalConversationRepository{
		GroupExecutions: func(_ context.Context, owner, workspace string) (map[string]struct{}, error) {
			if owner != "owner" || workspace != "workspace" {
				t.Fatalf("group authority: %s %s", owner, workspace)
			}
			return map[string]struct{}{"group": {}}, nil
		},
		IMOrigins: func(_ context.Context, owner, workspace string) (map[string]struct{}, error) {
			imCalls++
			if owner != "owner" || workspace != "workspace" {
				t.Fatalf("IM authority: %s %s", owner, workspace)
			}
			return map[string]struct{}{"one": {}, "three": {}}, nil
		},
		Transport: localTransportFunc(func(_ context.Context, owner string, q api.Request) (api.Response, error) {
			calls++
			var query api.ConversationListQuery
			if err := json.Unmarshal(q.Value, &query); err != nil {
				t.Fatal(err)
			}
			if owner != "owner" || q.WorkspaceID != "workspace" || q.Operation != api.OperationConversationListPage || query.Offset != 1 || query.Limit != 1 || !slices.Contains(query.ExcludedIDs, "group") {
				t.Fatalf("native page did not receive filtered bounds: owner=%s request=%+v query=%+v", owner, q, query)
			}
			page := workspaceagent.SliceConversationPage(workspaceagent.ExcludeConversationIDs(rows, query.ExcludedIDs), query)
			raw, err := json.Marshal(page)
			if err != nil {
				t.Fatal(err)
			}
			return api.Response{Data: raw}, nil
		}),
	})
	page, err := r.ListPersonalConversationPage(t.Context(), "owner", "workspace", workspaceagent.ConversationTypeAgentSession, api.ConversationListQuery{Offset: 1, Limit: 1})
	if err != nil || calls != 1 || imCalls != 1 || page.Total != 3 || len(page.Items) != 1 || page.Items[0].ID != "two" || page.Items[0].OriginChannel != "" {
		t.Fatalf("page/total/IM changed: %+v calls=%d IM=%d err=%v", page, calls, imCalls, err)
	}
	for _, row := range rows {
		if row.OriginChannel != "" {
			t.Fatal("off-page source was mutated")
		}
	}
}

func TestConversationDirectoryOldRunnerInvalidFallsBackThenFiltersAndSorts(t *testing.T) {
	at := time.Now().UTC()
	rows := []workspaceagent.Conversation{{ID: "z", UpdatedAt: at}, {ID: "group", UpdatedAt: at.Add(time.Hour)}, {ID: "a", UpdatedAt: at}, {ID: "old", UpdatedAt: at.Add(-time.Hour)}}
	var operations []string
	r := workspaceagent.NewLocalConversationRepositoryForTest(workspaceagent.TestLocalConversationRepository{GroupExecutions: func(context.Context, string, string) (map[string]struct{}, error) {
		return map[string]struct{}{"group": {}}, nil
	},
		IMOrigins: func(context.Context, string, string) (map[string]struct{}, error) {
			return map[string]struct{}{"z": {}}, nil
		},
		Transport: localTransportFunc(func(_ context.Context, _ string, q api.Request) (api.Response, error) {
			operations = append(operations, q.Operation)
			if q.Operation == api.OperationConversationListPage {
				return api.Response{Error: "invalid"}, nil
			}
			raw, err := json.Marshal(rows)
			if err != nil {
				t.Fatal(err)
			}
			return api.Response{Data: raw}, nil
		}),
	})
	page, err := r.ListPersonalConversationPage(t.Context(), "owner", "workspace", workspaceagent.ConversationTypeAgentSession, api.ConversationListQuery{Offset: 1, Limit: 1})
	if err != nil || !slices.Equal(operations, []string{api.OperationConversationListPage, "list"}) || page.Total != 3 || len(page.Items) != 1 || page.Items[0].ID != "z" || page.Items[0].OriginChannel != "im" {
		t.Fatalf("old runner fallback changed: %+v operations=%v err=%v", page, operations, err)
	}
}

func TestConversationDirectoryNativeDoesNotSwallowRealFailures(t *testing.T) {
	for _, scenario := range []struct {
		name, responseError  string
		transportError, want error
		fallback             bool
	}{
		{"forbidden", "forbidden", nil, workspaceagent.ErrForbidden, false},
		{"transport", "", errors.New("network down"), workspaceagent.ErrAgentServerUnavailable, false},
		{"legacy read failed", "invalid", nil, workspaceagent.ErrAgentServerUnavailable, true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			calls := 0
			r := workspaceagent.NewLocalConversationRepositoryForTest(workspaceagent.TestLocalConversationRepository{Transport: localTransportFunc(func(_ context.Context, _ string, q api.Request) (api.Response, error) {
				calls++
				if q.Operation == "list" {
					return api.Response{}, errors.New("legacy read failed")
				}
				return api.Response{Error: scenario.responseError}, scenario.transportError
			})})
			_, err := r.ListPersonalConversationPage(t.Context(), "owner", "workspace", workspaceagent.ConversationTypeAgentSession, api.ConversationListQuery{Limit: 1})
			wantCalls := 1
			if scenario.fallback {
				wantCalls = 2
			}
			if !errors.Is(err, scenario.want) || calls != wantCalls {
				t.Fatalf("failure became empty/fallback: calls=%d err=%v", calls, err)
			}
		})
	}
	sentinel := errors.New("classification unavailable")
	r := &workspaceagent.LocalConversationRepository{GroupExecutions: func(context.Context, string, string) (map[string]struct{}, error) { return nil, sentinel }}
	if _, err := r.ListPersonalConversationPage(t.Context(), "owner", "workspace", workspaceagent.ConversationTypeAgentSession, api.ConversationListQuery{Limit: 1}); !errors.Is(err, sentinel) {
		t.Fatalf("classification error swallowed: %v", err)
	}
	r = workspaceagent.NewLocalConversationRepositoryForTest(workspaceagent.TestLocalConversationRepository{
		IMOrigins: func(context.Context, string, string) (map[string]struct{}, error) { return nil, sentinel },
		Transport: localTransportFunc(func(context.Context, string, api.Request) (api.Response, error) {
			return api.Response{Data: json.RawMessage(`{"items":[{"id":"one"}],"total":1}`)}, nil
		}),
	})
	if _, err := r.ListPersonalConversationPage(t.Context(), "owner", "workspace", workspaceagent.ConversationTypeAgentSession, api.ConversationListQuery{Limit: 1}); !errors.Is(err, sentinel) {
		t.Fatalf("IM source failure swallowed: %v", err)
	}
}

func TestConversationDirectoryNativeRejectsMalformedPage(t *testing.T) {
	for _, body := range []string{`{"items":[],"total":-1}`, `{"items":[{"id":"one"},{"id":"two"}],"total":2}`, `{"items":[{"id":"one"}],"total":0}`} {
		r := workspaceagent.NewLocalConversationRepositoryForTest(workspaceagent.TestLocalConversationRepository{Transport: localTransportFunc(func(context.Context, string, api.Request) (api.Response, error) {
			return api.Response{Data: json.RawMessage(body)}, nil
		})})
		if _, err := r.ListPersonalConversationPage(t.Context(), "owner", "workspace", workspaceagent.ConversationTypeAgentSession, api.ConversationListQuery{Limit: 1}); !errors.Is(err, workspaceagent.ErrInvalid) {
			t.Fatalf("malformed page accepted %s: %v", body, err)
		}
	}
}

func TestConversationDirectoryLocalRejectsInvalidScopeBeforeClassificationOrRPC(t *testing.T) {
	calls := 0
	r := workspaceagent.NewLocalConversationRepositoryForTest(workspaceagent.TestLocalConversationRepository{
		GroupExecutions: func(context.Context, string, string) (map[string]struct{}, error) {
			calls++
			return nil, errors.New("unexpected classification")
		},
		Transport: localTransportFunc(func(context.Context, string, api.Request) (api.Response, error) {
			calls++
			return api.Response{}, errors.New("unexpected RPC")
		}),
	})
	for _, scope := range []struct {
		owner, workspace string
		kind             workspaceagent.ConversationType
	}{
		{"", "workspace", workspaceagent.ConversationTypeAgentSession},
		{"owner", " ", workspaceagent.ConversationTypeAgentSession},
		{"owner", "workspace", "unknown"},
	} {
		if _, err := r.ListPersonalConversationPage(t.Context(), scope.owner, scope.workspace, scope.kind, api.ConversationListQuery{Limit: 1}); !errors.Is(err, workspaceagent.ErrInvalid) || calls != 0 {
			t.Fatalf("invalid local scope reached classification/RPC: %+v calls=%d err=%v", scope, calls, err)
		}
	}
}
