package taskruntime

import (
	"context"
	"encoding/json"
	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"net/http/httptest"
	"strings"
	"testing"
)

type recoveryAPI struct {
	input taskcontract.ResumeStageInput
	reads int
}

func (s *recoveryAPI) ResumeStage(_ context.Context, input taskcontract.ResumeStageInput) error {
	s.input = input
	return nil
}
func (s *recoveryAPI) RestartStage(ctx context.Context, input taskcontract.ResumeStageInput) error {
	return s.ResumeStage(ctx, input)
}
func (s *recoveryAPI) RecoveryStatus(_ context.Context, workspace, task, key string) (taskcontract.RecoveryOperation, error) {
	s.reads++
	return taskcontract.RecoveryOperation{CommandID: key, TaskID: task, Status: "pending", ExpectedGeneration: 1}, nil
}
func TestRecoveryTransportReturnsQueryableCommandAndPreservesActor(t *testing.T) {
	for _, path := range []string{"resume", "restart"} {
		for _, key := range []string{"client-key", ""} {
			t.Run(path+key, func(t *testing.T) {
				backend := &recoveryAPI{}
				h := New(Services{Tasks: taskcontract.Application{StageResume: backend, StageRestart: backend, RecoveryCommands: backend}})
				p := iam.Principal{SubjectID: "operator", WorkspaceIDs: []string{"w"}}
				body := `{"workspaceId":"w","taskId":"task","workNodeId":"node"}`
				if path == "resume" {
					body = `{"workspaceId":"w","taskId":"task","workNodeId":"node","expectedExecutionGeneration":4,"expectedAttempt":2,"expectedSessionId":"","expectedRuntimeGeneration":3}`
				}
				r := httptest.NewRequest("POST", "/api/v1/worknode/"+path, strings.NewReader(body))
				r.Header.Set("Content-Type", "application/json")
				r.Header.Set("Idempotency-Key", key)
				r = r.WithContext(iam.WithPrincipal(r.Context(), p))
				w := httptest.NewRecorder()
				h.ServeHTTP(w, r)
				var response struct {
					Data struct {
						Accepted  bool   `json:"accepted"`
						CommandID string `json:"commandId"`
					}
				}
				if json.Unmarshal(w.Body.Bytes(), &response) != nil || w.Code != 202 || !response.Data.Accepted || response.Data.CommandID == "" || backend.input.CommandID != response.Data.CommandID || backend.input.CreatedByUserID != "operator" {
					t.Fatalf("acceptance: %d %s input=%#v", w.Code, w.Body, backend.input)
				}
				if key != "" && response.Data.CommandID != key {
					t.Fatal("client key changed")
				}
				if path == "resume" && (backend.input.ExpectedExecutionGeneration != 4 || backend.input.ExpectedAttempt != 2 || backend.input.ExpectedSessionID != "" || backend.input.ExpectedRuntimeGeneration != 3) {
					t.Fatalf("resume scope was not preserved: %#v", backend.input)
				}
				r = httptest.NewRequest("GET", "/api/v1/task/recovery-get?workspaceId=w&taskId=task&commandId="+response.Data.CommandID, nil)
				r = r.WithContext(iam.WithPrincipal(r.Context(), p))
				w = httptest.NewRecorder()
				h.ServeHTTP(w, r)
				if w.Code != 200 || !strings.Contains(w.Body.String(), `"status":"pending"`) {
					t.Fatalf("query: %d %s", w.Code, w.Body)
				}
				r = httptest.NewRequest("GET", "/api/v1/task/recovery-get?workspaceId=other&taskId=task&commandId=x", nil)
				r = r.WithContext(iam.WithPrincipal(r.Context(), p))
				w = httptest.NewRecorder()
				h.ServeHTTP(w, r)
				if w.Code != 403 || backend.reads != 1 {
					t.Fatalf("cross workspace query: %d reads=%d", w.Code, backend.reads)
				}
			})
		}
	}
}
