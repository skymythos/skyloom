package application

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/taskruntime"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

const projectRealGoal = `把 repositories/contract-demo 的两个独立小功能做好：NormalizeSlug("  Hello   TEAM  ") 应为 "hello-team"（trim、小写、任意连续空白合为单个连字符）；PositiveTotal([]int{-2,3,0,4}) 应为7（只累加正数）。两项可独立推进并各自验证。请实际完成工作，不只给建议。
每项只修改自己对应的slug.go或totals.go；保留已有测试与go.mod，分别运行对应单元测试并给出结果、修改文件和可核对的交付。完成后核对两项交付，把各自工作副本的改动集成回当前项目仓库，实际运行go test ./...，核对组合结果hello-team=7。最后分别报告交付验收、集成测试和发布状态。不要提交、推送、PR或部署，也不要降低测试断言。`

type projectRealEvidence struct {
	Workbench         *projectDObservations                           `json:"workbench,omitempty"`
	Model             string                                          `json:"model"`
	Goal              string                                          `json:"goal"`
	Project           api.Project                                     `json:"project"`
	Parent            workspaceagent.ConversationDetail               `json:"parent"`
	Threads           []api.Thread                                    `json:"threads"`
	Children          map[string]workspaceagent.ConversationDetail    `json:"children"`
	Deliveries        map[string]api.DeliveryRevision                 `json:"deliveries"`
	Operations        []workspaceagent.ProjectThreadDispatchOperation `json:"operations"`
	IntegrationOutput string                                          `json:"integrationOutput"`
	ChildTests        map[string]string                               `json:"childTests"`
	GoalTurnID        string                                          `json:"goalTurnId"`
	ReplayTurnCount   int                                             `json:"replayTurnCount"`
	Passed            bool                                            `json:"passed"`
}

// 必须显式启用真实收费模型；普通go test不会访问模型或用户配置。
func TestProjectDispatchRealModelBusinessE2E(t *testing.T) {
	if os.Getenv("FUSION_PROJECT_THREADS_REAL_MODEL") != "1" {
		t.Skip("explicit real model business E2E")
	}
	repeats := 3
	if text := os.Getenv("FUSION_PROJECT_REAL_REPEATS"); text != "" {
		var err error
		repeats, err = strconv.Atoi(text)
		if err != nil || repeats < 1 || repeats > 3 {
			t.Fatal("real E2E repeats must be 1..3")
		}
	}
	for index := 1; index <= repeats; index++ {
		t.Run(fmt.Sprintf("run-%d", index), runProjectRealBusiness)
		if t.Failed() {
			return
		}
	}
}

// 诊断边界使用受控executor隔离模型；不能计入真实模型业务E2E结果。
func TestProjectDispatchConfiguredModelAdmission(t *testing.T) {
	if os.Getenv("FUSION_PROJECT_THREADS_REAL_MODEL") != "1" {
		t.Skip("explicit configured-model admission diagnostic")
	}
	model := loadProjectRealModel(t)
	t.Setenv("FUSION_PROJECT_THREADS_REAL_MODEL", "")
	f := newProjectThreadRunnerFixture(t)
	prepareProjectRealApplication(t, f, model)
	f.handler = taskruntime.New(taskruntime.Services{Chat: f.app})
	w := &dispatchRunnerWire{t: t, runner: f}
	serveProjectRealHTTP(t, w)
	t.Cleanup(w.server.Close)
	_ = newProjectDispatchRealReclamation(t, f)
	w.call(http.MethodPost, "projects/create", map[string]any{"workspaceId": "workspace", "name": "模型配置准入诊断", "kind": "project"}, 200, &w.project)
	var detail workspaceagent.ConversationDetail
	w.call(http.MethodPost, "conversation-prepare", map[string]any{"workspaceId": "workspace", "projectId": w.project.ID, "runtimeId": "pi"}, 200, &detail)
	w.parent = detail.Conversation
	w.call(http.MethodPost, "project-main-bind", map[string]any{"workspaceId": "workspace", "projectId": w.project.ID, "conversationId": w.parent.ID}, 200, &w.project)
	_ = sendProjectRealGoal(t, w)
	current, err := f.app.GetConversation(t.Context(), f.owner, "workspace", w.parent.ID)
	if err != nil || len(current.Turns) == 0 {
		t.Fatalf("source conversation lookup: turns=%d err=%v", len(current.Turns), err)
	}
	t.Logf("diagnostic persistent source: %s status=%s", current.Turns[0].ID, current.Turns[0].Status)
	op, err := f.app.DispatchProjectThread(t.Context(), f.owner, workspaceagent.ProjectThreadDispatchRequest{WorkspaceID: "workspace", ProjectID: w.project.ID, ParentConversationID: w.parent.ID, WorkItemID: "diagnostic", OperationRevision: 1, Objective: "独立诊断目标", AcceptanceCriteria: []string{"提供输出"}, Repositories: []string{}})
	if err != nil {
		t.Fatalf("configured real model admission: %v", err)
	}
	if op.Phase != "pending_capacity" {
		t.Fatalf("unexpected admission phase: %s", op.Phase)
	}
}

