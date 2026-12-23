package employee

import (
	"context"
	"net/http"
	"strings"
	"testing"

	domain "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type sharingHandlerFixture struct {
	*directoryFixture
	err          error
	key          string
	copyRequest  domain.CopyRequest
	shareRequest domain.ShareRequest
}

func (f *sharingHandlerFixture) Copy(_ context.Context, _ iam.Principal, key string, request domain.CopyRequest) (domain.View, error) {
	f.key, f.copyRequest = key, request
	return domain.View{Instance: domain.Instance{EmployeeID: "copy", SourceEmployeeID: request.SourceEmployeeID, DisplayName: request.DisplayName}}, f.err
}

func (f *sharingHandlerFixture) Share(_ context.Context, _ iam.Principal, key string, request domain.ShareRequest) (domain.ShareResult, error) {
	f.key, f.shareRequest = key, request
	return domain.ShareResult{AssetID: "asset", ReleaseID: "release", Version: "1.0.0"}, f.err
}

func TestEmployeeCopyAndShareForwardExplicitConfirmation(t *testing.T) {
	fixture := &sharingHandlerFixture{directoryFixture: &directoryFixture{}}
	handler := New(Config{Service: fixture})
	copied := serveCultivation(t, handler, http.MethodPost, "/api/v1/employees/copy", `{"sourceEmployeeId":"source","displayName":"New name","workspaceId":"ws"}`, "copy-key")
	if copied.Code != http.StatusOK || !strings.Contains(copied.Body, `"sourceEmployeeId":"source"`) || fixture.key != "copy-key" || fixture.copyRequest.WorkspaceID != "ws" || fixture.copyRequest.DisplayName != "New name" {
		t.Fatalf("copy contract = %#v request=%#v", copied, fixture.copyRequest)
	}
	shared := serveCultivation(t, handler, http.MethodPost, "/api/v1/employees/share", `{"employeeId":"emp","expectedRevision":7,"scope":"workspace","workspaceId":"ws"}`, "share-key")
	if shared.Code != http.StatusOK || !strings.Contains(shared.Body, `"assetId":"asset"`) || !strings.Contains(shared.Body, `"employeeId":"emp"`) || fixture.key != "share-key" || fixture.shareRequest.ExpectedRevision != 7 || fixture.shareRequest.Scope != "workspace" {
		t.Fatalf("share contract = %#v request=%#v", shared, fixture.shareRequest)
	}
	fixture.err = domain.ErrReadOnly
	failed := serveCultivation(t, handler, http.MethodPost, "/api/v1/employees/share", `{"employeeId":"emp"}`, "failure")
	if failed.Code != http.StatusForbidden || failed.CodeText != "employee.read_only" {
		t.Fatalf("read-only hire = %#v", failed)
	}
	fixture.err = nil
	hidden := serveCultivation(t, handler, http.MethodPost, "/api/v1/employees/share", `{"employeeId":"foreign"}`, "hidden")
	if hidden.Code != http.StatusNotFound || hidden.CodeText != "employee.not_found" {
		t.Fatalf("post-share identity read = %#v", hidden)
	}
}

func TestEmployeeSharingRequiresWiredPortAndValidBody(t *testing.T) {
	for _, action := range []string{"copy", "share"} {
		path := "/api/v1/employees/" + action
		unwired := New(Config{Service: &directoryFixture{}})
		response := serveCultivation(t, unwired, http.MethodPost, path, `{}`, "key")
		if response.Code != http.StatusServiceUnavailable || response.CodeText != "employee.unavailable" {
			t.Fatalf("missing %s port = %#v", action, response)
		}
		fixture := &sharingHandlerFixture{directoryFixture: &directoryFixture{}}
		handler := New(Config{Service: fixture})
		response = serveCultivation(t, handler, http.MethodPost, path, `{"employeeId":`, "key")
		if response.Code != http.StatusBadRequest || fixture.key != "" {
			t.Fatalf("invalid %s reached service = %#v", action, response)
		}
	}
}

type feedbackFailureFixture struct{ *feedbackHandlerFixture }

func (f feedbackFailureFixture) FeedbackList(context.Context, iam.Principal, domain.FeedbackQuery) (domain.FeedbackPage, error) {
	return domain.FeedbackPage{}, domain.ErrForbidden
}

func TestEmployeeFeedbackFailsClosedOnUnavailablePortAndBadScope(t *testing.T) {
	unwired := New(Config{Service: &directoryFixture{}})
	response := serveCultivation(t, unwired, http.MethodPost, "/api/v1/employees/feedback", `{"employeeId":"emp","content":"feedback"}`, "key")
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("unwired feedback submit = %#v", response)
	}
	fixture := feedbackFailureFixture{&feedbackHandlerFixture{directoryFixture: &directoryFixture{}}}
	handler := New(Config{Service: fixture})
	for _, query := range []string{"&size=bad", "&page=-1"} {
		response = serveCultivation(t, handler, http.MethodGet, "/api/v1/employees/feedback/list?employeeId=emp"+query, "", "")
		if response.Code != http.StatusBadRequest {
			t.Fatalf("invalid pagination = %#v", response)
		}
	}
	response = serveCultivation(t, handler, http.MethodGet, "/api/v1/employees/feedback/list?employeeId=emp&workspaceId=ws", "", "")
	if response.Code != http.StatusForbidden || response.CodeText != "auth.forbidden" {
		t.Fatalf("feedback authorization failure = %#v", response)
	}
}
