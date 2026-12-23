package application

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	uq "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
)

type recordingTasks struct {
	stubTasks
	retried string
}

func (tasks *recordingTasks) RetryCreation(_ context.Context, _, taskID string) error {
	tasks.retried = taskID
	return nil
}

func TestClassifyLarkTask(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		value taskcontract.Snapshot
		want  larkTaskPhase
	}{
		"creating":          {taskcontract.Snapshot{Status: taskcontract.TaskCreating, Creation: &taskcontract.CreationProgress{Status: taskcontract.CreationRunning}}, larkTaskCreating},
		"creation failed":   {taskcontract.Snapshot{Status: taskcontract.TaskCreating, Creation: &taskcontract.CreationProgress{Status: taskcontract.CreationFailed}}, larkTaskCreationFailed},
		"running":           {taskcontract.Snapshot{Status: taskcontract.TaskRunning}, larkTaskRunning},
		"paused":            {taskcontract.Snapshot{Status: taskcontract.TaskPaused}, larkTaskRunning},
		"answered question": {taskcontract.Snapshot{Status: taskcontract.TaskRunning, Questions: []uq.Question{{State: uq.StateAnswered}}}, larkTaskRunning},
		"pending question":  {taskcontract.Snapshot{Status: taskcontract.TaskPaused, Questions: []uq.Question{{State: uq.StatePending}}}, larkTaskWaitingAnswer},
		"approval":          {taskcontract.Snapshot{Status: taskcontract.TaskPaused, PendingApproval: &taskcontract.PendingApproval{ID: "approval"}, Questions: []uq.Question{{State: uq.StatePending}}}, larkTaskWaitingApproval},
		"stage failed":      {taskcontract.Snapshot{Status: taskcontract.TaskFailed, WorkNodes: []taskcontract.StageSnapshot{{ID: "build", Status: taskcontract.StageFailed}}}, larkTaskStageFailed},
		"failed":            {taskcontract.Snapshot{Status: taskcontract.TaskFailed}, larkTaskFinished},
		"completed":         {taskcontract.Snapshot{Status: taskcontract.TaskCompleted, PendingApproval: &taskcontract.PendingApproval{ID: "stale"}}, larkTaskFinished},
		"canceled":          {taskcontract.Snapshot{Status: taskcontract.TaskCanceled}, larkTaskFinished},
	} {
		if got := classifyLarkTask(test.value); got != test.want {
			t.Errorf("%s: classifyLarkTask() = %s, want %s", name, got, test.want)
		}
	}
}

