package application

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	flowregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow"
	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	taskpolicy "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/policy"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

type stubDraftCatalog struct {
	knowledgeBases []larkDraftOption
	connectors     []larkDraftGitConnector
	connectorsErr  error
	repositories   map[string][]larkDraftRepository
	repositoryErr  error
	branches       map[string][]string
	flows          []larkDraftFlow
	models         []larkDraftModel
	modelsErr      error
}

func (catalog *stubDraftCatalog) KnowledgeBases(context.Context, iam.Principal) ([]larkDraftOption, error) {
	return catalog.knowledgeBases, nil
}
func (catalog *stubDraftCatalog) GitConnectors(context.Context, iam.Principal) ([]larkDraftGitConnector, error) {
	return catalog.connectors, catalog.connectorsErr
}
func (catalog *stubDraftCatalog) Repositories(_ context.Context, _ iam.Principal, connectorID string) ([]larkDraftRepository, error) {
	return catalog.repositories[connectorID], catalog.repositoryErr
}
func (catalog *stubDraftCatalog) Branches(_ context.Context, _ iam.Principal, _, repository string) ([]string, error) {
	return catalog.branches[repository], nil
}
func (catalog *stubDraftCatalog) Flows(context.Context, iam.Principal, string) ([]larkDraftFlow, error) {
	return catalog.flows, nil
}
func (catalog *stubDraftCatalog) Models(context.Context, iam.Principal, string) ([]larkDraftModel, error) {
	return catalog.models, catalog.modelsErr
}

// recordingTaskCreator 模拟 Manager.Create 的幂等语义：同一幂等键返回同一 TaskID。
type recordingTaskCreator struct {
	requests []taskcontract.CreateRequest
	byKey    map[string]string
	err      error
}

func (creator *recordingTaskCreator) Create(_ context.Context, request taskcontract.CreateRequest) (string, error) {
	creator.requests = append(creator.requests, request)
	if creator.err != nil {
		return "", creator.err
	}
	if creator.byKey == nil {
		creator.byKey = map[string]string{}
	}
	if id, ok := creator.byKey[request.IdempotencyKey]; ok {
		return id, nil
	}
	id := "task-" + strconv.Itoa(len(creator.byKey)+1)
	creator.byKey[request.IdempotencyKey] = id
	return id, nil
}

func newStubDraftCatalog() *stubDraftCatalog {
	return &stubDraftCatalog{
		knowledgeBases: []larkDraftOption{{Value: "kb-1", Label: "Handbook", Aliases: []string{"Handbook"}}},
		connectors:     []larkDraftGitConnector{{ID: "github", Name: "GitHub", Authorized: true}, {ID: "gitlab", Name: "GitLab", Authorized: true}, {ID: "gitea", Name: "Gitea"}},
		repositories: map[string][]larkDraftRepository{
			"github": {{FullName: "org/app", CloneURL: "https://github.com/org/app.git", DefaultBranch: "main"}, {FullName: "org/payment", CloneURL: "https://github.com/org/payment.git", DefaultBranch: "trunk"}},
			"gitlab": {{FullName: "group/service", CloneURL: "https://gitlab.example.com/group/service.git", DefaultBranch: "develop"}},
		},
		branches: map[string][]string{"org/app": {"main", "dev"}, "org/payment": {"release"}, "group/service": {"develop"}},
		flows: []larkDraftFlow{{ID: "delivery", Title: "Delivery", LatestVersion: "2.0.0", Releases: []larkDraftFlowRelease{
			{Version: "2.0.0", Inputs: []botchannel.TaskDraftInput{{Name: "goal", Type: "string", Required: true}, {Name: "repository", Type: "string", Required: true}, {Name: "retries", Type: "integer"}}, Constrained: true, ModelProtocols: []string{"anthropic-messages"}},
			{Version: "1.0.0", Inputs: []botchannel.TaskDraftInput{{Name: "goal", Type: "string", Required: true}}},
		}}},
		models: []larkDraftModel{
			{GatewayID: "gw-a", GatewayName: "Gateway A", Model: "claude", Protocol: "anthropic-messages", CredentialConfigured: true},
			{GatewayID: "gw-a", GatewayName: "Gateway A", Model: "gpt", Protocol: "openai-responses", CredentialConfigured: true},
			{GatewayID: "gw-b", GatewayName: "Gateway B", Model: "keyless", Protocol: "anthropic-messages"},
		},
	}
}

func newTestTaskDrafts(catalog larkTaskDraftCatalog, creator larkTaskCreator) *larkTaskDrafts {
	return &larkTaskDrafts{catalog: catalog, creator: creator, now: func() time.Time { return time.Unix(30, 0).UTC() }, newID: func() string { return "draft-1" }}
}

func applyDraft(t *testing.T, drafts *larkTaskDrafts, principal iam.Principal, session botchannel.Session, field larkDraftField, name string, values ...string) (botchannel.Session, larkDraftUpdate) {
	t.Helper()
	next, update, err := drafts.Apply(t.Context(), principal, session, larkDraftChange{DraftID: session.TaskDraft.ID, ExpectedRevision: session.TaskDraft.Revision, Field: field, Name: name, Values: values})
	if err != nil {
		t.Fatalf("Apply(%s %v) error = %v", field, values, err)
	}
	return next, update
}

// completeDraft 返回一份智能编排、可直接 /run 的草稿。
func completeDraft(t *testing.T, drafts *larkTaskDrafts, principal iam.Principal) botchannel.Session {
	t.Helper()
	session, _, err := drafts.Open(t.Context(), principal, botchannel.Session{UserID: principal.SubjectID, WorkspaceID: principal.WorkspaceIDs[0]})
	if err != nil {
		t.Fatal(err)
	}
	session, _ = applyDraft(t, drafts, principal, session, larkFieldTitle, "", "修复登录")
	session, _ = applyDraft(t, drafts, principal, session, larkFieldRequirement, "", "登录失败时给出明确提示")
	session, _ = applyDraft(t, drafts, principal, session, larkFieldGit, "", "github")
	session, _ = applyDraft(t, drafts, principal, session, larkFieldRepository, "", "org/app")
	session, _ = applyDraft(t, drafts, principal, session, larkFieldModel, "", "gw-a/gpt")
	return session
}

