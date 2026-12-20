package capabilityhttp

import (
	"context"
	"errors"
	"net/http"
	"testing"

	skillworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/skill/workspace"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	skillbundle "github.com/SkyMythos-ai/fusion-harness/libraries/platform/capabilitybundle"
)

type failingSkillSave struct {
	fakeSkillWorkspace
	err   error
	calls int
}

func (s *failingSkillSave) Save(context.Context, iam.Principal, skillworkspace.SaveRequest) (skillworkspace.Draft, error) {
	s.calls++
	return skillworkspace.Draft{}, s.err
}

func TestSkillSaveRejectsInvalidCommandsBeforeCallingService(t *testing.T) {
	for _, test := range []struct {
		name, subject, key, body, code string
		status                         int
		unavailable                    bool
	}{
		{name: "anonymous", key: "save", body: `{}`, status: 401, code: "auth.unauthenticated"},
		{name: "missing idempotency", subject: "author", body: `{}`, status: 400, code: "request.idempotency_key_required"},
		{name: "unavailable", subject: "author", key: "save", body: `{}`, status: 503, code: "capability.skill_draft.unavailable", unavailable: true},
		{name: "malformed JSON", subject: "author", key: "save", body: `{"workspaceId":`, status: 400, code: "http.invalid_request"},
		{name: "invalid revision type", subject: "author", key: "save", body: `{"expectedRevision":"latest"}`, status: 400, code: "http.invalid_request"},
	} {
		t.Run(test.name, func(t *testing.T) {
			service := &failingSkillSave{err: errors.New("must not be called")}
			config := Config{}
			if !test.unavailable {
				config.SkillWorkspace = service
			}
			result := serveCapability(New(config), http.MethodPost, "/api/v1/capability/skill-draft-save", test.body, iam.Principal{SubjectID: test.subject}, test.key)
			assertCapabilityEnvelope(t, result, test.status, test.code)
			if service.calls != 0 {
				t.Fatalf("invalid command called Save %d times", service.calls)
			}
		})
	}
}

func TestSkillSaveMapsServiceFailures(t *testing.T) {
	for _, test := range []struct {
		name, code string
		err        error
		status     int
	}{
		{"forbidden", "auth.forbidden", skillworkspace.ErrForbidden, 403},
		{"not found", "capability.skill_draft.not_found", skillworkspace.ErrNotFound, 404},
		{"revision conflict", "capability.skill_draft.revision_conflict", skillworkspace.ErrRevisionConflict, 409},
		{"invalid", "http.invalid_request", skillworkspace.ErrInvalid, 400},
		{"bundle validation", "capability.skill_draft.invalid_bundle", &skillworkspace.BundleValidationError{Issues: []skillbundle.ValidationIssue{{Code: skillbundle.CodeMissingSkill, Path: "SKILL.md", Message: "root SKILL.md is required"}}}, 400},
		{"storage failure", "capability.skill_draft.operation_failed", errors.New("storage unavailable"), 500},
	} {
		t.Run(test.name, func(t *testing.T) {
			service := &failingSkillSave{err: test.err}
			result := serveCapability(New(Config{SkillWorkspace: service}), http.MethodPost, "/api/v1/capability/skill-draft-save", `{"workspaceId":"team","capabilityId":"review","expectedRevision":3}`, iam.Principal{SubjectID: "author"}, "save")
			assertCapabilityEnvelope(t, result, test.status, test.code)
			if service.calls != 1 {
				t.Fatalf("Save calls = %d, want 1", service.calls)
			}
		})
	}
}
