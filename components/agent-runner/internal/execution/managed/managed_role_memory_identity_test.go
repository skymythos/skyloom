package managed

import (
	"net/http"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/managedrole"
)

func TestManagedHTTPRequiresFrozenMemoryOnlyForRoleAssetIdentity(t *testing.T) {
	for _, tc := range []struct {
		name, agentID  string
		status, starts int
	}{
		{name: "employee uses independent experience", status: http.StatusAccepted, starts: 1},
		{name: "hub role requires frozen memory", agentID: "hub-role", status: http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request := managedEngineTestRequest()
			request.AgentID, request.MemoryContext = tc.agentID, nil
			engine := &cancellationProbe{}
			handler := NewManagedExecutionHandler(t.TempDir(), "user-1", engine)
			response := managedHTTP(t, handler, http.MethodPost, managedrole.StartPath, request)
			if response.Code != tc.status || engine.starts != tc.starts {
				t.Fatalf("status=%d starts=%d body=%s", response.Code, engine.starts, response.Body.String())
			}
		})
	}
}