func TestLarkTaskDraftCascadeClearsDependentFields(t *testing.T) {
	t.Parallel()
	_, principal := newLarkBackendIdentity(t)
	for _, test := range []struct {
		name    string
		prepare func(*testing.T, *larkTaskDrafts, botchannel.Session) botchannel.Session
		field   larkDraftField
		value   string
		cleared []string
		check   func(botchannel.TaskDraft) bool
	}{
		{name: "Git 服务清空仓库与分支", field: larkFieldGit, value: "gitlab", cleared: []string{"代码仓库", "基础分支"}, check: func(draft botchannel.TaskDraft) bool {
			return draft.GitConnectorID == "gitlab" && draft.Repository == "" && draft.RepositoryName == "" && draft.BaseBranch == ""
		}},
		{name: "仓库清空分支并选中新默认分支", field: larkFieldRepository, value: "https://github.com/org/payment.git", cleared: []string{"基础分支"}, check: func(draft botchannel.TaskDraft) bool {
			return draft.RepositoryName == "org/payment" && draft.BaseBranch == "" && larkDraftFlowInputs(draft) == nil
		}},
		{name: "切换 Flow 清空参数并保留兼容模型", prepare: func(t *testing.T, drafts *larkTaskDrafts, session botchannel.Session) botchannel.Session {
			session, _ = applyDraft(t, drafts, principal, session, larkFieldModel, "", "gw-a/claude")
			session, _ = applyDraft(t, drafts, principal, session, larkFieldFlow, "", "delivery")
			session, _ = applyDraft(t, drafts, principal, session, larkFieldInput, "goal", "修复")
			return session
		}, field: larkFieldFlow, value: "intelligent", cleared: []string{"Flow 参数"}, check: func(draft botchannel.TaskDraft) bool {
			return draft.FlowVersion == "auto" && draft.FlowInputs == nil && draft.FlowInputSpecs == nil && draft.ModelRef != nil && draft.ModelRef.Model == "claude"
		}},
		{name: "Flow 协议约束清空模型", field: larkFieldFlow, value: "delivery", cleared: []string{"模型"}, check: func(draft botchannel.TaskDraft) bool {
			return draft.FlowVersion == "2.0.0" && len(draft.FlowInputSpecs) == 3 && draft.ModelRef != nil && draft.ModelRef.Model == "claude"
		}},
		{name: "版本只保留新版本声明的参数", prepare: func(t *testing.T, drafts *larkTaskDrafts, session botchannel.Session) botchannel.Session {
			session, _ = applyDraft(t, drafts, principal, session, larkFieldFlow, "", "delivery")
			session, _ = applyDraft(t, drafts, principal, session, larkFieldInput, "goal", "修复")
			session, _ = applyDraft(t, drafts, principal, session, larkFieldInput, "retries", "3")
			return session
		}, field: larkFieldVersion, value: "1.0.0", cleared: []string{"Flow 参数 retries"}, check: func(draft botchannel.TaskDraft) bool {
			return reflect.DeepEqual(draft.FlowInputs, map[string]string{"goal": "修复"}) && len(draft.FlowInputSpecs) == 1
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			catalog := newStubDraftCatalog()
			catalog.branches["org/payment"] = nil
			drafts := newTestTaskDrafts(catalog, &recordingTaskCreator{})
			session := completeDraft(t, drafts, principal)
			if test.prepare != nil {
				session = test.prepare(t, drafts, session)
			}
			before := session.TaskDraft.Revision
			next, update := applyDraft(t, drafts, principal, session, test.field, "", test.value)
			if !update.Changed || !reflect.DeepEqual(update.Cleared, test.cleared) || next.TaskDraft.Revision != before+1 || !test.check(*next.TaskDraft) {
				t.Fatalf("update = %#v draft = %#v", update, next.TaskDraft)
			}
		})
	}
}

func TestLarkTaskDraftRepositoryDerivesInputAndDefaultBranch(t *testing.T) {
	t.Parallel()
	_, principal := newLarkBackendIdentity(t)
	drafts := newTestTaskDrafts(newStubDraftCatalog(), &recordingTaskCreator{})
	session := completeDraft(t, drafts, principal)
	session, _ = applyDraft(t, drafts, principal, session, larkFieldFlow, "", "delivery")
	next, update := applyDraft(t, drafts, principal, session, larkFieldRepository, "", "org/payment")
	if next.TaskDraft.BaseBranch != "" || larkDraftFlowInputs(*next.TaskDraft)["repository"] != "https://github.com/org/payment.git" || len(update.Notes) == 0 {
		t.Fatalf("draft = %#v update = %#v", next.TaskDraft, update)
	}
	same, update := applyDraft(t, drafts, principal, next, larkFieldRepository, "", "org/payment")
	if update.Changed || same.TaskDraft.Revision != next.TaskDraft.Revision {
		t.Fatalf("unchanged value bumped revision: %#v", update)
	}
}

func TestLarkTaskDraftRejectsValuesOutsideCandidates(t *testing.T) {
	t.Parallel()
	_, principal := newLarkBackendIdentity(t)
	for _, test := range []struct {
		name   string
		field  larkDraftField
		input  string
		values []string
		choice bool
		reason string
	}{
		{name: "未知 Git 服务", field: larkFieldGit, values: []string{"bitbucket"}, choice: true},
		{name: "未授权 Git 服务", field: larkFieldGit, values: []string{"gitea"}, reason: "SkyMythos 控制台"},
		{name: "其他服务的仓库", field: larkFieldRepository, values: []string{"https://gitlab.example.com/group/service.git"}, choice: true},
		{name: "未知分支", field: larkFieldBranch, values: []string{"feature/x"}, choice: true},
		{name: "未发布 Flow", field: larkFieldFlow, values: []string{"draft-only"}, choice: true},
		{name: "未授权模型", field: larkFieldModel, values: []string{"gw-z/secret"}, choice: true},
		{name: "缺凭据模型", field: larkFieldModel, values: []string{"gw-b/keyless"}, reason: "API Key"},
		{name: "不可访问知识库", field: larkFieldKnowledge, values: []string{"kb-1", "kb-foreign"}, choice: true},
		{name: "未声明参数", field: larkFieldInput, input: "goal", values: []string{"x"}, reason: "没有参数"},
		{name: "手动修改 repository", field: larkFieldInput, input: "repository", values: []string{"https://evil.example/x.git"}, reason: "自动填入"},
		{name: "智能编排无版本", field: larkFieldVersion, values: []string{"1.0.0"}, reason: "没有可选版本"},
		{name: "超长需求", field: larkFieldRequirement, values: []string{strings.Repeat("长", larkDraftRequirementLimit+1)}, reason: "16000"},
	} {
		t.Run(test.name, func(t *testing.T) {
			drafts := newTestTaskDrafts(newStubDraftCatalog(), &recordingTaskCreator{})
			session := completeDraft(t, drafts, principal)
			next, _, err := drafts.Apply(t.Context(), principal, session, larkDraftChange{DraftID: session.TaskDraft.ID, ExpectedRevision: session.TaskDraft.Revision, Field: test.field, Name: test.input, Values: test.values})
			var choice *larkDraftChoiceError
			var rejection *larkDraftRejection
			switch {
			case test.choice && !errors.As(err, &choice):
				t.Fatalf("Apply() error = %v, want choice error", err)
			case !test.choice && (!errors.As(err, &rejection) || !strings.Contains(rejection.Message, test.reason)):
				t.Fatalf("Apply() error = %v, want rejection containing %q", err, test.reason)
			}
			if !reflect.DeepEqual(next, session) {
				t.Fatalf("rejected change mutated session: %#v", next.TaskDraft)
			}
		})
	}
}