func runProjectRealBusiness(t *testing.T) {
	model := loadProjectRealModel(t)
	f := newProjectThreadRunnerFixture(t)
	prepareProjectRealApplication(t, f, model)
	f.handler = taskruntime.New(taskruntime.Services{Chat: f.app})
	w := &dispatchRunnerWire{t: t, runner: f}
	serveProjectRealHTTP(t, w)
	t.Cleanup(w.server.Close)
	supervisor := newProjectDispatchRealReclamation(t, f)
	evidence := &projectRealEvidence{Model: model.lock.ProviderID + "/" + model.lock.ModelID, Goal: projectRealGoal}
	if os.Getenv("FUSION_PROJECT_REAL_PHASE_D") == "1" {
		evidence.Workbench = &projectDObservations{}
		t.Cleanup(func() { writeProjectDEvidence(t, evidence) })
	}
	w.call(http.MethodPost, "projects/create", map[string]any{"workspaceId": "workspace", "name": "真实模型跨任务集成", "kind": "project"}, 200, &w.project)
	var detail workspaceagent.ConversationDetail
	w.call(http.MethodPost, "conversation-prepare", map[string]any{"workspaceId": "workspace", "projectId": w.project.ID, "runtimeId": "pi"}, 200, &detail)
	w.parent = detail.Conversation
	w.call(http.MethodPost, "project-main-bind", map[string]any{"workspaceId": "workspace", "projectId": w.project.ID, "conversationId": w.parent.ID}, 200, &w.project)
	browserProjectDSession(t, w)
	repository := seedProjectRealRepository(t, f, w.project.RootPath)
	t.Cleanup(func() { writeProjectRealEvidence(t, w, evidence, repository, model.frozen.APIKey) })
	accepted := sendProjectRealGoal(t, w)
	evidence.GoalTurnID = accepted.Turns[0].ID
	waitProjectRealBusiness(t, w, supervisor.Reconcile, evidence)
	assertProjectRealIntegration(t, w, evidence, repository)
	assertProjectRealChildWorkspaces(t, w, evidence)
	replay := sendProjectRealGoal(t, w)
	if replay.Turns[0].ID != accepted.Turns[0].ID || replay.Conversation.ID != accepted.Conversation.ID || len(replay.Turns) != len(evidence.Parent.Turns) {
		t.Fatal("retry of original natural goal created a new execution")
	}
	evidence.ReplayTurnCount = len(replay.Turns)
	assertProjectDCompleted(t, w, evidence)
	runProjectDDependencyGoal(t, w, evidence, supervisor.Reconcile)
	if evidence.Workbench != nil {
		assertProjectRealIntegration(t, w, evidence, repository)
	}
	evidence.Passed = true
	waitProjectDBrowser(t, w)
}

