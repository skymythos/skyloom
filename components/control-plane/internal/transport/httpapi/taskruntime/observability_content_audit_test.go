package taskruntime

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/observability/run"
)

type contentOwnerRuns struct {
	failingObservabilityRuns
	owner, kind string
}

func (s contentOwnerRuns) ResolveObservabilityRunByTask(context.Context, string, string) (observabilityrun.Run, error) {
	return observabilityrun.Run{RunID: "run", WorkspaceID: "w", TaskID: "turn", OwnerUserID: s.owner, WorkloadKind: s.kind}, nil
}

type contentAccessRecord struct{ WorkspaceID, TaskID, SubjectID string }

type contentAuditStub struct {
	calls int
	fail  bool
	last  contentAccessRecord
}

func (a *contentAuditStub) RecordAccess(_ context.Context, workspaceID, taskID, subjectID string) error {
	a.calls++
	a.last = contentAccessRecord{WorkspaceID: workspaceID, TaskID: taskID, SubjectID: subjectID}
	if a.fail {
		return errors.New("audit database unavailable")
	}
	return nil
}

func TestContentReadRequiresExplicitRevealOwnershipAndAudit(t *testing.T) {
	for _, test := range []struct {
		name, owner, kind     string
		reveal, auditFail     bool
		status, audits, reads int
	}{
		{name: "owner", owner: "user-1", kind: "development_machine", reveal: true, status: 200, audits: 1, reads: 1},
		{name: "no explicit reveal", owner: "user-1", kind: "development_machine", status: 400},
		{name: "other owner", owner: "another-user", kind: "development_machine", reveal: true, status: 404},
		{name: "audit outage", owner: "user-1", kind: "development_machine", reveal: true, auditFail: true, status: 503, audits: 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			content := &countingContent{}
			audit := &contentAuditStub{fail: test.auditFail}
			handler := New(Services{Tasks: taskcontract.Application{ObservabilityRuns: contentOwnerRuns{owner: test.owner, kind: test.kind}}, ObservabilityContent: content, ContentAccessAudit: audit})
			body := `{"workspaceId":"w","taskId":"turn","reveal":false}`
			if test.reveal {
				body = `{"workspaceId":"w","taskId":"turn","reveal":true}`
			}
			out := httptest.NewRecorder()
			handler.ServeHTTP(out, authenticatedRequest(http.MethodPost, "/api/v1/observability/task-content", []byte(body)))
			if out.Code != test.status {
				t.Fatalf("status=%d want=%d body=%s", out.Code, test.status, out.Body.String())
			}
			if audit.calls != test.audits || content.calls != test.reads {
				t.Fatalf("audits=%d reads=%d", audit.calls, content.calls)
			}
			if audit.calls > 0 && (audit.last.SubjectID != "user-1" || audit.last.TaskID != "turn" || audit.last.WorkspaceID != "w") {
				t.Fatal("audit lost authenticated scope")
			}
		})
	}
}
