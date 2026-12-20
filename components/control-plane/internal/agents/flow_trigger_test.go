package agentsservice

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

var flowRoot = strings.Repeat("r", 32)

// flowAdmin 是两个工作区的管理员。
func flowAdmin() iam.Principal {
	return iam.Principal{SubjectID: "member", WorkspaceIDs: []string{"w", "w2"}, Memberships: []iam.Membership{{WorkspaceID: "w", Role: iam.WorkspaceAdmin}, {WorkspaceID: "w2", Role: iam.WorkspaceAdmin}}}
}

func flowTriggerFixture(t *testing.T) (*EventQueue, EventIngress) {
	t.Helper()
	q := eventQueueFixture(t)
	q.Service.Webhooks = FlowWebhooks{RootSecret: flowRoot}
	return q, EventIngress{Queue: q, Sources: map[string]IngressSource{}, Derived: []DerivedSources{nil, FlowSources{Service: q.Service}}}
}

// publishTrigger 保存一个新草稿，然后发布它。
func publishTrigger(t *testing.T, q *EventQueue, workspace, id, kind string) automation.Revision {
	t.Helper()
	def := definition()
	def.ID, def.WorkspaceID, def.Trigger = id, workspace, &automation.Trigger{Kind: kind}
	current, err := q.Store.GetDefinition(t.Context(), workspace, id)
	if err != nil && !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	saved, err := q.Service.Save(t.Context(), flowAdmin(), def, current.Revision)
	if err != nil {
		t.Fatal(err)
	}
	revision, err := q.Service.Publish(t.Context(), flowAdmin(), workspace, id, saved.Revision)
	if err != nil {
		t.Fatal(err)
	}
	return revision
}

func postFlowHook(h EventIngress, path, secret, body string) int {
	return postFlowHookRecorder(h, path, secret, body).Code
}

func postFlowHookRecorder(h EventIngress, path, secret, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", path, strings.NewReader(body))
	timestamp := strconv.FormatInt(time.Now().Unix(), 10)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(timestamp + "." + body))
	r.Header.Set("X-Cowork-Timestamp", timestamp)
	r.Header.Set("X-Cowork-Signature", hex.EncodeToString(mac.Sum(nil)))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func flowSecret(t *testing.T, q *EventQueue, workspace, id string) string {
	t.Helper()
	view, err := q.Service.FlowTrigger(t.Context(), flowAdmin(), workspace, id)
	if err != nil || view.Kind != automation.TriggerWebhook || view.Secret == "" || view.WebhookURL != "/hooks/cowork/flows/"+workspace+"/"+id {
		t.Fatalf("FlowTrigger = %#v, %v", view, err)
	}
	return view.Secret
}

func TestPostgresFlowWebhookAcceptanceIsDeprecated(t *testing.T) {
	q, h := flowTriggerFixture(t)
	publishTrigger(t, q, "w", "first", automation.TriggerWebhook)
	secret := flowSecret(t, q, "w", "first")
	body := `{"id":"hook-deprecated","occurredAt":"2026-10-07T09:00:00Z","data":{"value":"from hook"}}`
	w := postFlowHookRecorder(h, "/hooks/cowork/flows/w/first", secret, body)
	if w.Code != 202 {
		t.Fatalf("signed webhook = %d", w.Code)
	}
	if w.Header().Get("Deprecation") != "true" || w.Header().Get("Link") != flowWebhookSuccessorLink {
		t.Fatalf("webhook headers = %v", w.Header())
	}
}

func TestPostgresFlowWebhookCreatesARun(t *testing.T) {
	q, h := flowTriggerFixture(t)
	publishTrigger(t, q, "w", "first", automation.TriggerWebhook)
	secret := flowSecret(t, q, "w", "first")
	body := `{"id":"hook-1","occurredAt":"2026-10-07T09:00:00Z","data":{"value":"from hook"}}`
	if code := postFlowHook(h, "/hooks/cowork/flows/w/first", "wrong"+secret, body); code != 401 {
		t.Fatalf("wrong signature = %d", code)
	}
	if code := postFlowHook(h, "/hooks/cowork/flows/w/first/extra", secret, body); code != 401 {
		t.Fatalf("nested path = %d", code)
	}
	if code := postFlowHook(h, "/hooks/cowork/flows/w/first", secret, body); code != 202 {
		t.Fatalf("signed webhook = %d", code)
	}
	routeAll(t, q)
	if _, err := q.ConsumeOne(t.Context()); err != nil {
		t.Fatal(err)
	}
	receipt, err := q.Receipt(t.Context(), "w", "webhook:w/first", "hook-1")
	if err != nil || len(receipt.Routes) != 1 || receipt.Routes[0].Status != "admitted" {
		t.Fatalf("receipt = %#v, %v", receipt, err)
	}
	run, err := q.Store.GetRun(t.Context(), "w", receipt.Routes[0].RunID)
	if err != nil || run.Trigger.Kind != "event" || run.Inputs["value"] != "from hook" || run.Revision != 2 || run.CreatedBy != "member" {
		t.Fatalf("run = %#v, %v", run, err)
	}
}