func TestLarkTaskDraftRevisionCASAndOwnership(t *testing.T) {
	t.Parallel()
	_, principal := newLarkBackendIdentity(t)
	stranger := principal
	stranger.SubjectID = "someone-else"
	for _, test := range []struct {
		name string
		run  func(*larkTaskDrafts, botchannel.Session) (botchannel.Session, error)
		want error
	}{
		{name: "过期修订修改", want: errLarkDraftStale, run: func(drafts *larkTaskDrafts, session botchannel.Session) (botchannel.Session, error) {
			next, _, err := drafts.Apply(t.Context(), principal, session, larkDraftChange{DraftID: session.TaskDraft.ID, ExpectedRevision: session.TaskDraft.Revision - 1, Field: larkFieldTitle, Values: []string{"新标题"}})
			return next, err
		}},
		{name: "过期修订确认", want: errLarkDraftStale, run: func(drafts *larkTaskDrafts, session botchannel.Session) (botchannel.Session, error) {
			return drafts.Confirm(t.Context(), principal, session, session.TaskDraft.ID, session.TaskDraft.Revision+1)
		}},
		{name: "其他草稿 ID", want: errLarkDraftMissing, run: func(drafts *larkTaskDrafts, session botchannel.Session) (botchannel.Session, error) {
			next, _, err := drafts.Apply(t.Context(), principal, session, larkDraftChange{DraftID: "old-card-draft", ExpectedRevision: session.TaskDraft.Revision, Field: larkFieldTitle, Values: []string{"x"}})
			return next, err
		}},
		{name: "非本人修改", want: errLarkDraftForbidden, run: func(drafts *larkTaskDrafts, session botchannel.Session) (botchannel.Session, error) {
			next, _, err := drafts.Apply(t.Context(), stranger, session, larkDraftChange{DraftID: session.TaskDraft.ID, ExpectedRevision: session.TaskDraft.Revision, Field: larkFieldTitle, Values: []string{"x"}})
			return next, err
		}},
		{name: "非本人确认", want: errLarkDraftForbidden, run: func(drafts *larkTaskDrafts, session botchannel.Session) (botchannel.Session, error) {
			return drafts.Confirm(t.Context(), stranger, session, session.TaskDraft.ID, session.TaskDraft.Revision)
		}},
		{name: "非本人提交", want: errLarkDraftForbidden, run: func(drafts *larkTaskDrafts, session botchannel.Session) (botchannel.Session, error) {
			next, _, err := drafts.Submit(t.Context(), stranger, session, session.TaskDraft.ID, session.TaskDraft.Revision)
			return next, err
		}},
		{name: "非本人丢弃", want: errLarkDraftForbidden, run: func(drafts *larkTaskDrafts, session botchannel.Session) (botchannel.Session, error) {
			return drafts.Discard(stranger, session, session.TaskDraft.ID)
		}},
		{name: "非本人打开", want: errLarkDraftForbidden, run: func(drafts *larkTaskDrafts, session botchannel.Session) (botchannel.Session, error) {
			next, _, err := drafts.Open(t.Context(), stranger, session)
			return next, err
		}},
		{name: "未确认提交", want: errLarkDraftUnconfirmed, run: func(drafts *larkTaskDrafts, session botchannel.Session) (botchannel.Session, error) {
			next, _, err := drafts.Submit(t.Context(), principal, session, session.TaskDraft.ID, session.TaskDraft.Revision)
			return next, err
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			creator := &recordingTaskCreator{}
			drafts := newTestTaskDrafts(newStubDraftCatalog(), creator)
			session := completeDraft(t, drafts, principal)
			next, err := test.run(drafts, session)
			if !errors.Is(err, test.want) || !reflect.DeepEqual(next, session) || len(creator.requests) != 0 {
				t.Fatalf("error = %v, want %v; session changed %v; creates %d", err, test.want, !reflect.DeepEqual(next, session), len(creator.requests))
			}
		})
	}
}

func newDraftTestBackend(t *testing.T, catalog larkTaskDraftCatalog, creator larkTaskCreator) (*larkPlatformBackend, iam.Principal) {
	t.Helper()
	identity, principal := newLarkBackendIdentity(t)
	return &larkPlatformBackend{larkPlatformBackendDependencies: larkPlatformBackendDependencies{
		Identity: identity, WorkspaceAgent: &workspaceagent.Application{}, Assistant: stubLarkPlatformAssistant{}, Tasks: stubTasks{},
		TaskCatalog: catalog, TaskCreator: creator, Now: func() time.Time { return time.Unix(40, 0).UTC() },
	}}, principal
}

func processDraft(t *testing.T, backend *larkPlatformBackend, principal iam.Principal, session botchannel.Session, input botchannel.Input) botchannel.Result {
	t.Helper()
	result, err := backend.Process(t.Context(), botchannel.Actor{UserID: principal.SubjectID}, session, input)
	if err != nil {
		t.Fatalf("Process(%#v) error = %v", input, err)
	}
	return result
}

// fillDraftByText 通过文本指令完成一份草稿，覆盖普通消息写入需求的路径。
func fillDraftByText(t *testing.T, backend *larkPlatformBackend, principal iam.Principal) botchannel.Session {
	t.Helper()
	session := botchannel.Session{UserID: principal.SubjectID, WorkspaceID: principal.WorkspaceIDs[0]}
	opened := processDraft(t, backend, principal, session, botchannel.Input{Command: "task", Args: []string{"new"}})
	if !larkDraftActive(opened.Session) || !strings.Contains(opened.Text, "草稿卡") || len(opened.TaskDrafts) != 1 || !slices.Contains(opened.TaskDrafts[0].Missing, "任务名") {
		t.Fatalf("open = %#v", opened)
	}
	session = opened.Session
	for _, input := range []botchannel.Input{
		{Text: "登录失败时给出明确提示"},
		{Command: "draft", Args: []string{"title", "修复登录"}},
		{Command: "draft", Args: []string{"git", "GitHub"}},
		{Command: "draft", Args: []string{"repo", "org/app"}},
		{Command: "draft", Args: []string{"flow", "delivery"}},
		{Command: "draft", Args: []string{"input", "goal", "修复登录提示"}},
	} {
		session = processDraft(t, backend, principal, session, input).Session
	}
	if missing := larkDraftMissing(*session.TaskDraft); len(missing) != 0 {
		t.Fatalf("missing = %v", missing)
	}
	return session
}

