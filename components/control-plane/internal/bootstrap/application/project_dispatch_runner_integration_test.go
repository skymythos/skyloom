package application

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"sync"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/taskruntime"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// dispatchWireAdmission 只记录正式准入合同，不替换传输、存储或执行结果。
// Runner 使用已有 projectThreadFixtureExecutor，测试证明真实跨层协议而非真实模型推理。
type dispatchWireAdmission struct {
	mu   sync.Mutex
	keys map[string]bool
}

func (a *dispatchWireAdmission) AdmitThreadWork(ctx context.Context, q workspaceagent.AcceptRequest, source, key string) (context.Context, workspaceagent.ThreadWorkReceipt, error) {
	if source == "" || q.Conversation.ThreadID != q.Conversation.ID || q.Conversation.ParentConversationID == "" {
		return ctx, workspaceagent.ThreadWorkReceipt{}, workspaceagent.ErrForbidden
	}
	a.mu.Lock()
	a.keys[key] = true
	a.mu.Unlock()
	return ctx, workspaceagent.ThreadWorkReceipt{ID: key, Revision: 1}, nil
}
func (a *dispatchWireAdmission) RecordThreadWorkAcceptance(_ context.Context, _ workspaceagent.ThreadWorkReceipt, _ workspaceagent.Acceptance, err error) error {
	return err
}

type dispatchRunnerWire struct {
	t         *testing.T
	runner    *projectThreadRunnerFixture
	server    *httptest.Server
	admission *dispatchWireAdmission
	project   api.Project
	parent    workspaceagent.Conversation
}

