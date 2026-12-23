package employee

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	domain "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
)

// 各培养命令共用解码与依赖边界，坏请求和未接服务不能伪报成功。
func TestCultivationCommandsRequireValidBodyAndWiredService(t *testing.T) {
	for _, action := range []string{"save", "prepare", "edit", "propose", "verify", "apply"} {
		t.Run(action, func(t *testing.T) {
			path := cultivationPrefix + action
			fixture := &cultivationFixture{}
			handler := New(Config{Service: &directoryFixture{}, Cultivation: fixture})
			good := serveCultivation(t, handler, http.MethodPost, path, `{"employeeId":"emp","expectedRevision":2}`, "key")
			if good.Code != http.StatusOK || !strings.Contains(good.Body, `"employeeId":"emp"`) {
				t.Fatalf("valid command = %#v", good)
			}
			for _, body := range []string{`{"employeeId":`, `{"employeeId":"emp","unexpected":true}`} {
				bad := serveCultivation(t, handler, http.MethodPost, path, body, "key")
				if bad.Code != http.StatusBadRequest || bad.CodeText != "employee.invalid_request" {
					t.Fatalf("invalid body accepted: %#v", bad)
				}
			}
			unwired := New(Config{Service: &directoryFixture{}})
			bad := serveCultivation(t, unwired, http.MethodPost, path, `{"employeeId":"emp"}`, "key")
			if bad.Code != http.StatusServiceUnavailable || bad.CodeText != "cultivation.unavailable" {
				t.Fatalf("unwired command = %#v", bad)
			}
		})
	}
}

func TestCultivationCommandsKeepRevisionAndIdempotencyFailuresDistinct(t *testing.T) {
	cases := []struct {
		err    error
		status int
		code   string
	}{
		{domain.ErrRevisionConflict, 409, "cultivation.employee_conflict"},
		{domain.ErrIdempotencyConflict, 409, "cultivation.conflict"},
		{domain.ErrInvalid, 400, "cultivation.invalid"},
		{errors.New("private dependency detail"), 500, "cultivation.operation_failed"},
	}
	for _, item := range cases {
		handler := New(Config{Service: &directoryFixture{}, Cultivation: &cultivationFixture{err: item.err}})
		got := serveCultivation(t, handler, http.MethodPost, cultivationPrefix+"apply", `{"employeeId":"emp"}`, "key")
		if got.Code != item.status || got.CodeText != item.code || strings.Contains(got.Body, "private dependency detail") {
			t.Fatalf("failure mapping = %#v", got)
		}
	}
}
