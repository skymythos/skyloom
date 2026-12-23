package capabilityhttp

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	skillworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/skill/workspace"
)

func TestSkillDraftFailureMapsRegistryErrors(t *testing.T) {
	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
	}{
		{name: "version exists", err: capabilityregistry.ErrVersionExists, wantStatus: http.StatusConflict, wantCode: "capability.version_exists"},
		{name: "registry revision conflict", err: capabilityregistry.ErrRevisionConflict, wantStatus: http.StatusConflict, wantCode: "capability.skill_draft.revision_conflict"},
		{name: "registry forbidden", err: capabilityregistry.ErrForbidden, wantStatus: http.StatusForbidden, wantCode: "auth.forbidden"},
		{name: "registry not found", err: capabilityregistry.ErrNotFound, wantStatus: http.StatusNotFound, wantCode: "capability.skill_draft.not_found"},
		{name: "registry invalid", err: capabilityregistry.ErrInvalid, wantStatus: http.StatusBadRequest, wantCode: "http.invalid_request"},
		{name: "draft revision conflict", err: skillworkspace.ErrRevisionConflict, wantStatus: http.StatusConflict, wantCode: "capability.skill_draft.revision_conflict"},
	}
	handler := &Handler{}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodPost, "/api/v1/capability/skill-draft-publish", nil)
			skillDraftFailure(handler, recorder, request, tc.err)
			if recorder.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d (body=%s)", recorder.Code, tc.wantStatus, recorder.Body.String())
			}
			var body struct {
				Code string `json:"code"`
			}
			if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
				t.Fatalf("decode body: %v", err)
			}
			if body.Code != tc.wantCode {
				t.Fatalf("code = %q, want %q", body.Code, tc.wantCode)
			}
		})
	}
}