func TestLarkTaskDraftTextConfirmAndIdempotentSubmit(t *testing.T) {
	t.Parallel()
	creator := &recordingTaskCreator{}
	backend, principal := newDraftTestBackend(t, newStubDraftCatalog(), creator)
	session := fillDraftByText(t, backend, principal)
	if session.TaskDraft.Requirement != "登录失败时给出明确提示" || session.TaskDraft.Revision != 6 || session.TaskDraft.BaseBranch != "main" {
		t.Fatalf("draft = %#v", session.TaskDraft)
	}
	confirmation := processDraft(t, backend, principal, session, botchannel.Input{Command: "run"})
	revision := session.TaskDraft.Revision
	if confirmation.Session.TaskDraft.PendingConfirmRevision != revision || confirmation.Session.TaskDraft.Revision != revision || !strings.Contains(confirmation.Text, "/run confirm 6") || !slices.Contains(confirmation.TaskDrafts[0].Summary, "执行目标：沙盒池") {
		t.Fatalf("confirmation = %#v", confirmation)
	}
	accepted := processDraft(t, backend, principal, confirmation.Session, botchannel.Input{Command: "run", Args: []string{"confirm", "6"}})
	key := "lark-draft-" + session.TaskDraft.ID + "-r6"
	creation := accepted.Session.TaskDraft.Creation
	if creation == nil || creation.Revision != 6 || creation.IdempotencyKey != key || creation.State != botchannel.TaskDraftCreating || accepted.Operation == nil || len(creator.requests) != 0 || !strings.Contains(accepted.Text, "后台创建") {
		t.Fatalf("accepted = %#v creation = %#v", accepted, creation)
	}
	again := processDraft(t, backend, principal, accepted.Session, botchannel.Input{Command: "run", Args: []string{"confirm", "6"}})
	if again.Operation != nil || !reflect.DeepEqual(again.Session, accepted.Session) {
		t.Fatalf("repeated accept must not enqueue another operation: %#v", again)
	}
	actor := botchannel.Actor{UserID: principal.SubjectID}
	submitted, err := backend.AdvanceOperation(t.Context(), actor, accepted.Session, *accepted.Operation)
	if err != nil {
		t.Fatal(err)
	}
	next := submitted.Session
	if next.Mode != larkModeFusionTask || next.TargetID != "task-1" || next.LastExecution == nil || next.LastExecution.Kind != "task" || next.LastExecution.ID != "task-1" || submitted.Execution != nil || submitted.Operation != nil {
		t.Fatalf("submitted = %#v", submitted)
	}
	if next.TaskDraft.SubmittedTaskID != "task-1" || next.TaskDraft.SubmittedRevision != revision || larkDraftActive(next) {
		t.Fatalf("draft = %#v", next.TaskDraft)
	}
	want := taskcontract.CreateRequest{
		IdempotencyKey: key, WorkspaceID: principal.WorkspaceIDs[0], Title: "修复登录",
		FlowID: "delivery", FlowVersion: "2.0.0", GitConnectorID: "github", Repository: "https://github.com/org/app.git", BaseBranch: "main",
		FlowInputs: map[string]string{"goal": "修复登录提示", "repository": "https://github.com/org/app.git"},
		ModelRef:   taskcontract.ModelRef{GatewayID: "gw-a", Model: "claude"},
		Documents:  []taskcontract.TaskDocument{{Kind: "prd", Title: "Task requirement", Source: "Direct input", Version: "inline-v1", Content: "登录失败时给出明确提示"}},
		WorkItems:  []taskcontract.WorkItem{}, CreatedByUserID: principal.SubjectID,
	}
	if len(creator.requests) != 1 || !reflect.DeepEqual(creator.requests[0], want) {
		t.Fatalf("create requests = %#v", creator.requests)
	}
	repeated := processDraft(t, backend, principal, next, botchannel.Input{Command: "run", Args: []string{"confirm", "6"}})
	if repeated.Session.TargetID != "task-1" || !strings.Contains(repeated.Text, "task-1") || repeated.Operation != nil || len(creator.requests) != 1 {
		t.Fatalf("repeat after commit = %#v, creates %d", repeated, len(creator.requests))
	}
	if settled, err := backend.AdvanceOperation(t.Context(), actor, next, *accepted.Operation); err != nil || !reflect.DeepEqual(settled.Session, next) || len(creator.requests) != 1 {
		t.Fatalf("operation after commit = %#v, %v", settled, err)
	}
	replayed, err := backend.AdvanceOperation(t.Context(), actor, accepted.Session, *accepted.Operation)
	if err != nil || replayed.Session.TargetID != "task-1" || creator.requests[1].IdempotencyKey != key {
		t.Fatalf("replay before commit = %#v, %v", replayed, err)
	}
	other := processDraft(t, backend, principal, next, botchannel.Input{Command: "run", Args: []string{"confirm", "5"}})
	if !strings.Contains(other.Text, "已提交为 Task task-1") || len(creator.requests) != 2 {
		t.Fatalf("different revision after submit = %#v", other)
	}
}

func TestLarkTaskDraftReadOnlyWhileCreating(t *testing.T) {
	t.Parallel()
	creator := &recordingTaskCreator{}
	backend, principal := newDraftTestBackend(t, newStubDraftCatalog(), creator)
	confirmed := processDraft(t, backend, principal, fillDraftByText(t, backend, principal), botchannel.Input{Command: "run"}).Session
	revision := strconv.FormatUint(confirmed.TaskDraft.Revision, 10)
	creating := processDraft(t, backend, principal, confirmed, botchannel.Input{Command: "run", Args: []string{"confirm", revision}}).Session
	retired := creating
	retired.TaskDraft = creating.TaskDraft.Clone()
	retired.TaskDraft.WorkspaceID = "retired-workspace"
	for _, test := range []struct {
		name  string
		start botchannel.Session
		input botchannel.Input
		want  string
	}{
		{name: "指令修改", start: creating, input: botchannel.Input{Command: "draft", Args: []string{"title", "新标题"}}, want: "创建中"},
		{name: "普通消息", start: creating, input: botchannel.Input{Text: "新的需求"}, want: "创建中"},
		{name: "撤回确认", start: creating, input: botchannel.Input{Command: "run"}, want: "创建中"},
		{name: "丢弃", start: creating, input: botchannel.Input{Command: "cancel"}, want: "创建中"},
		{name: "切换 Workspace", start: retired, input: botchannel.Input{Command: "workspace", Args: []string{principal.WorkspaceIDs[0]}}, want: "不能切换"},
		{name: "查看草稿", start: creating, input: botchannel.Input{Command: "draft"}, want: "正在创建"},
		{name: "恢复草稿不做预选", start: creating, input: botchannel.Input{Command: "task", Args: []string{"new"}}, want: "已恢复"},
	} {
		t.Run(test.name, func(t *testing.T) {
			result := processDraft(t, backend, principal, test.start, test.input)
			if !strings.Contains(result.Text, test.want) || !reflect.DeepEqual(result.Session.TaskDraft, test.start.TaskDraft) || result.Operation != nil || len(creator.requests) != 0 {
				t.Fatalf("result = %#v draft = %#v", result, result.Session.TaskDraft)
			}
		})
	}
}

