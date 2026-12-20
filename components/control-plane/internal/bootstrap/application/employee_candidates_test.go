package application

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	employeehttp "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/employee"
)

// 真实存储、就绪检查和准备端口组合复现共享定义导致候选目录 403 的路径。
func TestPostgresEmployeeCandidatesKeepSharedDefinitionsOutOfExecution(t *testing.T) {
	t.Parallel()
	f := newEmployeeProfileFixture(t)
	scope := f.request.ExecutionScope
	shared, err := f.directory.Save(t.Context(), profilePrincipal("bob"), "shared", employee.SaveRequest{
		DisplayName: "共享定义", Configuration: employee.Configuration{Instructions: "共享职责"}, ExecutionScope: scope,
	})
	if err != nil {
		t.Fatal(err)
	}
	handler := employeehttp.New(employeehttp.Config{Service: f.directory})
	items := queryEmployeeCandidates(t, handler, f.principal, "ws")
	if items == nil || len(items) != 0 {
		t.Fatalf("shared-only candidates = %#v", items)
	}
	hired, err := f.directory.Hire(t.Context(), f.principal, "hire", f.request)
	if err != nil {
		t.Fatal(err)
	}
	items = queryEmployeeCandidates(t, handler, f.principal, "ws")
	if len(items) != 1 || items[0].EmployeeID != hired.EmployeeID || items[0].OwnerUserID != f.principal.SubjectID || items[0].Readiness.State != employee.Ready {
		t.Fatalf("owned candidates = %#v", items)
	}
	visible, err := f.directory.Get(t.Context(), f.principal, shared.EmployeeID, scope)
	if err != nil || visible.OwnerUserID != "bob" || !visible.CanMaintain {
		t.Fatalf("shared definition visibility changed = %#v, %v", visible, err)
	}
	if _, err = f.directory.PrepareExecution(t.Context(), f.principal, shared.EmployeeID, scope); !errors.Is(err, employee.ErrForbidden) {
		t.Fatalf("foreign preparation = %v", err)
	}
	var profiles int
	if err = f.pool.QueryRow(t.Context(), `SELECT count(*) FROM role_use_profiles WHERE employee_id=$1`, shared.EmployeeID).Scan(&profiles); err != nil || profiles != 0 {
		t.Fatalf("foreign execution profiles = %d, %v", profiles, err)
	}
}

func queryEmployeeCandidates(t *testing.T, handler http.Handler, principal identity.Principal, workspace string) []employee.View {
	t.Helper()
	request := httptest.NewRequest(http.MethodGet, "/api/v1/employees/candidates?workspaceId="+workspace, nil)
	request = request.WithContext(identity.WithPrincipal(request.Context(), principal))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("candidates HTTP status = %d, body = %s", response.Code, response.Body.String())
	}
	var envelope struct {
		Code string          `json:"code"`
		Data []employee.View `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	if envelope.Code != "ok" {
		t.Fatalf("candidates HTTP status = %d, body = %s", response.Code, response.Body.String())
	}
	return envelope.Data
}