func TestPostgresFlowWebhookIsScopedToTheWorkspace(t *testing.T) {
	q, h := flowTriggerFixture(t)
	publishTrigger(t, q, "w", "first", automation.TriggerWebhook)
	publishTrigger(t, q, "w2", "first", automation.TriggerWebhook)
	secret, other := flowSecret(t, q, "w", "first"), flowSecret(t, q, "w2", "first")
	if secret == other {
		t.Fatal("two workspaces share one webhook secret")
	}
	body := `{"id":"hook-1","occurredAt":"2026-10-07T09:00:00Z","data":{"value":"a"}}`
	if code := postFlowHook(h, "/hooks/cowork/flows/w2/first", secret, body); code != 401 {
		t.Fatalf("foreign secret = %d", code)
	}
	if code := postFlowHook(h, "/hooks/cowork/flows/w2/first", other, body); code != 202 {
		t.Fatalf("own secret = %d", code)
	}
	if _, err := q.Receipt(t.Context(), "w", "webhook:w2/first", "hook-1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("event leaked into another workspace: %v", err)
	}
	if _, err := q.Receipt(t.Context(), "w2", "webhook:w2/first", "hook-1"); err != nil {
		t.Fatal(err)
	}
}

func TestPostgresFlowTriggerFollowsRepublication(t *testing.T) {
	q, h := flowTriggerFixture(t)
	revision := publishTrigger(t, q, "w", "first", automation.TriggerWebhook)
	generation, err := storedSubscriptionGeneration(t, q, "w", "flow-first")
	if err != nil || generation != 1 {
		t.Fatalf("generation = %d, %v", generation, err)
	}
	again, err := q.Service.Publish(t.Context(), flowAdmin(), "w", "first", revision.Definition.Revision)
	if err != nil || again.Digest != revision.Digest {
		t.Fatalf("republish = %#v, %v", again, err)
	}
	if generation, err = storedSubscriptionGeneration(t, q, "w", "flow-first"); err != nil || generation != 1 {
		t.Fatalf("republish changed the generation to %d, %v", generation, err)
	}
	secret := flowSecret(t, q, "w", "first")
	publishTrigger(t, q, "w", "first", automation.TriggerManual)
	if view, err := q.Service.FlowTrigger(t.Context(), flowAdmin(), "w", "first"); err != nil || !reflect.DeepEqual(view, FlowTriggerView{Kind: automation.TriggerManual}) {
		t.Fatalf("manual view = %#v, %v", view, err)
	}
	subscriptions, err := q.Subscriptions(t.Context(), "w")
	if err != nil || len(subscriptions) != 1 || subscriptions[0].Enabled || subscriptions[0].Generation != 2 {
		t.Fatalf("subscriptions = %#v, %v", subscriptions, err)
	}
	if code := postFlowHook(h, "/hooks/cowork/flows/w/first", secret, `{"id":"late","occurredAt":"2026-10-07T09:00:00Z","data":{"value":"a"}}`); code != 401 {
		t.Fatalf("disabled webhook = %d", code)
	}
}

func TestPostgresWebhookPublicationNeedsARootSecret(t *testing.T) {
	q, _ := flowTriggerFixture(t)
	q.Service.Webhooks = FlowWebhooks{}
	def := definition()
	def.ID, def.Trigger = "first", &automation.Trigger{Kind: automation.TriggerWebhook}
	if _, err := q.Service.Save(t.Context(), flowAdmin(), def, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := q.Service.Publish(t.Context(), flowAdmin(), "w", "first", 2); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("publish without a root secret = %v", err)
	}
}

// storedSubscriptionGeneration 读取触发器行当前的代次；没有行时返回 0。
func storedSubscriptionGeneration(t *testing.T, q *EventQueue, workspaceID, id string) (uint64, error) {
	t.Helper()
	var generation uint64
	err := q.Store.Pool.QueryRow(t.Context(), `SELECT generation FROM cowork_event_subscriptions WHERE workspace_id=$1 AND id=$2`, workspaceID, id).Scan(&generation)
	return generation, err
}