func TestLarkTaskDraftCreateOperationOutcomes(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name     string
		err      error
		notice   string
		retrying bool
	}{
		{name: "模型被策略禁用", err: taskpolicy.ErrDisabled, notice: "禁用"},
		{name: "Git 凭据失效", err: gitconnector.ErrSecretUnavailable, notice: "SkyMythos 控制台"},
		{name: "依赖故障交由渠道重试", err: errors.New("database timeout: secret=abc"), retrying: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			creator := &recordingTaskCreator{err: test.err}
			backend, principal := newDraftTestBackend(t, newStubDraftCatalog(), creator)
			confirmed := processDraft(t, backend, principal, fillDraftByText(t, backend, principal), botchannel.Input{Command: "run"}).Session
			revision := strconv.FormatUint(confirmed.TaskDraft.Revision, 10)
			accepted := processDraft(t, backend, principal, confirmed, botchannel.Input{Command: "run", Args: []string{"confirm", revision}})
			actor := botchannel.Actor{UserID: principal.SubjectID}
			result, err := backend.AdvanceOperation(t.Context(), actor, accepted.Session, *accepted.Operation)
			if test.retrying {
				if err == nil || errors.Is(err, botchannel.ErrUnauthorized) {
					t.Fatalf("AdvanceOperation() = %#v, %v; want retryable error", result, err)
				}
				creator.err = nil
				retried, err := backend.AdvanceOperation(t.Context(), actor, accepted.Session, *accepted.Operation)
				if err != nil || retried.Session.TargetID != "task-1" || creator.requests[0].IdempotencyKey != creator.requests[1].IdempotencyKey {
					t.Fatalf("retry = %#v, %v", retried, err)
				}
				return
			}
			draft := result.Session.TaskDraft
			if err != nil || draft.Creation == nil || draft.Creation.State != botchannel.TaskDraftRejected || draft.SubmittedTaskID != "" || len(result.TaskDrafts) != 1 {
				t.Fatalf("AdvanceOperation() = %#v, %v", result, err)
			}
			if view := result.TaskDrafts[0]; view.State != imgateway.TaskDraftFailed || !strings.Contains(view.Notice, test.notice) || strings.Contains(view.Notice, test.err.Error()) {
				t.Fatalf("failed view = %#v", view)
			}
			if status := processDraft(t, backend, principal, result.Session, botchannel.Input{Command: "draft"}); !strings.Contains(status.Text, "创建未成功") {
				t.Fatalf("failed brief = %q", status.Text)
			}
			for _, input := range []botchannel.Input{{Command: "run", Args: []string{"confirm", revision}}, {Command: "run"}} {
				again := processDraft(t, backend, principal, result.Session, input)
				if again.Operation != nil || !reflect.DeepEqual(again.Session, result.Session) || !strings.Contains(again.Text, "不能直接重新确认") || len(creator.requests) != 1 {
					t.Fatalf("%v after rejection = %#v", input, again)
				}
			}
			edited := processDraft(t, backend, principal, result.Session, botchannel.Input{Command: "draft", Args: []string{"title", "重新提交"}}).Session
			if edited.TaskDraft.Creation != nil || edited.TaskDraft.Revision != draft.Revision+1 || !larkDraftActive(edited) {
				t.Fatalf("edit after rejection = %#v", edited.TaskDraft)
			}
		})
	}
	backend, principal := newDraftTestBackend(t, newStubDraftCatalog(), &recordingTaskCreator{})
	confirmed := processDraft(t, backend, principal, fillDraftByText(t, backend, principal), botchannel.Input{Command: "run"}).Session
	accepted := processDraft(t, backend, principal, confirmed, botchannel.Input{Command: "run", Args: []string{"confirm", strconv.FormatUint(confirmed.TaskDraft.Revision, 10)}})
	abandoned := backend.AbandonOperation(accepted.Session, *accepted.Operation)
	if draft := abandoned.Session.TaskDraft; draft.Creation == nil || draft.Creation.State != botchannel.TaskDraftRejected || abandoned.TaskDrafts[0].State != imgateway.TaskDraftFailed {
		t.Fatalf("abandoned = %#v", abandoned)
	}
	if ignored := backend.AbandonOperation(confirmed, *accepted.Operation); !reflect.DeepEqual(ignored.Session, confirmed) || len(ignored.TaskDrafts) != 0 {
		t.Fatalf("abandon must ignore drafts that are not creating: %#v", ignored)
	}
}

func TestLarkTaskDraftCreateTimesOutThenReconfirmsWithSameKey(t *testing.T) {
	t.Parallel()
	creator := &recordingTaskCreator{err: errors.New("task service unavailable")}
	backend, principal := newDraftTestBackend(t, newStubDraftCatalog(), creator)
	clock := time.Unix(40, 0).UTC()
	backend.Now = func() time.Time { return clock }
	confirmed := processDraft(t, backend, principal, fillDraftByText(t, backend, principal), botchannel.Input{Command: "run"}).Session
	revision := strconv.FormatUint(confirmed.TaskDraft.Revision, 10)
	accepted := processDraft(t, backend, principal, confirmed, botchannel.Input{Command: "run", Args: []string{"confirm", revision}})
	key := accepted.Session.TaskDraft.Creation.IdempotencyKey
	actor := botchannel.Actor{UserID: principal.SubjectID}

	clock = clock.Add(larkDraftCreateTimeout - time.Second)
	if result, err := backend.AdvanceOperation(t.Context(), actor, accepted.Session, *accepted.Operation); err == nil || len(result.TaskDrafts) != 0 {
		t.Fatalf("before timeout must keep retrying: %#v, %v", result, err)
	}
	if _, ok := backend.ExpireOperation(accepted.Session, *accepted.Operation); ok {
		t.Fatal("operation expired before timeout")
	}

	clock = clock.Add(time.Second)
	if _, err := backend.AdvanceOperation(t.Context(), actor, accepted.Session, *accepted.Operation); err == nil || len(creator.requests) != 2 {
		t.Fatalf("after timeout must still try Create once: %v creates %d", err, len(creator.requests))
	}
	expired, ok := backend.ExpireOperation(accepted.Session, *accepted.Operation)
	draft := expired.Session.TaskDraft
	if !ok || draft.Creation == nil || draft.Creation.State != botchannel.TaskDraftTimedOut || draft.PendingConfirmRevision != draft.Revision || draft.SubmittedTaskID != "" {
		t.Fatalf("timeout = %#v, %v", draft, ok)
	}
	if view := expired.TaskDrafts[0]; view.State != imgateway.TaskDraftTimedOut || !strings.Contains(view.Notice, "SkyMythos 控制台") || !strings.Contains(view.Notice, "同一幂等键") || strings.Contains(view.Notice, "unavailable") {
		t.Fatalf("timed out view = %#v", view)
	}
	if status := processDraft(t, backend, principal, expired.Session, botchannel.Input{Command: "draft"}); !strings.Contains(status.Text, "结果未确认") {
		t.Fatalf("timed out brief = %q", status.Text)
	}
	if run := processDraft(t, backend, principal, expired.Session, botchannel.Input{Command: "run"}); !reflect.DeepEqual(run.Session, expired.Session) || run.TaskDrafts[0].State != imgateway.TaskDraftTimedOut {
		t.Fatalf("/run must keep timed out state: %#v", run)
	}

	creator.err, creator.byKey = nil, map[string]string{key: "task-created-before-timeout"}
	clock = clock.Add(time.Hour)
	again := processDraft(t, backend, principal, expired.Session, botchannel.Input{Command: "run", Args: []string{"confirm", revision}})
	creation := again.Session.TaskDraft.Creation
	if again.Operation == nil || creation == nil || creation.State != botchannel.TaskDraftCreating || creation.IdempotencyKey != key || !creation.AcceptedAt.Equal(clock) {
		t.Fatalf("reconfirm = %#v creation = %#v", again, creation)
	}
	submitted, err := backend.AdvanceOperation(t.Context(), actor, again.Session, *again.Operation)
	if err != nil || submitted.Session.TargetID != "task-created-before-timeout" || submitted.Session.TaskDraft.SubmittedTaskID != "task-created-before-timeout" {
		t.Fatalf("submitted = %#v, %v", submitted.Session, err)
	}
	for _, request := range creator.requests {
		if request.IdempotencyKey != key {
			t.Fatalf("request key = %s want %s", request.IdempotencyKey, key)
		}
	}

	drafts, _ := backend.taskDrafts()
	back, err := drafts.Withdraw(principal, expired.Session, draft.ID, draft.Revision)
	if err != nil || back.TaskDraft.Creation != nil || back.TaskDraft.PendingConfirmRevision != 0 {
		t.Fatalf("back after timeout = %#v, %v", back.TaskDraft, err)
	}
}