func newDispatchRunnerWire(t *testing.T) *dispatchRunnerWire {
	t.Helper()
	f := newProjectThreadRunnerFixture(t)
	seedReclamationIdentity(t, f)
	w := &dispatchRunnerWire{t: t, runner: f, admission: &dispatchWireAdmission{keys: map[string]bool{}}}
	w.configure(f.app)
	w.serve()
	t.Cleanup(func() { w.server.Close() })
	w.call(http.MethodPost, "projects/create", map[string]any{"workspaceId": "workspace", "name": "可靠派发真实协议", "kind": "project"}, 200, &w.project)
	var parent workspaceagent.ConversationDetail
	w.call(http.MethodPost, "conversation-prepare", map[string]any{"workspaceId": "workspace", "projectId": w.project.ID}, 200, &parent)
	w.parent = parent.Conversation
	w.call(http.MethodPost, "project-main-bind", map[string]any{"workspaceId": "workspace", "projectId": w.project.ID, "conversationId": w.parent.ID}, 200, nil)
	w.call(http.MethodPost, "send", map[string]any{"workspaceId": "workspace", "conversationId": w.parent.ID, "text": "调查独立问题并提供可检查结论"}, 202, nil)
	w.waitParentCompleted()
	return w
}
func (w *dispatchRunnerWire) configure(app *workspaceagent.Application) {
	w.t.Helper()
	modes, err := workspaceagent.NewActionModeService(w.runner.local)
	if err != nil {
		w.t.Fatal(err)
	}
	for _, err := range []error{app.SetAgentSessionResolver(workspaceagent.BuiltinAgentSessionResolver{}), app.SetActionModeService(modes), app.SetProjectDispatch(w.runner.local.PostgresRepository, w.runner.identities), w.runner.local.SetThreadWorkAdmission(w.admission)} {
		if err != nil {
			w.t.Fatal(err)
		}
	}
	w.runner.app = app
	w.runner.handler = taskruntime.New(taskruntime.Services{Chat: app})
}
func (w *dispatchRunnerWire) serve() {
	handler := w.runner.handler
	w.server = httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, r *http.Request) {
		handler.ServeHTTP(writer, r.WithContext(iam.WithPrincipal(r.Context(), w.runner.owner)))
	}))
}
func (w *dispatchRunnerWire) call(method, path string, value any, status int, out any) {
	w.t.Helper()
	var body io.Reader
	if value != nil {
		data, err := json.Marshal(value)
		if err != nil {
			w.t.Fatal(err)
		}
		body = bytes.NewReader(data)
	}
	request, err := http.NewRequestWithContext(w.t.Context(), method, w.server.URL+"/api/v1/chat/"+path, body)
	if err != nil {
		w.t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	if method == http.MethodPost {
		request.Header.Set("Idempotency-Key", "wire-"+strconv.FormatInt(time.Now().UnixNano(), 10))
	}
	response, err := w.server.Client().Do(request)
	if err != nil {
		w.t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	data, err := io.ReadAll(response.Body)
	if err != nil {
		w.t.Fatal(err)
	}
	if response.StatusCode != status {
		w.t.Fatalf("%s %s got=%d want=%d body=%s", method, path, response.StatusCode, status, data)
	}
	if out != nil {
		var envelope struct{ Data json.RawMessage }
		if err = json.Unmarshal(data, &envelope); err != nil {
			w.t.Fatal(err)
		}
		if err = json.Unmarshal(envelope.Data, out); err != nil {
			w.t.Fatalf("decode %s: %v: %s", path, err, data)
		}
	}
}
func (w *dispatchRunnerWire) waitParentCompleted() {
	w.t.Helper()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for {
		var detail workspaceagent.ConversationDetail
		w.call(http.MethodGet, "conversation-get?workspaceId=workspace&conversationId="+w.parent.ID, nil, 200, &detail)
		if len(detail.Turns) == 1 && detail.Turns[0].Status == workspaceagent.TurnSucceeded {
			return
		}
		select {
		case <-deadline.C:
			w.t.Fatal("controlled parent execution did not complete")
		case <-ticker.C:
		}
	}
}
func (w *dispatchRunnerWire) request(work string) workspaceagent.ProjectThreadDispatchRequest {
	return workspaceagent.ProjectThreadDispatchRequest{WorkspaceID: "workspace", ProjectID: w.project.ID, ParentConversationID: w.parent.ID, WorkItemID: work, OperationRevision: 1, Objective: "调查独立问题", Context: "只读研究，不产生代码或发布副作用", AcceptanceCriteria: []string{"提供可检查的最终研究结论"}, Repositories: []string{}, RuntimeID: "pi"}
}
func (w *dispatchRunnerWire) operation(q workspaceagent.ProjectThreadDispatchRequest) workspaceagent.ProjectThreadDispatchOperation {
	w.t.Helper()
	var op workspaceagent.ProjectThreadDispatchOperation
	revision := q.OperationRevision
	if revision == 0 {
		revision = 1
	}
	path := "project-thread-dispatch-get?workspaceId=workspace&projectId=" + url.QueryEscape(q.ProjectID) + "&parentConversationId=" + url.QueryEscape(q.ParentConversationID) + "&workItemId=" + url.QueryEscape(q.WorkItemID) + "&operationRevision=" + strconv.FormatUint(revision, 10)
	w.call(http.MethodGet, path, nil, 200, &op)
	return op
}
func (w *dispatchRunnerWire) drive(q workspaceagent.ProjectThreadDispatchRequest) workspaceagent.ProjectThreadDispatchOperation {
	w.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if err := w.runner.app.ReconcileProjectDispatches(w.t.Context()); err != nil && !errors.Is(err, workspaceagent.ErrNotFound) {
			w.t.Fatal(err)
		}
		op := w.operation(q)
		if op.Phase == "settled" {
			return op
		}
		if op.Phase == "blocked" {
			w.t.Fatalf("dispatch blocked: %+v", op)
		}
		timer := time.NewTimer(20 * time.Millisecond)
		<-timer.C
	}
	w.t.Fatalf("dispatch failed to settle: %+v", w.operation(q))
	return workspaceagent.ProjectThreadDispatchOperation{}
}
func (w *dispatchRunnerWire) assertDeliveryAndReview(op workspaceagent.ProjectThreadDispatchOperation) {
	w.t.Helper()
	var delivery api.DeliveryRevision
	w.call(http.MethodGet, "project-thread-delivery?workspaceId=workspace&projectId="+url.QueryEscape(op.ProjectID)+"&conversationId="+url.QueryEscape(op.ThreadID), nil, 200, &delivery)
	if delivery.ExecutionStatus != "succeeded" || delivery.OutputDigest == "" || delivery.WorkItemID != op.WorkItemID || delivery.ExecutionGeneration != op.ExecutionGeneration {
		w.t.Fatalf("unbound delivery=%+v op=%+v", delivery, op)
	}
	thread := w.runner.thread(op.ProjectID, op.ThreadID)
	review := map[string]any{"workspaceId": "workspace", "projectId": op.ProjectID, "conversationId": op.ThreadID, "status": "accepted", "note": "人工核对受控executor的真实持久输出，未运行外部测试", "expectedRevision": thread.Revision, "deliveryId": delivery.ID, "deliveryDigest": "wrong", "requirementsRevision": delivery.RequirementsRevision, "executionGeneration": delivery.ExecutionGeneration}
	w.call(http.MethodPost, "project-thread-review", review, 409, nil)
	review["deliveryDigest"] = delivery.Digest
	w.call(http.MethodPost, "project-thread-review", review, 200, &thread)
	if thread.Overview == nil || thread.Overview.BoardColumn != "done" {
		w.t.Fatalf("valid review not applied=%+v", thread)
	}
	for _, verification := range delivery.Verification {
		if verification.Name == "tests" && verification.Status != "not_run" {
			w.t.Fatalf("fixture invented test evidence=%+v", delivery)
		}
	}
}
func (w *dispatchRunnerWire) restart() {
	w.t.Helper()
	w.server.Close()
	w.runner.stop()
	w.runner.start()
	turns, err := workspaceagent.New(w.runner.local)
	if err != nil {
		w.t.Fatal(err)
	}
	contexts, err := workspaceagent.NewContextAssembler(dualEndPersonalMemory{})
	if err != nil {
		w.t.Fatal(err)
	}
	app, err := workspaceagent.NewApplication(turns, contexts, dualEndApplicationModels{})
	if err != nil {
		w.t.Fatal(err)
	}
	hub, err := conversationworkspace.New(conversationworkspace.Config{AgentSessionModels: dualEndModels{}, ResolveRuntime: func(context.Context, iam.Principal) (conversationworkspace.RuntimeAccess, error) {
		return conversationworkspace.RuntimeAccess{RuntimeEndpoint: conversationworkspace.RuntimeEndpoint{BaseURL: "http://" + w.runner.address.Load().(string), Generation: 7}}, nil
	}})
	if err != nil {
		w.t.Fatal(err)
	}
	if err = app.SetConversationWorkspace(hub); err != nil {
		w.t.Fatal(err)
	}
	w.configure(app)
	w.serve()
}

// TestProjectDispatchRealHTTPPostgresRunnerWire 使用受控executor，覆盖HTTP、PG、gRPC、SQLite真实边界。
func TestProjectDispatchRealHTTPPostgresRunnerWire(t *testing.T) {
	w := newDispatchRunnerWire(t)
	q := w.request("research-one")
	var pending workspaceagent.ProjectThreadDispatchOperation
	w.call(http.MethodPost, "project-thread-dispatch", q, 200, &pending)
	if pending.Phase != "pending_capacity" {
		t.Fatalf("pending=%+v", pending)
	}
	settled := w.drive(q)
	w.assertDeliveryAndReview(settled)
	w.restart()
	var replay workspaceagent.ProjectThreadDispatchOperation
	w.call(http.MethodPost, "project-thread-dispatch", q, 200, &replay)
	if replay.ID != settled.ID || replay.ThreadID != settled.ThreadID || replay.TurnID != settled.TurnID || replay.Phase != "settled" {
		t.Fatalf("restart changed business identity=%+v old=%+v", replay, settled)
	}
	var threads []api.Thread
	w.call(http.MethodGet, "project-threads?workspaceId=workspace&projectId="+w.project.ID, nil, 200, &threads)
	var detail workspaceagent.ConversationDetail
	w.call(http.MethodGet, "conversation-get?workspaceId=workspace&conversationId="+settled.ThreadID, nil, 200, &detail)
	if len(threads) != 1 || len(detail.Turns) != 1 {
		t.Fatalf("duplicate execution threads=%d turns=%d", len(threads), len(detail.Turns))
	}
	w.assertConfirmEach()
}
func (w *dispatchRunnerWire) assertConfirmEach() {
	w.t.Helper()
	w.call(http.MethodPost, "action-mode-update", map[string]any{"workspaceId": "workspace", "conversationId": w.parent.ID, "scope": "conversation", "mode": "confirm_each", "expectedRevision": w.parent.ActionModeRevision}, 200, nil)
	q := w.request("research-approved")
	var proposed workspaceagent.ProjectThreadDispatchOperation
	w.call(http.MethodPost, "project-thread-dispatch", q, 200, &proposed)
	if proposed.Phase != "awaiting_approval" {
		w.t.Fatalf("proposal=%+v", proposed)
	}
	if err := w.runner.app.ReconcileProjectDispatches(w.t.Context()); !errors.Is(err, workspaceagent.ErrNotFound) {
		w.t.Fatalf("unapproved admitted: %v", err)
	}
	var threads []api.Thread
	w.call(http.MethodGet, "project-threads?workspaceId=workspace&projectId="+w.project.ID, nil, 200, &threads)
	if len(threads) != 1 {
		w.t.Fatal("approval created execution workspace")
	}
	decision := workspaceagent.ProjectThreadDispatchDecision{WorkspaceID: "workspace", ProjectID: q.ProjectID, ParentConversationID: q.ParentConversationID, WorkItemID: q.WorkItemID, OperationRevision: 1, ExpectedRevision: proposed.Revision, RequestSHA256: proposed.RequestSHA256, Decision: "approve"}
	w.call(http.MethodPost, "project-thread-dispatch-decision", decision, 200, nil)
	settled := w.drive(q)
	if settled.TurnID == "" || settled.ThreadID == threads[0].ID {
		w.t.Fatalf("approved dispatch missing distinct execution=%+v", settled)
	}
	w.admission.mu.Lock()
	defer w.admission.mu.Unlock()
	if len(w.admission.keys) != 2 {
		w.t.Fatalf("admission count=%d", len(w.admission.keys))
	}
}