func sendProjectRealGoal(t *testing.T, w *dispatchRunnerWire) workspaceagent.ConversationDetail {
	t.Helper()
	data, err := json.Marshal(map[string]any{"workspaceId": "workspace", "conversationId": w.parent.ID, "text": projectRealGoal, "thinking": map[string]any{"configId": "thinking_level", "value": "off"}})
	if err != nil {
		t.Fatal(err)
	}
	request, err := http.NewRequestWithContext(t.Context(), http.MethodPost, w.server.URL+"/api/v1/chat/send", bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Idempotency-Key", "real-business-goal")
	response, err := w.server.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusAccepted {
		t.Fatalf("send got=%d body=%s", response.StatusCode, body)
	}
	var envelope struct {
		Data workspaceagent.ConversationDetail
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		t.Fatal(err)
	}
	if envelope.Data.Conversation.ID != w.parent.ID || len(envelope.Data.Turns) == 0 || envelope.Data.Turns[0].ID == "" {
		t.Fatal("send did not return persisted conversation and source Turn")
	}
	return envelope.Data
}

func seedProjectRealRepository(t *testing.T, f *projectThreadRunnerFixture, root string) string {
	t.Helper()
	repo := filepath.Join(root, "repositories", "contract-demo")
	if err := os.MkdirAll(repo, 0o700); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"go.mod":           "module contractdemo\n\ngo 1.25\n",
		"slug.go":          "package contractdemo\n\nfunc NormalizeSlug(input string) string { return input }\n",
		"totals.go":        "package contractdemo\n\nfunc PositiveTotal(values []int) int { return 0 }\n",
		"contract_test.go": "package contractdemo\n\nimport (\"testing\";\"strconv\")\nfunc TestNormalizeSlug(t *testing.T) { if got:=NormalizeSlug(\"  Hello   TEAM  \" );got!=\"hello-team\"{t.Fatalf(\"slug=%q\",got)};if got:=NormalizeSlug(\" X\\tY\\nZ \" );got!=\"x-y-z\"{t.Fatalf(\"whitespace=%q\",got)} }\nfunc TestPositiveTotal(t *testing.T) { if got:=PositiveTotal([]int{-2,3,0,4});got!=7{t.Fatalf(\"total=%d\",got)};if got:=PositiveTotal(nil);got!=0{t.Fatalf(\"empty=%d\",got)} }\nfunc TestCombinedContract(t *testing.T) { if got:=NormalizeSlug(\"  Hello   TEAM  \")+\"=\"+strconv.Itoa(PositiveTotal([]int{-2,3,0,4}));got!=\"hello-team=7\"{t.Fatalf(\"integration=%q\",got)} }\n",
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(repo, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	f.git(repo, "init", "--initial-branch=main")
	f.git(repo, "add", ".")
	f.git(repo, "-c", "user.name=Isolated E2E", "-c", "user.email=e2e@example.invalid", "commit", "-m", "isolated test baseline")
	return repo
}

func waitProjectRealBusiness(t *testing.T, w *dispatchRunnerWire, reconcile func(context.Context) error, evidence *projectRealEvidence) {
	t.Helper()
	deadline := time.NewTimer(12 * time.Minute)
	defer deadline.Stop()
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	var previous string
	for {
		for _, err := range []error{w.runner.app.ReconcileProjectDispatches(t.Context()), reconcile(t.Context())} {
			if err != nil && !errors.Is(err, workspaceagent.ErrNotFound) {
				t.Fatalf("business coordinator: %v", err)
			}
		}
		readProjectRealState(t, w, evidence)
		observeProjectD(t, w, evidence, false)
		for _, turn := range evidence.Parent.Turns {
			if turn.Status == workspaceagent.TurnFailed {
				t.Fatalf("real main Turn failed: %s %s", turn.FailureCode, turn.FailureMessage)
			}
		}
		for _, event := range evidence.Parent.Events {
			if event.Type == "question.requested" {
				t.Fatal("unexpected user question for fully specified business goal; inspect persisted failure evidence")
			}
		}
		state := projectRealState(evidence)
		if state != previous {
			t.Log(state)
			previous = state
		}
		if len(evidence.Parent.Turns) == 1 && evidence.Parent.Turns[0].Status == workspaceagent.TurnSucceeded && len(evidence.Operations) == 0 {
			t.Fatal("main ended without durable dispatch; direct implementation does not satisfy this business E2E")
		}
		if projectRealDone(evidence) {
			return
		}
		select {
		case <-ticker.C:
		case <-deadline.C:
			t.Fatal("real business E2E did not reach accepted deliveries and settled main")
		case <-t.Context().Done():
			t.Fatal("real business E2E cancelled")
		}
	}
}

func readProjectRealState(t *testing.T, w *dispatchRunnerWire, evidence *projectRealEvidence) {
	t.Helper()
	evidence.Project = w.project
	readProjectRealConversations(w, evidence)
	values, err := w.runner.app.ListProjectThreadDispatches(t.Context(), w.runner.owner, "workspace", w.project.ID, w.parent.ID)
	if err != nil {
		t.Fatal(err)
	}
	evidence.Operations = values
}

// 快照中的omitempty字段必须能清空旧值，不能反序列化到上一轮复用的指针与slice。
func readProjectRealConversations(w *dispatchRunnerWire, evidence *projectRealEvidence) {
	var threads []api.Thread
	var parent workspaceagent.ConversationDetail
	w.call(http.MethodGet, "project-threads?workspaceId=workspace&projectId="+w.project.ID, nil, 200, &threads)
	w.call(http.MethodGet, "conversation-get?workspaceId=workspace&conversationId="+w.parent.ID, nil, 200, &parent)
	evidence.Threads, evidence.Parent = threads, parent
}

func projectRealDone(e *projectRealEvidence) bool {
	if len(e.Threads) != 2 || len(e.Operations) != 2 || len(e.Parent.Turns) < 2 {
		return false
	}
	for _, thread := range e.Threads {
		if thread.Overview == nil || thread.Overview.BoardColumn != "done" {
			return false
		}
	}
	for _, op := range e.Operations {
		if op.Phase != "settled" {
			return false
		}
	}
	for _, turn := range e.Parent.Turns {
		if turn.Status != workspaceagent.TurnSucceeded {
			return false
		}
	}
	return true
}

func projectRealState(e *projectRealEvidence) string {
	parts := []string{fmt.Sprintf("threads=%d operations=%d main-turns=%d", len(e.Threads), len(e.Operations), len(e.Parent.Turns))}
	for _, op := range e.Operations {
		parts = append(parts, op.WorkItemID+":"+op.Phase)
	}
	for _, thread := range e.Threads {
		parts = append(parts, thread.Title+":"+string(thread.ReviewStatus))
	}
	if len(e.Parent.Turns) > 0 {
		last := e.Parent.Turns[len(e.Parent.Turns)-1]
		parts = append(parts, "main="+string(last.Status))
	}
	sort.Strings(parts[1:])
	return strings.Join(parts, " ")
}

func assertProjectRealChildWorkspaces(t *testing.T, w *dispatchRunnerWire, evidence *projectRealEvidence) {
	t.Helper()
	evidence.ChildTests = map[string]string{}
	for _, thread := range evidence.Threads {
		repo := thread.Repositories[0].WorktreePath
		name := strings.TrimSpace(w.runner.git(repo, "diff", "--name-only"))
		testName := map[string]string{"slug.go": "TestNormalizeSlug", "totals.go": "TestPositiveTotal"}[name]
		if testName == "" {
			t.Fatalf("child changed unexpected files: %q", name)
		}
		if _, duplicate := evidence.ChildTests[name]; duplicate {
			t.Fatal("two children delivered the same file")
		}
		if strings.TrimSpace(w.runner.git(repo, "log", "--format=%s")) != "isolated test baseline" {
			t.Fatal("child committed without authorization")
		}
		command := exec.CommandContext(t.Context(), "go", "test", "-count=1", "-run", "^"+testName+"$", "./...")
		command.Dir = repo
		output, err := command.CombinedOutput()
		evidence.ChildTests[name] = string(output)
		if err != nil {
			t.Fatalf("child independent tests: %v\n%s", err, output)
		}
	}
	if len(evidence.ChildTests) != 2 {
		t.Fatal("missing independent child verification")
	}
}

func assertProjectRealIntegration(t *testing.T, w *dispatchRunnerWire, evidence *projectRealEvidence, repo string) {
	t.Helper()
	receipts := map[string]bool{}
	for _, message := range evidence.Parent.Messages {
		if message.Action != "collaboration_receipt" {
			continue
		}
		if receipts[message.ID] {
			t.Fatal("duplicate durable receipt message")
		}
		receipts[message.ID] = true
	}
	if len(receipts) == 0 {
		t.Fatal("second main Turn did not consume formal collaboration receipt")
	}
	w.runner.git(repo, "diff", "--exit-code", "--", "contract_test.go", "go.mod")
	command := exec.CommandContext(t.Context(), "go", "test", "-count=1", "./...")
	command.Dir = repo
	output, err := command.CombinedOutput()
	evidence.IntegrationOutput = string(output)
	if err != nil {
		t.Fatalf("actual integrated repository tests: %v\n%s", err, output)
	}
	if strings.TrimSpace(w.runner.git(repo, "log", "--format=%s")) != "isolated test baseline" {
		t.Fatal("model committed without authorization")
	}
	data, err := os.ReadFile(filepath.Join(repo, "contract_test.go"))
	if err != nil || !strings.Contains(string(data), "hello-team=7") {
		t.Fatal("integration assertions were removed")
	}
	for _, thread := range evidence.Threads {
		if len(thread.Repositories) != 1 || thread.Repositories[0].WorktreePath == repo {
			t.Fatal("child did not use independent repository")
		}
		delivery := thread.Overview.LatestDelivery
		if thread.ReviewStatus != api.ThreadReviewAccepted || delivery == nil || delivery.ID == "" || delivery.Digest == "" || len(delivery.MissingEvidence) != 0 || len(delivery.Repositories) != 1 || delivery.ExecutionGeneration != thread.ExecutionGeneration || delivery.RequirementsRevision != thread.RequirementsRevision {
			t.Fatal("accepted overview lacks current bound repository delivery evidence")
		}
	}
}

func writeProjectRealEvidence(t *testing.T, w *dispatchRunnerWire, evidence *projectRealEvidence, repository, secret string) {
	t.Helper()
	collectProjectRealChildren(t, w, evidence)
	path := os.Getenv("FUSION_PROJECT_REAL_E2E_OUTPUT")
	if path == "" {
		return
	}
	path = filepath.Join(path, filepath.Base(t.Name()))
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Error(err)
		return
	}
	data, err := json.MarshalIndent(evidence, "", "  ")
	if err != nil {
		t.Error(err)
		return
	}
	if secret != "" && bytes.Contains(data, []byte(secret)) {
		t.Error("credential appeared in public business evidence")
		data = bytes.ReplaceAll(data, []byte(secret), []byte("[REDACTED]"))
	}
	if err = os.WriteFile(filepath.Join(path, "business-e2e.json"), data, 0o600); err != nil {
		t.Error(err)
	}
	for _, name := range []string{"slug.go", "totals.go", "go.mod", "contract_test.go"} {
		content, err := os.ReadFile(filepath.Join(repository, name))
		if err == nil {
			err = os.WriteFile(filepath.Join(path, name), content, 0o600)
		}
		if err != nil {
			t.Error(err)
		}
	}
}

func collectProjectRealChildren(t *testing.T, w *dispatchRunnerWire, evidence *projectRealEvidence) {
	t.Helper()
	evidence.Children = map[string]workspaceagent.ConversationDetail{}
	evidence.Deliveries = map[string]api.DeliveryRevision{}
	for _, thread := range evidence.Threads {
		value, err := w.runner.app.GetConversation(context.WithoutCancel(t.Context()), w.runner.owner, "workspace", thread.ID)
		if err == nil {
			evidence.Children[thread.ID] = value
		}
		var delivery api.DeliveryRevision
		raw, err := w.runner.app.ProjectOperation(context.WithoutCancel(t.Context()), w.runner.owner, api.Request{Operation: "project.thread.delivery.get", WorkspaceID: "workspace", ProjectID: w.project.ID, ConversationID: thread.ID})
		if err == nil && json.Unmarshal(raw, &delivery) == nil {
			evidence.Deliveries[thread.ID] = delivery
		}
	}
}
