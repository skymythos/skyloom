package application

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	appskybot "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/skybot"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func TestSkybotScheduleBrowserRoutesCRUDAndValidation(t *testing.T) {
	stack := assembleSmokeStack(t)
	session := skyBotPersonalAdminSession(t, stack)
	service := stack.rt.foundation.identity.service
	browser := identity.NewSessionAuthenticator(service)
	const origin = "https://fusion.example.test"
	resolve := httptest.NewRequest(http.MethodGet, origin+"/", nil)
	resolve.AddCookie(session)
	owner, ok := browser.AuthenticateRequest(t.Context(), resolve)
	if !ok {
		t.Fatal("could not resolve browser session")
	}
	workspaces, err := service.ListWorkspaces(t.Context(), owner)
	if err != nil || len(workspaces) != 1 {
		t.Fatalf("list workspaces: %+v, %v", workspaces, err)
	}

	store := chattest.NewMemoryScheduleStore()
	mux := http.NewServeMux()
	appskybot.RegisterScheduleRoutes(mux, store, nil, nil, browser)
	base := "/api/v1/workspaces/" + workspaces[0].ID + "/skybot/schedules"

	send := func(method, target string, body any) *httptest.ResponseRecorder {
		var reader *bytes.Reader
		if body != nil {
			raw, _ := json.Marshal(body)
			reader = bytes.NewReader(raw)
		} else {
			reader = bytes.NewReader(nil)
		}
		req := httptest.NewRequest(method, origin+target, reader)
		req.AddCookie(session)
		req.Header.Set("Origin", origin)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	// 1. 拒绝本地机器目标与个人订阅高频（5 分钟）规则
	if res := send(http.MethodPost, base, workspaceagent.SkybotScheduleInput{
		Name: "bad-local", CronExpr: "0 * * * *", Timezone: "UTC", Prompt: "hi", MachineID: "m1", Enabled: true,
	}); res.Code != http.StatusBadRequest {
		t.Fatalf("local machine accepted: %d", res.Code)
	}
	if res := send(http.MethodPost, base, workspaceagent.SkybotScheduleInput{
		Name: "bad-fast-sub", CronExpr: "*/5 * * * *", Timezone: "UTC", Prompt: "hi",
		ModelGatewayID: native.QwenSubscriptionGatewayID, ModelID: "qwen-plus", Enabled: true,
	}); res.Code != http.StatusBadRequest {
		t.Fatalf("fast subscription interval accepted: %d", res.Code)
	}

	// 2. 正常创建、列表、手动触发、查运行记录、更新与删除
	createdRes := send(http.MethodPost, base, workspaceagent.SkybotScheduleInput{
		Name: "morning-brief", CronExpr: "0 9 * * *", Timezone: "Asia/Shanghai", Prompt: "summarize", Enabled: true,
	})
	if createdRes.Code != http.StatusOK {
		t.Fatalf("create schedule = %d: %s", createdRes.Code, createdRes.Body.String())
	}
	var env struct {
		Data workspaceagent.SkybotSchedule `json:"data"`
	}
	if err = json.Unmarshal(createdRes.Body.Bytes(), &env); err != nil || env.Data.ID == "" || env.Data.CaptureMemory {
		t.Fatalf("decode created schedule: (%+v, %v)", env.Data, err)
	}
	if listRes := send(http.MethodGet, base, nil); listRes.Code != http.StatusOK {
		t.Fatalf("list schedules = %d", listRes.Code)
	}
	if runRes := send(http.MethodPost, base+"/"+env.Data.ID+"/run", nil); runRes.Code != http.StatusOK {
		t.Fatalf("manual run = %d: %s", runRes.Code, runRes.Body.String())
	}
	// 运行进行中再次手动触发必须返回 409 Conflict（skip_if_running）
	if busyRes := send(http.MethodPost, base+"/"+env.Data.ID+"/run", nil); busyRes.Code != http.StatusConflict {
		t.Fatalf("concurrent manual run = %d, want 409", busyRes.Code)
	}
	if runsRes := send(http.MethodGet, base+"/"+env.Data.ID+"/runs", nil); runsRes.Code != http.StatusOK {
		t.Fatalf("list runs = %d", runsRes.Code)
	}
	// 停止当前在途运行，再校验 triage/read/archive/conversation-read 接口
	if cancelRes := send(http.MethodPost, base+"/"+env.Data.ID+"/cancel-run", nil); cancelRes.Code != http.StatusOK {
		t.Fatalf("cancel run = %d: %s", cancelRes.Code, cancelRes.Body.String())
	}
	if triageRes := send(http.MethodGet, base+"/triage?filter=all", nil); triageRes.Code != http.StatusOK {
		t.Fatalf("list triage = %d: %s", triageRes.Code, triageRes.Body.String())
	}
	if convReadRes := send(http.MethodPost, base+"/conversations/conv-1/read", nil); convReadRes.Code != http.StatusOK {
		t.Fatalf("mark conversation read = %d: %s", convReadRes.Code, convReadRes.Body.String())
	}
	if updRes := send(http.MethodPut, base+"/"+env.Data.ID, workspaceagent.SkybotScheduleInput{
		Name: "morning-brief-v2", CronExpr: "30 9 * * *", Timezone: "Asia/Shanghai", Prompt: "summarize v2", Enabled: false,
	}); updRes.Code != http.StatusOK {
		t.Fatalf("update schedule = %d: %s", updRes.Code, updRes.Body.String())
	}
	if delRes := send(http.MethodDelete, base+"/"+env.Data.ID, nil); delRes.Code != http.StatusOK {
		t.Fatalf("delete schedule = %d", delRes.Code)
	}
}
