package workspaceagent_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/conversationpg"
	executionenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
)

func TestInboxSnapshotOnlyForSingleHealthySkybotList(t *testing.T) {
	t.Parallel()
	q := api.InboxQuery{Source: "skybot", Limit: 10}
	batch := api.InboxBatch{Items: []api.InboxItem{}, SnapshotVersion: "sqlite:example"}
	healthy := workspaceagent.InboxReadForTest(workspaceagent.TestInboxRead{Source: "skybot", Batch: batch})
	other := workspaceagent.InboxReadForTest(workspaceagent.TestInboxRead{Source: "assistant", Batch: batch})
	failed := workspaceagent.InboxReadForTest(workspaceagent.TestInboxRead{Source: "skybot", Batch: batch, Err: errors.New("offline")})
	for _, tt := range []struct {
		name  string
		query api.InboxQuery
		reads []workspaceagent.InboxRead
		want  string
	}{
		{"empty", q, []workspaceagent.InboxRead{healthy}, batch.SnapshotVersion},
		{"offline", q, []workspaceagent.InboxRead{failed}, ""},
		{"mixed", q, []workspaceagent.InboxRead{other, healthy}, ""},
		{"assistant", q, []workspaceagent.InboxRead{other}, ""},
		{"unfiltered", api.InboxQuery{Limit: 10}, []workspaceagent.InboxRead{healthy}, ""},
		{"tracking", api.InboxQuery{Source: "skybot", Limit: 10, ItemIDs: []string{"skybot-question:id"}}, []workspaceagent.InboxRead{healthy}, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			page := workspaceagent.MergeInbox(tt.query, tt.reads)
			if page.SnapshotVersion != tt.want {
				t.Fatalf("snapshot = %q, want %q", page.SnapshotVersion, tt.want)
			}
			data, err := json.Marshal(page)
			if err != nil || bytes.Contains(data, []byte(batch.SnapshotVersion)) {
				t.Fatalf("raw version leaked: %s %v", data, err)
			}
		})
	}
}

func TestInboxSnapshotCompatibilityAcrossAuthorities(t *testing.T) {
	t.Parallel()
	q := api.InboxQuery{Source: "skybot", Limit: 1}
	reply := json.RawMessage(`{"items":[],"hasMore":false}`)
	repo := workspaceagent.NewLocalConversationRepositoryForTest(workspaceagent.TestLocalConversationRepository{
		Transport: localTransportFunc(func(context.Context, string, api.Request) (api.Response, error) {
			return api.Response{Data: reply}, nil
		}),
	})
	legacy, err := repo.ListInbox(t.Context(), "owner", "ws", q)
	if err != nil || legacy.SnapshotVersion != "" || len(legacy.Sources) != 1 || legacy.Sources[0].Status != "ready" {
		t.Fatalf("legacy response: %+v %v", legacy, err)
	}
	reply = json.RawMessage(`{"items":[{"id":"skybot-question:q","createdAt":"2026-01-01T00:00:00Z"}],"hasMore":true,"snapshotVersion":"sqlite:example"}`)
	current, err := repo.ListInbox(t.Context(), "owner", "ws", q)
	if err != nil || current.SnapshotVersion != "sqlite:example" || current.NextCursor == "" {
		t.Fatalf("current response: %+v %v", current, err)
	}
	pg := newTestPGAuthorityRepo(t, conversationpg.NewMemoryStore(transcriptstore.NewMemoryBlobSink()), &stubCloudExecutor{})
	empty, err := pg.ListInbox(t.Context(), "owner", "ws", q)
	if err != nil || len(empty.Items) != 0 || empty.SnapshotVersion == "" || empty.SnapshotVersion == current.SnapshotVersion {
		t.Fatalf("PG authority response: %+v %v", empty, err)
	}
}

