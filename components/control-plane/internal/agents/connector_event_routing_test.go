package agentsservice

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

type multiWorkspaceCredentials struct{ ModelCredentials }

func (c multiWorkspaceCredentials) Bind(ctx context.Context, workspace, ref, runtime string) (automation.ModelBinding, error) {
	return c.ModelCredentials.Bind(ctx, "w", ref, runtime)
}

func saveBoundConnectorRevision(t *testing.T, q *EventQueue, workspace, id string) {
	t.Helper()
	def := definition()
	def.ID, def.WorkspaceID, def.Revision = id, workspace, 1
	def.Repositories = []automation.Repository{{ConnectorID: "github-com", URL: "https://github.com/acme/widgets"}}
	if _, err := q.Store.SaveDefinition(t.Context(), def, 0); err != nil {
		t.Fatal(err)
	}
	rev, err := automation.Freeze(def, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = q.Store.Publish(t.Context(), rev); err != nil {
		t.Fatal(err)
	}
}

func TestGlobalConnectorEventFansOutOnceAcrossWorkspaces(t *testing.T) {
	q := eventQueueFixture(t)
	q.Service.Credentials = multiWorkspaceCredentials{newFakeCredentials()}
	p := principal(iam.WorkspaceMember)
	p.WorkspaceIDs = append(p.WorkspaceIDs, "quality")
	p.Memberships = append(p.Memberships, iam.Membership{WorkspaceID: "quality", Role: iam.WorkspaceMember})
	q.Principal = func(context.Context, string) (iam.Principal, error) { return p, nil }
	q.Service.Principals = q.Principal
	saveBoundConnectorRevision(t, q, "w", "bound-first")
	saveBoundConnectorRevision(t, q, "quality", "regression")
	var err error
	source := ConnectorEventSource("github", "github-com")
	for _, s := range []automation.Subscription{
		{ID: "review", WorkspaceID: "w", DefinitionID: "bound-first", Revision: 1},
		{ID: "regression", WorkspaceID: "quality", DefinitionID: "regression", Revision: 1, Filters: &automation.EventFilters{Branch: "main", Label: "needs, review"}},
		{ID: "wrong-branch", WorkspaceID: "w", DefinitionID: "bound-first", Revision: 1, Filters: &automation.EventFilters{Branch: "release"}},
		{ID: "partial-label", WorkspaceID: "w", DefinitionID: "bound-first", Revision: 1, Filters: &automation.EventFilters{Label: "review"}},
	} {
		s.Enabled, s.Source, s.Type, s.Subject, s.CreatedBy = true, source, "github.pull_request.synchronize", "acme/widgets", "member"
		s.Mapping = map[string]string{"value": "title"}
		s.Derived = true
		if err = q.upsertFlowSubscription(t.Context(), s); err != nil {
			t.Fatal(err)
		}
	}
	e := automation.Event{ID: "global-delivery", WorkspaceID: GlobalConnectorEventScope, Source: source, Type: "github.pull_request.synchronize", Subject: "acme/widgets", OccurredAt: time.Now().UTC(), DeliveryDigest: hashValue("raw webhook"), Data: map[string]any{"title": "Review changes", "base_branch": "main", "labels_json": `["needs, review"]`}}
	// 并发重投只能产生一条持久化入站行；缺省时间戳的变化不算内容冲突。
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for range 8 {
		wg.Go(func() {
			copy := e
			copy.OccurredAt = time.Now().UTC()
			_, err := q.Accept(t.Context(), copy)
			errs <- err
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	routeAll(t, q)
	for _, workspace := range []string{"w", "quality"} {
		receipt, err := q.Receipt(t.Context(), workspace, source, e.ID)
		if err != nil || len(receipt.Routes) != 1 {
			t.Fatalf("%s receipt=%+v err=%v", workspace, receipt, err)
		}
		if receipt.Event.WorkspaceID != workspace {
			t.Fatal("global scope leaked into workspace event")
		}
	}
	// 后加订阅、重投不会重新路由已经持久化的投递。
	if err = q.upsertFlowSubscription(t.Context(), automation.Subscription{ID: "late", WorkspaceID: "w", DefinitionID: "bound-first", Revision: 1, Enabled: true, Source: source, Type: e.Type, Subject: e.Subject, CreatedBy: "member"}); err != nil {
		t.Fatal(err)
	}
	if _, err = q.Accept(t.Context(), e); err != nil {
		t.Fatal(err)
	}
	routeAll(t, q)
	for range 4 {
		claimed, err := q.ConsumeOne(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if !claimed {
			break
		}
	}
	for _, workspace := range []string{"w", "quality"} {
		receipt, err := q.Receipt(t.Context(), workspace, source, e.ID)
		if err != nil || len(receipt.Routes) != 1 || receipt.Routes[0].Status != "admitted" || receipt.Routes[0].RunID == "" {
			t.Fatalf("%s receipt=%+v err=%v", workspace, receipt, err)
		}
	}
	e.DeliveryDigest = hashValue("different raw webhook")
	if _, err = q.Accept(t.Context(), e); !errors.Is(err, ErrConflict) {
		t.Fatalf("content conflict=%v", err)
	}
}

func TestGlobalConnectorRoutingRollsBackPartialFanout(t *testing.T) {
	q := eventQueueFixture(t)
	source := ConnectorEventSource("github", "github-com")
	for _, workspace := range []string{"a", "z"} {
		saveBoundConnectorRevision(t, q, workspace, "first")
		err := q.upsertFlowSubscription(t.Context(), automation.Subscription{ID: "sub", WorkspaceID: workspace, Enabled: true, Source: source, Type: "github.push", Subject: "acme/widgets", DefinitionID: "first", Revision: 1, CreatedBy: "member"})
		if err != nil {
			t.Fatal(err)
		}
	}
	e := automation.Event{ID: "collision", WorkspaceID: "z", Source: source, Type: "github.push", Subject: "acme/widgets", DeliveryDigest: "raw"}
	if _, err := q.Accept(t.Context(), e); err != nil {
		t.Fatal(err)
	}
	// 先将旧工作区事件排空，接着模拟全局入口在第二个目标发生键冲突。
	routeAll(t, q)
	e.WorkspaceID = GlobalConnectorEventScope
	if _, err := q.Accept(t.Context(), e); err != nil {
		t.Fatal(err)
	}
	if _, err := q.RouteOne(t.Context()); err != nil {
		t.Fatalf("collision=%v", err)
	}
	if _, err := q.Receipt(t.Context(), "a", source, e.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("partial fanout escaped transaction: %v", err)
	}
	var status string
	if err := q.Store.Pool.QueryRow(t.Context(), `SELECT status FROM cowork_events WHERE workspace_id=$1 AND id=$2`, GlobalConnectorEventScope, e.ID).Scan(&status); err != nil || status != "conflict" {
		t.Fatalf("source status=%s err=%v", status, err)
	}
	e.ID = "after-collision"
	if _, err := q.Accept(t.Context(), e); err != nil {
		t.Fatal(err)
	}
	routeAll(t, q)
	if _, err := q.Receipt(t.Context(), "a", source, e.ID); err != nil {
		t.Fatalf("subsequent event blocked: %v", err)
	}
}

func TestEventFiltersUseProviderFieldsAndExactLabels(t *testing.T) {
	for _, tc := range []struct {
		kind    string
		data    map[string]any
		filters *automation.EventFilters
		want    bool
	}{
		{"github.push", map[string]any{"branch": "main"}, &automation.EventFilters{Branch: "main"}, true},
		{"github.pull_request.opened", map[string]any{"head_branch": "main", "base_branch": "release"}, &automation.EventFilters{Branch: "main"}, false},
		{"github.pull_request.opened", map[string]any{"base_branch": "main", "labels_json": `["a, b"]`}, &automation.EventFilters{Branch: "main", Label: "a, b"}, true},
		{"github.issues.opened", map[string]any{"labels_json": `["a, b"]`}, &automation.EventFilters{Label: "b"}, false},
		{"github.issues.opened", nil, &automation.EventFilters{Label: "b"}, false},
	} {
		t.Run(fmt.Sprintf("%s-%v", tc.kind, tc.filters), func(t *testing.T) {
			if got := matchesEventFilters(automation.Event{Type: tc.kind, Data: tc.data}, tc.filters); got != tc.want {
				t.Fatalf("match=%v", got)
			}
		})
	}
}

func TestGitHubTriggerRequiresBoundRepository(t *testing.T) {
	def := definition()
	def.Trigger = &automation.Trigger{Kind: automation.TriggerEvent, ConnectorID: "github-com", EventTypes: []string{"github.push"}, Subject: "acme/widgets"}
	for _, repository := range []automation.Repository{
		{ConnectorID: "github-com", URL: "https://github.com/acme/other"},
		{ConnectorID: "other", URL: "https://github.com/acme/widgets"},
	} {
		def.Repositories = []automation.Repository{repository}
		if err := validateDraft(def); !errors.Is(err, ErrInvalid) {
			t.Fatalf("unbound subject accepted: %v", err)
		}
	}
	def.Repositories = []automation.Repository{{ConnectorID: "github-com", URL: "https://github.com/acme/widgets.git"}}
	if err := validateDraft(def); err != nil {
		t.Fatal(err)
	}
	def.Trigger.Filters = &automation.EventFilters{Branch: strings.Repeat("a", 201)}
	if err := validateDraft(def); !errors.Is(err, ErrInvalid) {
		t.Fatalf("oversize filter=%v", err)
	}
}

func TestConnectorSubscriptionRejectsUnboundSubjectAndFiltersLegacy(t *testing.T) {
	q := eventQueueFixture(t)
	saveBoundConnectorRevision(t, q, "w", "bound-first")
	source := ConnectorEventSource("github", "github-com")
	sub := automation.Subscription{ID: "manual", WorkspaceID: "w", DefinitionID: "bound-first", Revision: 1,
		Enabled: true, Source: source, Type: "github.push", Subject: "victim/repo"}
	if _, err := q.SaveSubscription(t.Context(), principal(iam.WorkspaceMember), sub, 0); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unbound manual subscription = %v", err)
	}
	sub.Subject = "acme/widgets"
	if _, err := q.SaveSubscription(t.Context(), principal(iam.WorkspaceMember), sub, 0); err != nil {
		t.Fatalf("bound manual subscription = %v", err)
	}
	// 历史手工订阅绕过当前保存校验，模拟升级前留下的记录。
	legacy := automation.Subscription{ID: "legacy", WorkspaceID: "w", DefinitionID: "first", Revision: 1,
		Enabled: true, Source: source, Type: "github.push", Subject: "victim/repo", CreatedBy: "member"}
	if err := q.upsertFlowSubscription(t.Context(), legacy); err != nil {
		t.Fatal(err)
	}
	event := automation.Event{ID: "legacy-delivery", WorkspaceID: GlobalConnectorEventScope, Source: source,
		Type: "github.push", Subject: "victim/repo", DeliveryDigest: hashValue("legacy body")}
	if _, err := q.Accept(t.Context(), event); err != nil {
		t.Fatal(err)
	}
	routeAll(t, q)
	if _, err := q.Receipt(t.Context(), "w", source, event.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("legacy subscription materialized event: %v", err)
	}
}
