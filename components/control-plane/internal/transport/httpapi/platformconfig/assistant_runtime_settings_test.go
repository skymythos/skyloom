package platformconfighttp

import (
	"encoding/json"
	"net/http"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
)

func TestAssistantRuntimeSettingsEndpoints(t *testing.T) {
	t.Parallel()
	const getRoute = "/api/v1/assistant-runtime-settings/get"
	const saveRoute = "/api/v1/assistant-runtime-settings/save"

	repo := chattest.NewMemoryRepository()
	service, err := workspaceagent.NewRuntimeSettingsService(repo)
	if err != nil {
		t.Fatalf("NewRuntimeSettingsService(): %v", err)
	}
	handler := New(Config{AssistantRuntimeSettings: service})

	admin := iam.Principal{SubjectID: "admin-1", Status: iam.UserActive, PlatformRole: iam.PlatformRoleAdmin}
	member := iam.Principal{SubjectID: "member-1", Status: iam.UserActive, PlatformRole: iam.PlatformRoleMember}

	assertEnvelope(t, serve(handler, http.MethodGet, getRoute, "", member, ""), http.StatusForbidden, "auth.forbidden")
	assertEnvelope(t, serve(handler, http.MethodPost, saveRoute, `{"turnTimeoutMinutes":20,"expectedRevision":0}`, member, "k-member"), http.StatusForbidden, "auth.forbidden")

	res := serve(handler, http.MethodGet, getRoute, "", admin, "")
	assertEnvelope(t, res, http.StatusOK, "ok")
	var got struct {
		Data workspaceagent.RuntimeSettings `json:"data"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode get: %v", err)
	}
	if got.Data.TurnTimeoutMinutes != 15 || got.Data.DefaultMinutes != 15 || got.Data.MinMinutes != 1 || got.Data.MaxMinutes != 60 || got.Data.Revision != 0 {
		t.Fatalf("default data = %+v", got.Data)
	}

	assertEnvelope(t, serve(handler, http.MethodPost, saveRoute, `{"turnTimeoutMinutes":0,"expectedRevision":0}`, admin, "k-low"), http.StatusBadRequest, "http.invalid_request")
	assertEnvelope(t, serve(handler, http.MethodPost, saveRoute, `{"turnTimeoutMinutes":61,"expectedRevision":0}`, admin, "k-high"), http.StatusBadRequest, "http.invalid_request")

	res = serve(handler, http.MethodPost, saveRoute, `{"turnTimeoutMinutes":25,"expectedRevision":0}`, admin, "k-save")
	assertEnvelope(t, res, http.StatusOK, "ok")
	if err := json.Unmarshal(res.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode save: %v", err)
	}
	if got.Data.TurnTimeoutMinutes != 25 || got.Data.Revision != 1 {
		t.Fatalf("saved data = %+v", got.Data)
	}

	assertEnvelope(t, serve(handler, http.MethodPost, saveRoute, `{"turnTimeoutMinutes":30,"expectedRevision":0}`, admin, "k-conflict"), http.StatusConflict, "assistant_runtime_settings.revision_conflict")

	res = serve(handler, http.MethodPost, saveRoute, `{"turnTimeoutMinutes":25,"smartApprovalModel":{"gatewayId":"gw-fast","model":"haiku"},"expectedRevision":1}`, admin, "k-smart")
	assertEnvelope(t, res, http.StatusOK, "ok")
	if err := json.Unmarshal(res.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode save smartApprovalModel: %v", err)
	}
	if got.Data.SmartApprovalModel == nil || got.Data.SmartApprovalModel.GatewayID != "gw-fast" || got.Data.SmartApprovalModel.Model != "haiku" || got.Data.Revision != 2 {
		t.Fatalf("saved smartApprovalModel = %+v", got.Data)
	}

	res = serve(handler, http.MethodPost, saveRoute, `{"turnTimeoutMinutes":25,"smartApprovalModel":null,"expectedRevision":2}`, admin, "k-clear")
	assertEnvelope(t, res, http.StatusOK, "ok")
	var cleared struct {
		Data workspaceagent.RuntimeSettings `json:"data"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &cleared); err != nil {
		t.Fatalf("decode clear smartApprovalModel: %v", err)
	}
	if cleared.Data.SmartApprovalModel != nil || cleared.Data.Revision != 3 {
		t.Fatalf("cleared smartApprovalModel = %+v", cleared.Data)
	}
}
