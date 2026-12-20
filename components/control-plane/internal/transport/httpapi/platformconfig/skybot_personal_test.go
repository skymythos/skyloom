package platformconfighttp

import (
	"context"
	"net/http"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/skybotpersonal"
)

func TestSkybotPersonalSettingsHTTP(t *testing.T) {
	const getRoute = "/api/v1/skybot-personal-runner-settings/get"
	const saveRoute = "/api/v1/skybot-personal-runner-settings/save"
	const enable = `{"enabled":true,"expectedRevision":0}`
	admin := iam.Principal{SubjectID: "admin", PlatformRole: iam.PlatformRoleAdmin, Status: iam.UserActive}
	store := &memorySkybotPersonalSettings{}
	handler := New(Config{SkybotPersonal: store})
	operations := iam.Principal{SubjectID: "ops", PlatformRole: iam.PlatformRoleOperations, Status: iam.UserActive}
	assertEnvelope(t, serve(handler, http.MethodGet, getRoute, "", operations, ""), http.StatusForbidden, "auth.forbidden")
	assertEnvelope(t, serve(handler, http.MethodPost, saveRoute, enable, operations, "op"), http.StatusForbidden, "auth.forbidden")
	assertEnvelope(t, serve(handler, http.MethodGet, getRoute, "", admin, ""), http.StatusOK, "ok")
	assertEnvelope(t, serve(handler, http.MethodGet, getRoute+"?extra=1", "", admin, ""), http.StatusBadRequest, "http.invalid_request")
	assertEnvelope(t, serve(handler, http.MethodPost, saveRoute, enable, admin, ""), http.StatusBadRequest, "request.idempotency_key_required")
	assertEnvelope(t, serve(handler, http.MethodPost, saveRoute, `{"enabled":false}`, admin, "missing-revision"), http.StatusBadRequest, "http.invalid_request")
	assertEnvelope(t, serve(handler, http.MethodPost, saveRoute, enable, admin, "enable"), http.StatusOK, "ok")
	assertEnvelope(t, serve(handler, http.MethodPost, saveRoute, enable, admin, "stale"), http.StatusConflict, "skybot_personal_runner.revision_conflict")
	if !store.settings.Enabled || store.settings.Revision != 1 {
		t.Fatalf("unexpected saved settings: %+v", store.settings)
	}
}

type memorySkybotPersonalSettings struct{ settings skybotpersonal.Settings }

func (m *memorySkybotPersonalSettings) PlatformSettings(context.Context) (skybotpersonal.Settings, error) {
	return m.settings, nil
}

func (m *memorySkybotPersonalSettings) SavePlatformSettings(_ context.Context, enabled bool, expectedRevision uint64) (skybotpersonal.Settings, error) {
	if m.settings.Revision != expectedRevision {
		return skybotpersonal.Settings{}, skybotpersonal.ErrConflict
	}
	m.settings = skybotpersonal.Settings{Enabled: enabled, Revision: expectedRevision + 1}
	return m.settings, nil
}