func TestInboxMergeDoesNotAdvancePastUnavailableSource(t *testing.T) {
	at := time.Now().UTC()
	q := api.InboxQuery{Limit: 1}
	items := []api.InboxItem{{ID: "assistant-question:1", CreatedAt: at}, {ID: "assistant-question:2", CreatedAt: at.Add(time.Second)}}
	reads := []workspaceagent.InboxRead{workspaceagent.InboxReadForTest(workspaceagent.TestInboxRead{Source: "assistant", Batch: api.InboxBatch{Items: items, HasMore: true}}), workspaceagent.InboxReadForTest(workspaceagent.TestInboxRead{Source: "skybot", Err: errors.New("offline")})}
	page := workspaceagent.MergeInbox(q, reads)
	if page.Count != nil || page.Coverage != "partial" || page.NextCursor != "" || len(page.Items) != 1 || page.Items[0].ID != "assistant-question:2" || page.Sources[1].Status != "unavailable" {
		t.Fatalf("false completeness %+v", page)
	}
	(*reads[1].ErrPtrForTest()) = nil
	(*reads[1].BatchPtrForTest()) = api.InboxBatch{Items: []api.InboxItem{{ID: "skybot-question:3", CreatedAt: at.Add(2 * time.Second)}}}
	page = workspaceagent.MergeInbox(q, reads)
	cursor, err := workspaceagent.ParseInboxCursor(page.NextCursor)
	if err != nil || cursor == nil || cursor.ID != "skybot-question:3" {
		t.Fatalf("unstable global cursor %+v %v", page, err)
	}
}

func TestInboxMissingReferencesDoNotConvertUnavailableToResolved(t *testing.T) {
	q := api.InboxQuery{Limit: 1, ItemIDs: []string{"skybot-question:missing", "assistant-question:deleted"}}
	page := workspaceagent.MergeInbox(q, []workspaceagent.InboxRead{workspaceagent.InboxReadForTest(workspaceagent.TestInboxRead{Source: "assistant"}), workspaceagent.InboxReadForTest(workspaceagent.TestInboxRead{Source: "skybot", Err: workspaceagent.ErrAgentServerUnavailable})})
	if len(page.MissingItemIDs) != 1 || page.MissingItemIDs[0] != "assistant-question:deleted" || len(page.Items) != 0 {
		t.Fatalf("unobserved item was closed %+v", page)
	}
}

type inboxOwnerProbe struct {
	workspaceagent.Repository
	user, workspace string
}

func (r *inboxOwnerProbe) ListInbox(_ context.Context, user, workspace string, _ api.InboxQuery) (workspaceagent.NativeInboxPage, error) {
	r.user, r.workspace = user, workspace
	return workspaceagent.NativeInboxPage{}, nil
}

func TestInboxApplicationKeepsCurrentOwnerAndWorkspace(t *testing.T) {
	repo := &inboxOwnerProbe{}
	a := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{Turns: workspaceagent.NewServiceForTest(workspaceagent.TestService{Repository: repo})})
	q := api.InboxQuery{Limit: 10}
	if _, err := a.ListInbox(t.Context(), iam.Principal{SubjectID: "owner", WorkspaceIDs: []string{"w"}}, "other", q); !errors.Is(err, workspaceagent.ErrForbidden) || repo.user != "" {
		t.Fatalf("unauthorized query reached source: %v", err)
	}
	if _, err := a.ListInbox(t.Context(), iam.Principal{SubjectID: "owner", WorkspaceIDs: []string{"w"}}, "w", q); err != nil || repo.user != "owner" || repo.workspace != "w" {
		t.Fatalf("owner scope %+v %v", repo, err)
	}
}

type inboxSandboxCoordinatorStub struct {
	snapshot workspaceagent.PersonalSandboxSnapshot
	err      error
	override func() (bool, string, bool)
}

func (s *inboxSandboxCoordinatorStub) PersonalSandboxState(context.Context, iam.Principal) (workspaceagent.PersonalSandboxSnapshot, error) {
	return s.snapshot, s.err
}

func (s *inboxSandboxCoordinatorStub) EnsurePersonalSandbox(context.Context, iam.Principal, string) (workspaceagent.PersonalSandboxSnapshot, error) {
	return s.snapshot, s.err
}

type inboxClassifierCoordinatorStub struct {
	*inboxSandboxCoordinatorStub
}

func (s inboxClassifierCoordinatorStub) PersonalSandboxInboxFallback(context.Context, iam.Principal) (bool, string, bool) {
	return s.override()
}