func TestLarkPlatformBackendTaskCommandsFollowPhase(t *testing.T) {
	t.Parallel()
	identity, principal := newLarkBackendIdentity(t)
	workspaceID := principal.WorkspaceIDs[0]
	task := func(id string, status taskcontract.TaskStatus) taskcontract.Snapshot {
		return taskcontract.Snapshot{TaskID: id, WorkspaceID: workspaceID, CreatedByUserID: principal.SubjectID, Status: status}
	}
	retryable := task("creation-retryable", taskcontract.TaskCreating)
	retryable.Creation = &taskcontract.CreationProgress{Status: taskcontract.CreationFailed, Failure: &taskcontract.CreationFailure{Retryable: true}}
	fatal := task("creation-fatal", taskcontract.TaskCreating)
	fatal.Creation = &taskcontract.CreationProgress{Status: taskcontract.CreationFailed, Failure: &taskcontract.CreationFailure{Retryable: false}}
	stageFailed := task("stage-failed", taskcontract.TaskFailed)
	stageFailed.WorkNodes = []taskcontract.StageSnapshot{{ID: "build", Title: "构建", Status: taskcontract.StageFailed}}
	running := task("running", taskcontract.TaskRunning)
	completed := task("completed", taskcontract.TaskCompleted)

	tasks := &recordingTasks{stubTasks: stubTasks{values: []taskcontract.Snapshot{retryable, fatal, stageFailed, running, completed}}}
	control := &recordingTaskControl{}
	backend := &larkPlatformBackend{larkPlatformBackendDependencies: larkPlatformBackendDependencies{Identity: identity, WorkspaceAgent: &workspaceagent.Application{}, Assistant: stubLarkPlatformAssistant{}, Tasks: tasks, TaskControl: control}}
	actor := botchannel.Actor{UserID: principal.SubjectID}
	selected := func(id string) botchannel.Session {
		return botchannel.Session{UserID: principal.SubjectID, WorkspaceID: workspaceID, Mode: larkModeFusionTask, TargetID: id, LastExecution: &botchannel.Execution{Kind: "task", ID: id, WorkspaceID: workspaceID}}
	}
	process := func(id string, input botchannel.Input) botchannel.Result {
		t.Helper()
		result, err := backend.Process(t.Context(), actor, selected(id), input)
		if err != nil {
			t.Fatalf("Process(%s, %#v) error = %v", id, input, err)
		}
		return result
	}

	for _, id := range []string{fatal.TaskID, stageFailed.TaskID, running.TaskID, completed.TaskID} {
		process(id, botchannel.Input{Command: "retry"})
	}
	if tasks.retried != "" {
		t.Fatalf("RetryCreation called for non-retryable phase: %q", tasks.retried)
	}
	if result := process(stageFailed.TaskID, botchannel.Input{Command: "retry"}); !strings.Contains(result.Text, "构建") || !strings.Contains(result.Text, "Console") {
		t.Fatalf("stage retry = %q", result.Text)
	}
	if process(retryable.TaskID, botchannel.Input{Command: "retry"}); tasks.retried != retryable.TaskID {
		t.Fatalf("RetryCreation target = %q", tasks.retried)
	}

	if result := process(completed.TaskID, botchannel.Input{Command: "cancel"}); control.canceled != "" || !strings.Contains(result.Text, "已结束") {
		t.Fatalf("cancel finished = %q, canceled %q", result.Text, control.canceled)
	}
	if process(running.TaskID, botchannel.Input{Command: "cancel"}); control.canceled != running.TaskID {
		t.Fatalf("cancel running target = %q", control.canceled)
	}

	if result := process(completed.TaskID, botchannel.Input{Command: "run"}); result.Execution != nil || !strings.Contains(result.Text, "不会重新执行") {
		t.Fatalf("run existing = %#v", result)
	}
	message := process(running.TaskID, botchannel.Input{Text: "现在进展如何？", IdempotencyKey: "message-1"})
	if message.Execution != nil || !strings.Contains(message.Text, "执行中") || message.Session.TargetID != running.TaskID {
		t.Fatalf("task message = %#v", message)
	}
	if status := process(running.TaskID, botchannel.Input{Command: "status"}); status.Text != message.Text {
		t.Fatalf("status = %q, message = %q", status.Text, message.Text)
	}
}

func TestLarkPlatformBackendTaskCommandsRejectForeignTask(t *testing.T) {
	t.Parallel()
	identity, principal := newLarkBackendIdentity(t)
	workspaceID := principal.WorkspaceIDs[0]
	foreign := taskcontract.Snapshot{TaskID: "foreign", WorkspaceID: workspaceID, CreatedByUserID: "other", Status: taskcontract.TaskRunning}
	control := &recordingTaskControl{}
	backend := &larkPlatformBackend{larkPlatformBackendDependencies: larkPlatformBackendDependencies{Identity: identity, WorkspaceAgent: &workspaceagent.Application{}, Assistant: stubLarkPlatformAssistant{}, Tasks: stubTasks{values: []taskcontract.Snapshot{foreign}}, TaskControl: control}}
	session := botchannel.Session{UserID: principal.SubjectID, WorkspaceID: workspaceID, Mode: larkModeFusionTask, TargetID: foreign.TaskID, LastExecution: &botchannel.Execution{Kind: "task", ID: foreign.TaskID, WorkspaceID: workspaceID}}
	for _, input := range []botchannel.Input{{Command: "status"}, {Command: "cancel"}, {Command: "retry"}, {Command: "run"}, {Text: "hi"}} {
		if _, err := backend.Process(t.Context(), botchannel.Actor{UserID: principal.SubjectID}, session, input); err == nil {
			t.Fatalf("Process(%#v) accepted foreign task", input)
		}
	}
	if control.canceled != "" {
		t.Fatalf("canceled foreign task %q", control.canceled)
	}
}