func TestLarkTaskDraftApplyAllIsAtomic(t *testing.T) {
	t.Parallel()
	_, principal := newLarkBackendIdentity(t)
	drafts := newTestTaskDrafts(newStubDraftCatalog(), &recordingTaskCreator{})
	session := completeDraft(t, drafts, principal)
	confirmed, err := drafts.Confirm(t.Context(), principal, session, session.TaskDraft.ID, session.TaskDraft.Revision)
	if err != nil {
		t.Fatal(err)
	}
	revision := confirmed.TaskDraft.Revision
	next, update, err := drafts.ApplyAll(t.Context(), principal, confirmed, confirmed.TaskDraft.ID, revision, []larkDraftChange{
		{Field: larkFieldTitle, Values: []string{"新标题"}},
		{Field: larkFieldGit, Values: []string{"gitlab"}},
		{Field: larkFieldRepository, Values: []string{"group/service"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	draft := next.TaskDraft
	if draft.Revision != revision+1 || draft.PendingConfirmRevision != 0 || draft.Title != "新标题" || draft.GitConnectorID != "gitlab" || draft.RepositoryName != "group/service" || draft.BaseBranch != "develop" {
		t.Fatalf("draft = %#v", draft)
	}
	if !reflect.DeepEqual(update.Cleared, []string{"代码仓库", "基础分支"}) || !update.Changed {
		t.Fatalf("update = %#v", update)
	}
	failed, _, err := drafts.ApplyAll(t.Context(), principal, next, draft.ID, draft.Revision, []larkDraftChange{
		{Field: larkFieldTitle, Values: []string{"不会生效"}},
		{Field: larkFieldRequirement, Values: []string{strings.Repeat("长", larkDraftRequirementLimit+1)}},
	})
	var rejection *larkDraftRejection
	if !errors.As(err, &rejection) || !reflect.DeepEqual(failed, next) {
		t.Fatalf("partial failure must roll back: err = %v draft = %#v", err, failed.TaskDraft)
	}
	same, update, err := drafts.ApplyAll(t.Context(), principal, next, draft.ID, draft.Revision, []larkDraftChange{{Field: larkFieldTitle, Values: []string{"新标题"}}})
	if err != nil || update.Changed || same.TaskDraft.Revision != draft.Revision {
		t.Fatalf("unchanged submit bumped revision: %#v %v", update, err)
	}
}

func TestLarkTaskDraftEditInvalidatesConfirmation(t *testing.T) {
	t.Parallel()
	creator := &recordingTaskCreator{}
	backend, principal := newDraftTestBackend(t, newStubDraftCatalog(), creator)
	session := fillDraftByText(t, backend, principal)
	confirmed := processDraft(t, backend, principal, session, botchannel.Input{Command: "run"}).Session
	for _, test := range []struct {
		name  string
		input botchannel.Input
	}{
		{name: "指令修改", input: botchannel.Input{Command: "draft", Args: []string{"title", "新标题"}}},
		{name: "普通消息覆盖需求", input: botchannel.Input{Text: "新的需求"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			edited := processDraft(t, backend, principal, confirmed, test.input).Session
			if edited.TaskDraft.Revision != confirmed.TaskDraft.Revision+1 || edited.TaskDraft.PendingConfirmRevision != 0 {
				t.Fatalf("edited = %#v", edited.TaskDraft)
			}
			stale := processDraft(t, backend, principal, edited, botchannel.Input{Command: "run", Args: []string{"confirm", strconv.FormatUint(confirmed.TaskDraft.Revision, 10)}})
			unconfirmed := processDraft(t, backend, principal, edited, botchannel.Input{Command: "run", Args: []string{"confirm", strconv.FormatUint(edited.TaskDraft.Revision, 10)}})
			if !strings.Contains(stale.Text, "失效") || !strings.Contains(unconfirmed.Text, "尚未确认") || len(creator.requests) != 0 || !reflect.DeepEqual(stale.Session, edited) {
				t.Fatalf("stale = %q unconfirmed = %q creates = %d", stale.Text, unconfirmed.Text, len(creator.requests))
			}
		})
	}
}

func TestLarkTaskDraftSessionTransitions(t *testing.T) {
	t.Parallel()
	backend, principal := newDraftTestBackend(t, newStubDraftCatalog(), &recordingTaskCreator{})
	opened := processDraft(t, backend, principal, botchannel.Session{UserID: principal.SubjectID, WorkspaceID: principal.WorkspaceIDs[0]}, botchannel.Input{Command: "task", Args: []string{"new"}}).Session
	titled := processDraft(t, backend, principal, opened, botchannel.Input{Command: "draft", Args: []string{"title", "保留我"}}).Session
	for _, test := range []struct {
		name  string
		start botchannel.Session
		steps []botchannel.Input
		check func(botchannel.Result) bool
	}{
		{name: "切换平台助手保留草稿", start: titled, steps: []botchannel.Input{{Command: "assistant"}}, check: func(result botchannel.Result) bool {
			return result.Session.TaskDraft != nil && result.Session.TaskDraft.Title == "保留我" && !larkDraftActive(result.Session) && strings.Contains(result.Text, "已保留")
		}},
		{name: "回到原 Workspace 后恢复同一草稿", start: titled, steps: []botchannel.Input{{Command: "assistant"}, {Command: "workspace", Args: []string{principal.WorkspaceIDs[0]}}, {Command: "task", Args: []string{"new"}}}, check: func(result botchannel.Result) bool {
			return larkDraftActive(result.Session) && result.Session.TaskDraft.ID == titled.TaskDraft.ID && result.Session.TaskDraft.Title == "保留我" && strings.Contains(result.Text, "已恢复")
		}},
		{name: "重复 new 不新建第二份草稿", start: titled, steps: []botchannel.Input{{Command: "task", Args: []string{"new"}}}, check: func(result botchannel.Result) bool {
			return result.Session.TaskDraft.ID == titled.TaskDraft.ID && result.Session.TaskDraft.Revision == titled.TaskDraft.Revision
		}},
		{name: "切换 Workspace 丢弃草稿", start: func() botchannel.Session {
			session := titled
			session.TaskDraft = titled.TaskDraft.Clone()
			session.TaskDraft.WorkspaceID = "retired-workspace"
			return session
		}(), steps: []botchannel.Input{{Command: "workspace", Args: []string{principal.WorkspaceIDs[0]}}}, check: func(result botchannel.Result) bool {
			return result.Session.TaskDraft == nil && strings.Contains(result.Text, "已丢弃")
		}},
		{name: "cancel 丢弃草稿", start: titled, steps: []botchannel.Input{{Command: "cancel"}}, check: func(result botchannel.Result) bool {
			return result.Session.TaskDraft == nil && result.Session.Mode == larkModeFusionTask
		}},
		{name: "status 指向草稿卡", start: titled, steps: []botchannel.Input{{Command: "status"}}, check: func(result botchannel.Result) bool {
			return strings.Contains(result.Text, "草稿卡") && strings.Contains(result.Text, "4/7") && len(result.TaskDrafts) == 1 && result.TaskDrafts[0].Title == "保留我"
		}},
		{name: "草稿中 new 不适用", start: titled, steps: []botchannel.Input{{Command: "new"}}, check: func(result botchannel.Result) bool {
			return reflect.DeepEqual(result.Session, titled) && strings.Contains(result.Text, "草稿")
		}},
		{name: "未选 Workspace 不能新建", start: botchannel.Session{UserID: principal.SubjectID}, steps: []botchannel.Input{{Command: "task", Args: []string{"new"}}}, check: func(result botchannel.Result) bool {
			return result.Session.TaskDraft == nil && strings.Contains(result.Text, "/workspace")
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			session := test.start
			var result botchannel.Result
			for _, step := range test.steps {
				result = processDraft(t, backend, principal, session, step)
				session = result.Session
			}
			if !test.check(result) {
				t.Fatalf("result = %#v draft = %#v", result, result.Session.TaskDraft)
			}
		})
	}
}

func TestLarkTaskDraftTextCandidatesAndGuidance(t *testing.T) {
	t.Parallel()
	catalog := newStubDraftCatalog()
	backend, principal := newDraftTestBackend(t, catalog, &recordingTaskCreator{})
	session := processDraft(t, backend, principal, botchannel.Session{UserID: principal.SubjectID, WorkspaceID: principal.WorkspaceIDs[0]}, botchannel.Input{Command: "task", Args: []string{"new"}}).Session
	session = processDraft(t, backend, principal, session, botchannel.Input{Command: "draft", Args: []string{"git", "github"}}).Session
	for _, test := range []struct {
		name    string
		input   botchannel.Input
		prepare func()
		want    []string
		absent  []string
	}{
		{name: "关键词过滤仓库", input: botchannel.Input{Command: "draft", Args: []string{"repo", "pay"}}, want: []string{"没有唯一匹配", "org/payment"}, absent: []string{"org/app"}},
		{name: "未授权服务提示 Console", input: botchannel.Input{Command: "draft", Args: []string{"git"}}, want: []string{"Gitea", "需先在 Console 配置"}},
		{name: "缺凭据时不暴露原始错误", prepare: func() {
			catalog.repositoryErr = errors.Join(gitconnector.ErrSecretUnavailable, errors.New("token=ghp_secret"))
		}, input: botchannel.Input{Command: "draft", Args: []string{"repo"}}, want: []string{"SkyMythos 控制台", "不会在聊天中收集"}, absent: []string{"ghp_secret"}},
		{name: "未声明字段给出可用字段", input: botchannel.Input{Command: "draft", Args: []string{"owner", "x"}}, want: []string{"可用字段"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			catalog.repositoryErr = nil
			if test.prepare != nil {
				test.prepare()
			}
			result := processDraft(t, backend, principal, session, test.input)
			for _, text := range test.want {
				if !strings.Contains(result.Text, text) {
					t.Fatalf("reply %q missing %q", result.Text, text)
				}
			}
			for _, text := range test.absent {
				if strings.Contains(result.Text, text) {
					t.Fatalf("reply %q contains %q", result.Text, text)
				}
			}
			if !reflect.DeepEqual(result.Session, session) {
				t.Fatalf("candidate listing mutated session")
			}
		})
	}
}

func TestLarkTaskDraftOpenPreselectsLikeConsole(t *testing.T) {
	t.Parallel()
	_, principal := newLarkBackendIdentity(t)
	for _, test := range []struct {
		name   string
		mutate func(*stubDraftCatalog)
		git    string
		model  string
		notes  []string
	}{
		{name: "多个已授权 Git 服务选中第一个", git: "github", model: "gw-a/claude", notes: []string{"已默认选中 Git 服务 GitHub", "已默认选中模型 claude"}},
		{name: "跳过未授权 Git 服务按目录顺序取第一个", mutate: func(catalog *stubDraftCatalog) {
			catalog.connectors = []larkDraftGitConnector{{ID: "gitea", Name: "Gitea"}, {ID: "gitlab", Name: "GitLab", Authorized: true}, {ID: "github", Name: "GitHub", Authorized: true}}
		}, git: "gitlab", model: "gw-a/claude", notes: []string{"已默认选中 Git 服务 GitLab", "已默认选中模型 claude"}},
		{name: "没有已授权 Git 服务时不预选", mutate: func(catalog *stubDraftCatalog) {
			catalog.connectors = catalog.connectors[2:]
		}, model: "gw-a/claude", notes: []string{"已默认选中模型 claude"}},
		{name: "跳过缺凭据模型按目录顺序取第一个", mutate: func(catalog *stubDraftCatalog) {
			catalog.models = []larkDraftModel{catalog.models[2], catalog.models[1], catalog.models[0]}
		}, git: "github", model: "gw-a/gpt", notes: []string{"已默认选中 Git 服务 GitHub", "已默认选中模型 gpt"}},
		{name: "没有已配置凭据的模型时不预选", mutate: func(catalog *stubDraftCatalog) {
			catalog.models = catalog.models[2:]
		}, git: "github", notes: []string{"已默认选中 Git 服务 GitHub"}},
		{name: "候选读取失败不阻断打开", mutate: func(catalog *stubDraftCatalog) {
			catalog.connectorsErr, catalog.modelsErr = errors.New("git down"), errors.New("gateway down")
		}, notes: []string{"/draft git 手动选择", "/draft model 手动选择"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			catalog := newStubDraftCatalog()
			if test.mutate != nil {
				test.mutate(catalog)
			}
			session, opened, err := newTestTaskDrafts(catalog, &recordingTaskCreator{}).Open(t.Context(), principal, botchannel.Session{UserID: principal.SubjectID, WorkspaceID: principal.WorkspaceIDs[0]})
			if err != nil || opened.Resumed {
				t.Fatalf("Open() = %#v, %v", opened, err)
			}
			draft := session.TaskDraft
			model := ""
			if draft.ModelRef != nil {
				model = draft.ModelRef.GatewayID + "/" + draft.ModelRef.Model
			}
			if draft.Revision != 1 || draft.GitConnectorID != test.git || model != test.model || len(opened.Notes) != len(test.notes) {
				t.Fatalf("draft = %#v notes = %v", draft, opened.Notes)
			}
			for index, note := range test.notes {
				if !strings.Contains(opened.Notes[index], note) {
					t.Fatalf("notes = %v, want %q", opened.Notes, note)
				}
			}
		})
	}
}

func TestLarkTaskDraftFlowChangeReselectsModelWithoutOverridingManualChoice(t *testing.T) {
	t.Parallel()
	_, principal := newLarkBackendIdentity(t)
	drafts := newTestTaskDrafts(newStubDraftCatalog(), &recordingTaskCreator{})
	session := completeDraft(t, drafts, principal)
	for _, test := range []struct {
		name    string
		field   larkDraftField
		value   string
		cleared []string
		model   string
		note    bool
	}{
		{name: "不兼容的手选模型被清空后重新预选", field: larkFieldFlow, value: "delivery", cleared: []string{"模型"}, model: "claude", note: true},
		{name: "兼容的预选模型保持不变", field: larkFieldVersion, value: "1.0.0", model: "claude"},
		{name: "用户手动改选", field: larkFieldModel, value: "gw-a/gpt", model: "gpt"},
		{name: "上游变化不覆盖兼容的手选模型", field: larkFieldFlow, value: "intelligent", model: "gpt"},
		{name: "重新受约束时再次预选", field: larkFieldFlow, value: "delivery", cleared: []string{"模型"}, model: "claude", note: true},
	} {
		before := session.TaskDraft.Revision
		next, update := applyDraft(t, drafts, principal, session, test.field, "", test.value)
		noted := false
		for _, note := range update.Notes {
			noted = noted || strings.Contains(note, "已默认选中模型")
		}
		if next.TaskDraft.Revision != before+1 || !reflect.DeepEqual(update.Cleared, test.cleared) || next.TaskDraft.ModelRef == nil || next.TaskDraft.ModelRef.Model != test.model || noted != test.note {
			t.Fatalf("%s: revision %d->%d update = %#v model = %#v", test.name, before, next.TaskDraft.Revision, update, next.TaskDraft.ModelRef)
		}
		session = next
	}
}

func TestLarkTaskDraftResumePreselectsEmptyFieldsWithNewRevision(t *testing.T) {
	t.Parallel()
	catalog := newStubDraftCatalog()
	authorized := catalog.connectors
	catalog.connectors = authorized[2:]
	backend, principal := newDraftTestBackend(t, catalog, &recordingTaskCreator{})
	workspace := botchannel.Session{UserID: principal.SubjectID, WorkspaceID: principal.WorkspaceIDs[0]}
	opened := processDraft(t, backend, principal, workspace, botchannel.Input{Command: "task", Args: []string{"new"}})
	if opened.Session.TaskDraft.GitConnectorID != "" || len(opened.TaskDrafts) != 1 || !slices.ContainsFunc(opened.TaskDrafts[0].Notes, func(note string) bool { return strings.Contains(note, "已默认选中模型 claude") }) || !slices.Contains(opened.TaskDrafts[0].Summary, "模型：claude · gw-a") {
		t.Fatalf("open = %#v", opened)
	}
	session := opened.Session
	session.TaskDraft = opened.Session.TaskDraft.Clone()
	session.TaskDraft.PendingConfirmRevision = session.TaskDraft.Revision
	catalog.connectors = authorized
	resumed := processDraft(t, backend, principal, session, botchannel.Input{Command: "task", Args: []string{"new"}})
	draft := resumed.Session.TaskDraft
	if draft.ID != session.TaskDraft.ID || draft.GitConnectorID != "github" || draft.Revision != session.TaskDraft.Revision+1 || draft.PendingConfirmRevision != 0 || draft.ModelRef.Model != "claude" {
		t.Fatalf("resumed draft = %#v", draft)
	}
	if !strings.Contains(resumed.Text, "已恢复") || !strings.Contains(resumed.Text, "修订 2") || len(resumed.TaskDrafts) != 1 || !slices.Contains(resumed.TaskDrafts[0].Summary, "Git 服务：github") {
		t.Fatalf("resumed = %#v", resumed)
	}
}

func TestLarkTaskDraftPreselectKeepsManualGitChoice(t *testing.T) {
	t.Parallel()
	backend, principal := newDraftTestBackend(t, newStubDraftCatalog(), &recordingTaskCreator{})
	workspace := botchannel.Session{UserID: principal.SubjectID, WorkspaceID: principal.WorkspaceIDs[0]}
	opened := processDraft(t, backend, principal, workspace, botchannel.Input{Command: "task", Args: []string{"new"}}).Session
	manual := processDraft(t, backend, principal, opened, botchannel.Input{Command: "draft", Args: []string{"git", "gitlab"}}).Session
	if opened.TaskDraft.GitConnectorID != "github" || manual.TaskDraft.GitConnectorID != "gitlab" || manual.TaskDraft.Revision != opened.TaskDraft.Revision+1 {
		t.Fatalf("opened = %#v manual = %#v", opened.TaskDraft, manual.TaskDraft)
	}
	for _, step := range []botchannel.Input{{Command: "task", Args: []string{"new"}}, {Command: "assistant"}, {Command: "workspace", Args: []string{principal.WorkspaceIDs[0]}}, {Command: "task", Args: []string{"new"}}} {
		manual = processDraft(t, backend, principal, manual, step).Session
	}
	if manual.TaskDraft.GitConnectorID != "gitlab" || manual.TaskDraft.Revision != opened.TaskDraft.Revision+1 {
		t.Fatalf("resumed draft overrode manual Git choice: %#v", manual.TaskDraft)
	}
}

func TestLarkTaskDraftTitleFollowsConsoleValidation(t *testing.T) {
	t.Parallel()
	_, principal := newLarkBackendIdentity(t)
	drafts := newTestTaskDrafts(newStubDraftCatalog(), &recordingTaskCreator{})
	session := completeDraft(t, drafts, principal)
	long := strings.Repeat("长", 500)
	next, _ := applyDraft(t, drafts, principal, session, larkFieldTitle, "", "  "+long+"  ")
	if next.TaskDraft.Title != long {
		t.Fatalf("title = %q", next.TaskDraft.Title)
	}
	_, _, err := drafts.Apply(t.Context(), principal, next, larkDraftChange{DraftID: next.TaskDraft.ID, ExpectedRevision: next.TaskDraft.Revision, Field: larkFieldTitle, Values: []string{"   "}})
	var rejection *larkDraftRejection
	if !errors.As(err, &rejection) || !strings.Contains(rejection.Message, "不能为空") {
		t.Fatalf("blank title error = %v", err)
	}
}

func TestLarkDraftReleaseDerivesInputsAndModelProtocols(t *testing.T) {
	t.Parallel()
	required := false
	for _, test := range []struct {
		name        string
		runtimes    []string
		constrained bool
		protocols   []string
	}{
		{name: "未声明运行时不限制协议"},
		{name: "多个运行时取协议交集", runtimes: []string{"pi", "claude"}, constrained: true, protocols: []string{string(runnerv1.ModelProtocolAnthropicMessages)}},
		{name: "未知运行时没有兼容协议", runtimes: []string{"claude", "retired-runtime"}, constrained: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			spec := flowregistry.Spec{Title: "Delivery", Inputs: map[string]flowregistry.InputDefinition{"goal": {}, "retries": {Type: "integer", Required: &required}}}
			for index, runtimeID := range test.runtimes {
				spec.WorkNodes = append(spec.WorkNodes, flowspec.WorkNode{ID: "node-" + strconv.Itoa(index), AgentRuntime: executionmanifest.AgentRuntime{Name: runtimeID}})
			}
			release := larkDraftRelease(flowregistry.Release{Version: "1.0.0", Spec: spec})
			wantInputs := []botchannel.TaskDraftInput{{Name: "goal", Type: "string", Required: true}, {Name: "retries", Type: "integer"}}
			if release.Constrained != test.constrained || !reflect.DeepEqual(release.ModelProtocols, test.protocols) || !reflect.DeepEqual(release.Inputs, wantInputs) {
				t.Fatalf("release = %#v", release)
			}
		})
	}
}

func TestLarkTaskDraftDisabledWithoutDependencies(t *testing.T) {
	t.Parallel()
	backend, principal := newDraftTestBackend(t, nil, nil)
	result := processDraft(t, backend, principal, botchannel.Session{UserID: principal.SubjectID, WorkspaceID: principal.WorkspaceIDs[0]}, botchannel.Input{Command: "task", Args: []string{"new"}})
	if result.Session.TaskDraft != nil || !strings.Contains(result.Text, "未启用") {
		t.Fatalf("result = %#v", result)
	}
}
