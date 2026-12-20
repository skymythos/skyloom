package managed

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/managedrole"
)

type cancellationProbe struct {
	starts, cancels int
	result          managedrole.Execution
	probeErr        error
}

func runMemberFixture(t *testing.T, engine *MemberExecutionEngine, request managedrole.StartRequest, workspace, id string) managedrole.Execution {
	t.Helper()
	if err := engine.write(memberExecutionRecord{RequestDigest: memberRequestDigest(request), WorkspaceID: request.WorkspaceID, ConversationID: request.ConversationID, SessionID: request.SessionID, Result: managedrole.Execution{ExecutionID: id, State: managedrole.StateWorking}}); err != nil {
		t.Fatal(err)
	}
	return engine.run(t.Context(), request, workspace, id)
}

func (e *cancellationProbe) Start(_ context.Context, r managedrole.StartRequest, _ string) (managedrole.Execution, error) {
	e.starts++
	return managedrole.Execution{ExecutionID: managedrole.ExecutionID(r.InvocationID), State: managedrole.StateWorking}, nil
}
func (e *cancellationProbe) Get(context.Context, managedrole.GetRequest) (managedrole.Execution, error) {
	return e.result, e.probeErr
}
func (e *cancellationProbe) Cancel(context.Context, managedrole.GetRequest) error {
	e.cancels++
	return nil
}

func managedHTTP(t *testing.T, handler http.Handler, method, path string, value any) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(method, path, bytes.NewReader(raw))
	r.Header.Set("X-Forwarded-User", "user-1")
	r.Header.Set("X-Fusion-Runtime-Generation", "7")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	return w
}

func TestManagedHTTPRejectsLocalCLIWithoutStartingEngine(t *testing.T) {
	request := managedEngineTestRequest()
	request.Model = managedrole.Model{}
	request.RuntimeID = "codex"
	request.ActionMode = "automatic"
	request.LocalCLI = &executionmanifest.LocalCLISelection{MachineID: "machine", ProfileID: "profile", ProfileRevision: "frozen", RuntimeID: "codex"}
	if err := request.Validate(); err != nil {
		t.Fatal(err)
	}
	engine := &cancellationProbe{}
	handler := NewManagedExecutionHandler(t.TempDir(), "user-1", engine)
	response := managedHTTP(t, handler, http.MethodPost, managedrole.StartPath, request)
	if response.Code != http.StatusConflict || engine.starts != 0 {
		t.Fatalf("source mismatch: status=%d starts=%d", response.Code, engine.starts)
	}
}

func TestManagedCancellationAbsentPersistsFenceAcrossHandlers(t *testing.T) {
	root := t.TempDir()
	engine := &cancellationProbe{probeErr: os.ErrNotExist}
	request := managedEngineTestRequest()
	query := managedrole.GetRequest{WorkspaceID: request.WorkspaceID, ConversationID: request.ConversationID, ExecutionID: managedrole.ExecutionID(request.InvocationID)}
	h := NewManagedExecutionHandler(root, "user-1", engine)
	w := managedHTTP(t, h, http.MethodPost, managedrole.CancelPath, query)
	var proof managedrole.Execution
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &proof) != nil || !proof.NoFutureAccept || proof.State != managedrole.StateFailed {
		t.Fatalf("absence proof: %d %s", w.Code, w.Body.String())
	}
	// 新 Handler 模拟进程重启；延迟请求和刷新模型凭据均不能穿过取消屏障。
	h = NewManagedExecutionHandler(root, "user-1", engine)
	request.Model.APIKey = "refreshed-secret"
	w = managedHTTP(t, h, http.MethodPost, managedrole.StartPath, request)
	if w.Code != 200 || engine.starts != 0 || engine.cancels != 0 {
		t.Fatalf("late acceptance: %d starts=%d cancels=%d", w.Code, engine.starts, engine.cancels)
	}
	w = managedHTTP(t, h, http.MethodGet, managedrole.GetPath+"?workspaceId="+query.WorkspaceID+"&conversationId="+query.ConversationID+"&executionId="+query.ExecutionID, nil)
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &proof) != nil || !proof.NoFutureAccept {
		t.Fatal("durable proof lost")
	}
	query.WorkspaceID = "foreign"
	if w = managedHTTP(t, h, http.MethodPost, managedrole.CancelPath, query); w.Code != 404 {
		t.Fatal("foreign cancellation accepted")
	}
}

func TestManagedCancellationMissingReceiptProbesActualEngine(t *testing.T) {
	r := managedEngineTestRequest()
	q := managedrole.GetRequest{WorkspaceID: r.WorkspaceID, ConversationID: r.ConversationID, ExecutionID: managedrole.ExecutionID(r.InvocationID)}
	engine := &cancellationProbe{result: managedrole.Execution{ExecutionID: q.ExecutionID, State: managedrole.StateWorking}}
	h := NewManagedExecutionHandler(t.TempDir(), "user-1", engine)
	w := managedHTTP(t, h, http.MethodPost, managedrole.CancelPath, q)
	if w.Code != 202 || engine.cancels != 1 {
		t.Fatalf("accepted before HTTP receipt: %d cancel=%d", w.Code, engine.cancels)
	}
	w = managedHTTP(t, h, http.MethodPost, managedrole.StartPath, r)
	if w.Code != 200 || engine.starts != 0 {
		t.Fatal("cancelled execution resumed")
	}
	engine.probeErr = errors.New("runtime unavailable")
	h = NewManagedExecutionHandler(t.TempDir(), "user-1", engine)
	if w = managedHTTP(t, h, http.MethodPost, managedrole.CancelPath, q); w.Code != 503 {
		t.Fatal("unknown runtime absence treated as proof")
	}
}