func TestLarkPlatformBackendRunOutsideTaskModeHasNoTarget(t *testing.T) {
	t.Parallel()
	identity, principal := newLarkBackendIdentity(t)
	backend := &larkPlatformBackend{larkPlatformBackendDependencies: larkPlatformBackendDependencies{Identity: identity, WorkspaceAgent: &workspaceagent.Application{}, Assistant: stubLarkPlatformAssistant{}}}
	result, err := backend.Process(t.Context(), botchannel.Actor{UserID: principal.SubjectID}, botchannel.Session{UserID: principal.SubjectID}, botchannel.Input{Command: "run"})
	if err != nil || result.Execution != nil || !strings.Contains(result.Text, "任务") {
		t.Fatalf("run assistant = %#v, %v", result, err)
	}
	status, err := backend.Process(t.Context(), botchannel.Actor{UserID: principal.SubjectID}, botchannel.Session{UserID: principal.SubjectID}, botchannel.Input{Command: "status"})
	if err != nil || !strings.Contains(status.Text, "模式：平台助手") || !strings.Contains(status.Text, "最近执行：无") {
		t.Fatalf("status assistant = %#v, %v", status, err)
	}
}

func TestPollTaskChecksAccessAndOwnership(t *testing.T) {
	t.Parallel()
	principal := iam.Principal{SubjectID: "user-1", WorkspaceIDs: []string{"w"}}
	owned := taskcontract.Snapshot{TaskID: "task-1", WorkspaceID: "w", CreatedByUserID: "user-1", Status: taskcontract.TaskCompleted}
	foreign := taskcontract.Snapshot{TaskID: "task-2", WorkspaceID: "w", CreatedByUserID: "user-2", Status: taskcontract.TaskRunning}
	backend := &larkPlatformBackend{larkPlatformBackendDependencies: larkPlatformBackendDependencies{Tasks: stubTasks{values: []taskcontract.Snapshot{owned, foreign}}}}
	polled, err := backend.pollTask(t.Context(), principal, botchannel.Execution{ID: "task-1", WorkspaceID: "w"})
	if err != nil || !polled.Done || !strings.Contains(polled.Text, "task-1") {
		t.Fatalf("poll owned = %#v, %v", polled, err)
	}
	if _, err = backend.pollTask(t.Context(), principal, botchannel.Execution{ID: "task-2", WorkspaceID: "w"}); !errors.Is(err, conversation.ErrForbidden) {
		t.Fatalf("poll foreign error = %v", err)
	}
	if _, err = backend.pollTask(t.Context(), principal, botchannel.Execution{ID: "task-1", WorkspaceID: "other"}); !errors.Is(err, conversation.ErrForbidden) {
		t.Fatalf("poll other Workspace error = %v", err)
	}
	if _, err = backend.pollTask(t.Context(), principal, botchannel.Execution{ID: "missing", WorkspaceID: "w"}); err == nil {
		t.Fatal("poll missing Task succeeded")
	}
	backend.Tasks = nil
	disabled, err := backend.pollTask(t.Context(), principal, botchannel.Execution{ID: "task-1", WorkspaceID: "w"})
	if err != nil || !disabled.Done || !strings.Contains(disabled.Text, "未启用") {
		t.Fatalf("poll disabled = %#v, %v", disabled, err)
	}
}