func TestInboxClassifiesPersonalSandboxLifecycleWithoutMaskingFaults(t *testing.T) {
	t.Parallel()
	coordinator := &inboxSandboxCoordinatorStub{}
	repo := workspaceagent.NewLocalConversationRepositoryForTest(workspaceagent.TestLocalConversationRepository{
		Transport: localTransportFunc(func(context.Context, string, api.Request) (api.Response, error) {
			return api.Response{}, errors.New("sandbox endpoint unavailable")
		}),
	})
	app := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{
		Turns:              workspaceagent.NewServiceForTest(workspaceagent.TestService{Repository: repo}),
		SandboxCoordinator: coordinator,
	})
	principal := iam.Principal{SubjectID: "owner", WorkspaceIDs: []string{"ws"}}
	skybotQuery := api.InboxQuery{Source: "skybot", Limit: 10}
	trackQuery := api.InboxQuery{Source: "skybot", Limit: 10, ItemIDs: []string{"skybot-question:q1"}}

	coordinator.snapshot = workspaceagent.PersonalSandboxSnapshot{Exists: false, ColdOrWaking: true}
	uncreated, err := app.ListInbox(t.Context(), principal, "ws", skybotQuery)
	if err != nil || len(uncreated.Sources) != 1 || uncreated.Sources[0].Status != "ready" || uncreated.Sources[0].Reason != "" || uncreated.SnapshotVersion == "" {
		t.Fatalf("uncreated sandbox should be ready empty: %+v %v", uncreated, err)
	}
	uncreatedTrack, err := app.ListInbox(t.Context(), principal, "ws", trackQuery)
	if err != nil || len(uncreatedTrack.MissingItemIDs) != 1 || uncreatedTrack.MissingItemIDs[0] != "skybot-question:q1" {
		t.Fatalf("uncreated sandbox should release stale followups: %+v %v", uncreatedTrack, err)
	}

	classifierApp := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{
		Turns:              workspaceagent.NewServiceForTest(workspaceagent.TestService{Repository: repo}),
		SandboxCoordinator: inboxClassifierCoordinatorStub{coordinator},
	})
	coordinator.override = func() (bool, string, bool) { return true, workspaceagent.InboxReasonSandboxStarting, true }
	checkingPage, err := classifierApp.ListInbox(t.Context(), principal, "ws", skybotQuery)
	if err != nil || len(checkingPage.Sources) != 1 || checkingPage.Sources[0].Status != "unavailable" || checkingPage.Sources[0].Reason != workspaceagent.InboxReasonSandboxStarting {
		t.Fatalf("classifier checking state mismatch: %+v %v", checkingPage, err)
	}

	for _, tc := range []struct {
		name       string
		snapshot   workspaceagent.PersonalSandboxSnapshot
		stateErr   error
		ctx        context.Context
		wantReason string
	}{
		{
			name:       "stopped",
			snapshot:   workspaceagent.PersonalSandboxSnapshot{Exists: true, Stopped: true, ColdOrWaking: true},
			wantReason: workspaceagent.InboxReasonSandboxStopped,
		},
		{
			name:       "waking",
			snapshot:   workspaceagent.PersonalSandboxSnapshot{Exists: true, Waking: true, ColdOrWaking: true},
			wantReason: workspaceagent.InboxReasonSandboxStarting,
		},
		{
			name:       "upgrading",
			snapshot:   workspaceagent.PersonalSandboxSnapshot{Exists: true, Stopped: true, ColdOrWaking: false},
			wantReason: workspaceagent.InboxReasonSandboxStarting,
		},
		{
			name:       "recovery_required",
			snapshot:   workspaceagent.PersonalSandboxSnapshot{Exists: true, RecoveryRequired: true},
			wantReason: "",
		},
		{
			name:       "unhealthy_running",
			snapshot:   workspaceagent.PersonalSandboxSnapshot{Exists: true, Ready: true, Healthy: false},
			wantReason: "",
		},
		{
			name:       "state_error",
			stateErr:   errors.New("db unavailable"),
			wantReason: "",
		},
		{
			name:       "machine_target",
			snapshot:   workspaceagent.PersonalSandboxSnapshot{Exists: false, ColdOrWaking: true},
			ctx:        executionenvironment.WithMachine(t.Context(), "machine:dev-box"),
			wantReason: "",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			coordinator.snapshot = tc.snapshot
			coordinator.err = tc.stateErr
			reqCtx := tc.ctx
			if reqCtx == nil {
				reqCtx = t.Context()
			}
			page, listErr := app.ListInbox(reqCtx, principal, "ws", skybotQuery)
			if listErr != nil || len(page.Sources) != 1 || page.Sources[0].Status != "unavailable" || page.Sources[0].Reason != tc.wantReason || page.SnapshotVersion != "" {
				t.Fatalf("got %+v err=%v, want unavailable reason=%q", page, listErr, tc.wantReason)
			}
			tracked, trackErr := app.ListInbox(reqCtx, principal, "ws", trackQuery)
			if trackErr != nil || len(tracked.MissingItemIDs) != 0 {
				t.Fatalf("unavailable sandbox must retain followups: %+v %v", tracked, trackErr)
			}
		})
	}
}
