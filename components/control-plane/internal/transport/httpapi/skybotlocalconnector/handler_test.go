package skybotlocalconnector

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	lc "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/localconnector"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/localconnectortest"
)

func withHuman(req *http.Request, userID string) *http.Request {
	return req.WithContext(iam.WithPrincipal(req.Context(), iam.Principal{SubjectID: userID}))
}

func jsonPost(target, body string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	return req
}

func TestHandlerLifecycleAndMutualExclusion(t *testing.T) {
	tier := lc.TierCompanion
	svc := lc.NewService(localconnectortest.NewMemoryRepository(), lc.NewHub(), func(context.Context, string) (string, error) {
		return tier, nil
	})
	h := New(svc, nil, "internal-secret")

	unauthStatus := httptest.NewRecorder()
	h.Status(unauthStatus, httptest.NewRequest(http.MethodGet, "/api/v1/skybot/local-connector/status", nil))
	if unauthStatus.Code != http.StatusUnauthorized {
		t.Fatalf("unauth Status = %d, want 401", unauthStatus.Code)
	}

	rec := httptest.NewRecorder()
	h.Status(rec, withHuman(httptest.NewRequest(http.MethodGet, "/api/v1/skybot/local-connector/status", nil), "u1"))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"state":"unpaired"`) {
		t.Fatalf("Status = %d %s", rec.Code, rec.Body.String())
	}

	pairRec := httptest.NewRecorder()
	h.Pair(pairRec, withHuman(jsonPost("/api/v1/skybot/local-connector/pair", `{}`), "u1"))
	if pairRec.Code != http.StatusCreated {
		t.Fatalf("Pair = %d %s", pairRec.Code, pairRec.Body.String())
	}
	var pairEnv struct {
		Data lc.PairingCode `json:"data"`
	}
	if err := json.Unmarshal(pairRec.Body.Bytes(), &pairEnv); err != nil || pairEnv.Data.Code == "" {
		t.Fatalf("decode pair response = %v, %s", err, pairRec.Body.String())
	}

	exchRec := httptest.NewRecorder()
	exchBody := `{"code":"` + pairEnv.Data.Code + `","deviceId":"dev-1","deviceName":"MacBook","os":"darwin","arch":"arm64","version":"0.1.0"}`
	h.DeviceExchange(exchRec, jsonPost("/api/v1/skybot/local-connector/device/exchange", exchBody))
	if exchRec.Code != http.StatusCreated || !strings.Contains(exchRec.Body.String(), `"tunnelPath":"/connector/v1/tunnel"`) {
		t.Fatalf("DeviceExchange = %d %s", exchRec.Code, exchRec.Body.String())
	}

	saveRec := httptest.NewRecorder()
	h.SaveWorkspaces(saveRec, withHuman(jsonPost("/api/v1/skybot/local-connector/workspaces", `{"expectedRevision":1,"directories":[{"path":"~/Github/app"}]}`), "u1"))
	if saveRec.Code != http.StatusOK || !strings.Contains(saveRec.Body.String(), `~/Github/app`) {
		t.Fatalf("SaveWorkspaces = %d %s", saveRec.Code, saveRec.Body.String())
	}

	badSave := httptest.NewRecorder()
	h.SaveWorkspaces(badSave, withHuman(jsonPost("/api/v1/skybot/local-connector/workspaces", `{"expectedRevision":2,"directories":[{"path":"~/.ssh"}]}`), "u1"))
	if badSave.Code != http.StatusBadRequest {
		t.Fatalf("redline SaveWorkspaces = %d, want 400", badSave.Code)
	}

	pickOffline := httptest.NewRecorder()
	h.PickDirectory(pickOffline, withHuman(jsonPost("/api/v1/skybot/local-connector/directories/pick", `{"prompt":"pick"}`), "u1"))
	if pickOffline.Code != http.StatusServiceUnavailable {
		t.Fatalf("offline PickDirectory = %d, want 503", pickOffline.Code)
	}

	browseOffline := httptest.NewRecorder()
	h.BrowseDirectories(browseOffline, withHuman(httptest.NewRequest(http.MethodGet, "/api/v1/skybot/local-connector/directories/browse?path=~", nil), "u1"))
	if browseOffline.Code != http.StatusServiceUnavailable {
		t.Fatalf("offline BrowseDirectories = %d, want 503", browseOffline.Code)
	}

	unpairRec := httptest.NewRecorder()
	h.Unpair(unpairRec, withHuman(jsonPost("/api/v1/skybot/local-connector/unpair", `{}`), "u1"))
	if unpairRec.Code != http.StatusOK {
		t.Fatalf("Unpair = %d, %s", unpairRec.Code, unpairRec.Body.String())
	}

	unauthRelay := httptest.NewRecorder()
	h.InternalRelayRPC(unauthRelay, jsonPost("/internal/v1/local-connector/rpc", `{}`))
	if unauthRelay.Code != http.StatusUnauthorized {
		t.Fatalf("unauth InternalRelayRPC = %d, want 401", unauthRelay.Code)
	}

	authRelay := jsonPost("/internal/v1/local-connector/rpc", `{"userId":"u1","method":"fs.read","params":{"path":"README.md"}}`)
	authRelay.Header.Set("Authorization", "Bearer internal-secret")
	relayOffline := httptest.NewRecorder()
	h.InternalRelayRPC(relayOffline, authRelay)
	if relayOffline.Code != http.StatusServiceUnavailable {
		t.Fatalf("offline authorized InternalRelayRPC = %d, want 503", relayOffline.Code)
	}

	tier = lc.TierWorkstation
	conflictRec := httptest.NewRecorder()
	h.Pair(conflictRec, withHuman(jsonPost("/api/v1/skybot/local-connector/pair", `{}`), "u1"))
	if conflictRec.Code != http.StatusConflict {
		t.Fatalf("workstation Pair = %d, want 409", conflictRec.Code)
	}
}

func TestHandlerImportStagingEndpoints(t *testing.T) {
	tier := lc.TierCompanion
	svc := lc.NewService(localconnectortest.NewMemoryRepository(), lc.NewHub(), func(context.Context, string) (string, error) {
		return tier, nil
	})
	h := New(svc, nil, "internal-secret")

	// Pair & exchange to obtain a device bearer token.
	pairRec := httptest.NewRecorder()
	h.Pair(pairRec, withHuman(jsonPost("/api/v1/skybot/local-connector/pair", `{}`), "u-stg"))
	var pairEnv struct {
		Data lc.PairingCode `json:"data"`
	}
	if err := json.Unmarshal(pairRec.Body.Bytes(), &pairEnv); err != nil {
		t.Fatal(err)
	}
	exchRec := httptest.NewRecorder()
	h.DeviceExchange(exchRec, jsonPost("/api/v1/skybot/local-connector/device/exchange", `{"code":"`+pairEnv.Data.Code+`","deviceId":"dev-stg","deviceName":"DevMac","os":"darwin","arch":"arm64","version":"0.1.0"}`))
	var exchEnv struct {
		Data lc.ExchangeResult `json:"data"`
	}
	if err := json.Unmarshal(exchRec.Body.Bytes(), &exchEnv); err != nil {
		t.Fatal(err)
	}

	// Browser unauth returns 401.
	unauthGet := httptest.NewRecorder()
	h.GetImportStaging(unauthGet, httptest.NewRequest(http.MethodGet, "/api/v1/skybot/local-connector/import-staging", nil))
	if unauthGet.Code != http.StatusUnauthorized {
		t.Fatalf("unauth GetImportStaging = %d, want 401", unauthGet.Code)
	}

	// Initial empty state.
	emptyRec := httptest.NewRecorder()
	h.GetImportStaging(emptyRec, withHuman(httptest.NewRequest(http.MethodGet, "/api/v1/skybot/local-connector/import-staging", nil), "u-stg"))
	if emptyRec.Code != http.StatusOK || !strings.Contains(emptyRec.Body.String(), `"available":false`) {
		t.Fatalf("empty GetImportStaging = %d %s", emptyRec.Code, emptyRec.Body.String())
	}

	validBody := `{"deviceName":"MyMac","manifest":{"schemaVersion":1,"items":[{"id":"` + strings.Repeat("a", 64) + `","kind":"instructions","source":"codex","sources":["codex"],"name":"AGENTS.md","scope":"project","projectName":"demo","projectPath":"/tmp/demo","text":"rule"}]}}`

	// Unauthenticated device push returns 401.
	unauthPush := httptest.NewRecorder()
	h.StageDeviceImport(unauthPush, jsonPost("/api/v1/skybot/local-connector/device/import-staging", validBody))
	if unauthPush.Code != http.StatusUnauthorized {
		t.Fatalf("unauth StageDeviceImport = %d, want 401", unauthPush.Code)
	}

	// Unknown field or invalid kind returns 400.
	badUnknown := jsonPost("/api/v1/skybot/local-connector/device/import-staging", `{"unknown":1,"manifest":{"schemaVersion":1,"items":[]}}`)
	badUnknown.Header.Set("Authorization", "Bearer "+exchEnv.Data.Token)
	badRec := httptest.NewRecorder()
	h.StageDeviceImport(badRec, badUnknown)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("unknown field StageDeviceImport = %d, want 400", badRec.Code)
	}

	// Valid device push returns 201.
	pushReq := jsonPost("/api/v1/skybot/local-connector/device/import-staging", validBody)
	pushReq.Header.Set("Authorization", "Bearer "+exchEnv.Data.Token)
	pushRec := httptest.NewRecorder()
	h.StageDeviceImport(pushRec, pushReq)
	if pushRec.Code != http.StatusCreated || !strings.Contains(pushRec.Body.String(), `"itemCount":1`) || !strings.Contains(pushRec.Body.String(), `"deviceName":"MyMac"`) {
		t.Fatalf("StageDeviceImport = %d %s", pushRec.Code, pushRec.Body.String())
	}

	// Browser GET returns available:true and manifest.
	getRec := httptest.NewRecorder()
	h.GetImportStaging(getRec, withHuman(httptest.NewRequest(http.MethodGet, "/api/v1/skybot/local-connector/import-staging", nil), "u-stg"))
	if getRec.Code != http.StatusOK || !strings.Contains(getRec.Body.String(), `"available":true`) || !strings.Contains(getRec.Body.String(), `"projectName":"demo"`) {
		t.Fatalf("GetImportStaging = %d %s", getRec.Code, getRec.Body.String())
	}

	// Browser POST clear clears staging.
	clearRec := httptest.NewRecorder()
	h.ClearImportStaging(clearRec, withHuman(jsonPost("/api/v1/skybot/local-connector/import-staging/clear", `{}`), "u-stg"))
	if clearRec.Code != http.StatusOK || !strings.Contains(clearRec.Body.String(), `"cleared":true`) {
		t.Fatalf("ClearImportStaging = %d %s", clearRec.Code, clearRec.Body.String())
	}
	afterClear := httptest.NewRecorder()
	h.GetImportStaging(afterClear, withHuman(httptest.NewRequest(http.MethodGet, "/api/v1/skybot/local-connector/import-staging", nil), "u-stg"))
	if afterClear.Code != http.StatusOK || !strings.Contains(afterClear.Body.String(), `"available":false`) {
		t.Fatalf("afterClear GetImportStaging = %d %s", afterClear.Code, afterClear.Body.String())
	}

	// Workstation tier returns 409 on device staging.
	tier = lc.TierWorkstation
	wsReq := jsonPost("/api/v1/skybot/local-connector/device/import-staging", validBody)
	wsReq.Header.Set("Authorization", "Bearer "+exchEnv.Data.Token)
	wsRec := httptest.NewRecorder()
	h.StageDeviceImport(wsRec, wsReq)
	if wsRec.Code != http.StatusConflict {
		t.Fatalf("workstation StageDeviceImport = %d, want 409", wsRec.Code)
	}

	// Session item validation: valid session succeeds, empty messages rejected.
	tier = lc.TierCompanion
	sessionValid := `{"deviceName":"MyMac","manifest":{"schemaVersion":1,"items":[{"id":"` + strings.Repeat("b", 64) + `","kind":"session","source":"claude","name":"排查构建","scope":"global","session":{"sessionId":"s-1","title":"排查构建","messageCount":2,"messages":[{"role":"user","text":"hello"},{"role":"assistant","text":"world"}]}}]}}`
	sPush := jsonPost("/api/v1/skybot/local-connector/device/import-staging", sessionValid)
	sPush.Header.Set("Authorization", "Bearer "+exchEnv.Data.Token)
	sRec := httptest.NewRecorder()
	h.StageDeviceImport(sRec, sPush)
	if sRec.Code != http.StatusCreated {
		t.Fatalf("valid session StageDeviceImport = %d %s", sRec.Code, sRec.Body.String())
	}
	sessionInvalid := `{"deviceName":"MyMac","manifest":{"schemaVersion":1,"items":[{"id":"` + strings.Repeat("c", 64) + `","kind":"session","source":"claude","name":"空会话","session":{"messageCount":0,"messages":[]}}]}}`
	sBad := jsonPost("/api/v1/skybot/local-connector/device/import-staging", sessionInvalid)
	sBad.Header.Set("Authorization", "Bearer "+exchEnv.Data.Token)
	sBadRec := httptest.NewRecorder()
	h.StageDeviceImport(sBadRec, sBad)
	if sBadRec.Code != http.StatusBadRequest {
		t.Fatalf("empty session StageDeviceImport = %d, want 400", sBadRec.Code)
	}
}

func TestHandlerWorkspaceAndIDEAndBrowserEndpoints(t *testing.T) {
	tier := lc.TierCompanion
	svc := lc.NewService(localconnectortest.NewMemoryRepository(), lc.NewHub(), func(context.Context, string) (string, error) {
		return tier, nil
	})
	h := New(svc, nil, "internal-secret")

	// Unauthenticated requests return 401.
	for _, fn := range []func(http.ResponseWriter, *http.Request){
		h.ListWorkspaceFiles, h.ReadWorkspaceFile, h.MutateWorkspaceFile,
		h.WorkspaceGitChanges, h.WorkspaceGitDiff, h.ListWorkspaceJobs, h.OpenWorkspaceIDE,
		h.OpenBrowserURL, h.ConfigureBrowser,
	} {
		rec := httptest.NewRecorder()
		fn(rec, httptest.NewRequest(http.MethodPost, "/api/v1/skybot/local-connector/workspace/files", strings.NewReader(`{}`)))
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d", rec.Code)
		}
	}

	// Offline/unpaired returns 503 for paired operations and 400 for invalid requests.
	badBrowserCfg := httptest.NewRecorder()
	h.ConfigureBrowser(badBrowserCfg, withHuman(jsonPost("/api/v1/skybot/local-connector/browser/config", `{"mode":"bad"}`), "u-ws"))
	if badBrowserCfg.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid browser mode, got %d", badBrowserCfg.Code)
	}

	badBrowserOpen := httptest.NewRecorder()
	h.OpenBrowserURL(badBrowserOpen, withHuman(jsonPost("/api/v1/skybot/local-connector/browser/open", `{"url":"file:///etc/passwd"}`), "u-ws"))
	if badBrowserOpen.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unsafe url, got %d", badBrowserOpen.Code)
	}

	badTargetIDE := httptest.NewRecorder()
	h.OpenWorkspaceIDE(badTargetIDE, withHuman(jsonPost("/api/v1/skybot/local-connector/ide/open", `{"directoryId":"ws-1","target":"unknown"}`), "u-ws"))
	if badTargetIDE.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid ide target, got %d", badTargetIDE.Code)
	}

	offlineOpenIDE := httptest.NewRecorder()
	h.OpenWorkspaceIDE(offlineOpenIDE, withHuman(jsonPost("/api/v1/skybot/local-connector/ide/open", `{"directoryId":"ws-1","target":"desktop"}`), "u-ws"))
	if offlineOpenIDE.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when unpaired/offline, got %d", offlineOpenIDE.Code)
	}
}

func TestHandlerListWorkspaceJobs(t *testing.T) {
	tier := lc.TierCompanion
	repo := localconnectortest.NewMemoryRepository()
	svc := lc.NewService(repo, lc.NewHub(), func(context.Context, string) (string, error) {
		return tier, nil
	})
	h := New(svc, nil, "internal-secret")

	// Pre-populate jobs directly in repo to test HTTP query filters & validation.
	pairRec := httptest.NewRecorder()
	h.Pair(pairRec, withHuman(jsonPost("/api/v1/skybot/local-connector/pair", `{}`), "u-jobs"))
	if pairRec.Code != http.StatusCreated {
		t.Fatalf("Pair = %d %s", pairRec.Code, pairRec.Body.String())
	}
	var pairEnv struct {
		Data lc.PairingCode `json:"data"`
	}
	if err := json.Unmarshal(pairRec.Body.Bytes(), &pairEnv); err != nil {
		t.Fatal(err)
	}
	exchRec := httptest.NewRecorder()
	h.DeviceExchange(exchRec, jsonPost("/api/v1/skybot/local-connector/device/exchange", `{"code":"`+pairEnv.Data.Code+`","deviceId":"dev-jobs"}`))
	if exchRec.Code != http.StatusCreated {
		t.Fatalf("DeviceExchange = %d %s", exchRec.Code, exchRec.Body.String())
	}
	saveRec := httptest.NewRecorder()
	h.SaveWorkspaces(saveRec, withHuman(jsonPost("/api/v1/skybot/local-connector/workspaces", `{"expectedRevision":1,"directories":[{"id":"dir-loop","path":"/tmp/loop","label":"Loop"}]}`), "u-jobs"))
	if saveRec.Code != http.StatusOK {
		t.Fatalf("SaveWorkspaces = %d %s", saveRec.Code, saveRec.Body.String())
	}

	okRec := httptest.NewRecorder()
	h.ListWorkspaceJobs(okRec, withHuman(httptest.NewRequest(http.MethodGet, "/api/v1/skybot/local-connector/workspace/jobs?directoryId=dir-loop&limit=10", nil), "u-jobs"))
	if okRec.Code != http.StatusOK || !strings.Contains(okRec.Body.String(), `"jobs":[]`) {
		t.Fatalf("ListWorkspaceJobs = %d %s", okRec.Code, okRec.Body.String())
	}

	badLimit := httptest.NewRecorder()
	h.ListWorkspaceJobs(badLimit, withHuman(httptest.NewRequest(http.MethodGet, "/api/v1/skybot/local-connector/workspace/jobs?limit=999", nil), "u-jobs"))
	if badLimit.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on invalid limit, got %d %s", badLimit.Code, badLimit.Body.String())
	}
}
