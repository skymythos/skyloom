package remotetask

import (
	"testing"
	"time"

	resource "github.com/SkyMythos-ai/fusion-harness/contracts/skybotpersonal/v1"
)

func TestPersonalTaskNativeCredentialsFreezeRuntimeAndModel(t *testing.T) {
	for _, runtime := range []string{"claude", "qwen", "deepseek"} {
		for _, mode := range []string{"subscription", "api-key"} {
			t.Run(runtime+"-"+mode, func(t *testing.T) {
				m, executor, request := personalFixture(t, newMemoryRecordRepository())
				request.RuntimeID = runtime
				request.ModelRef.Model = resource.NativeModelID(runtime+"-"+mode, "same-model")
				id, err := m.CreatePersonal(t.Context(), request)
				if err != nil {
					t.Fatal(err)
				}
				select {
				case input := <-executor.input:
					if input.Runtime != runtime || input.Model != request.ModelRef.Model || input.Usage != "skybot-task" {
						t.Fatalf("personal execution changed identity: %+v", input)
					}
				case <-time.After(5 * time.Second):
					t.Fatal("personal execution was not dispatched")
				}
				close(executor.finish)
				finished := awaitPersonalSnapshot(t, m, id, TaskCompleted)
				if finished.Model.ProviderID != runtime || finished.PersonalSubscription.RuntimeID != runtime {
					t.Fatalf("personal snapshot lost runtime: %+v", finished)
				}
				request.RuntimeID = "pi"
				if _, err := m.CreatePersonal(t.Context(), request); err == nil {
					t.Fatal("personal model could be routed to another runtime")
				}
			})
		}
	}
}
