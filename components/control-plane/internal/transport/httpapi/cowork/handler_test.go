package agentshttp

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func TestBoundaryRejectsCrossWorkspaceViewerAndUnknownGraphModes(t *testing.T) {
	h := Handler{Service: &agentsservice.Service{}}
	cases := []struct {
		name, body string
		principal  iam.Principal
		status     int
	}{
		{"unauthenticated", `{"workspaceId":"w"}`, iam.Principal{}, 403},
		{"other workspace", `{"workspaceId":"other"}`, iam.Principal{SubjectID: "member", WorkspaceIDs: []string{"w"}}, 403},
		{"viewer", `{"workspaceId":"w","definition":{"workspaceId":"w"}}`, iam.Principal{SubjectID: "viewer", WorkspaceIDs: []string{"w"}, Memberships: []iam.Membership{{WorkspaceID: "w", Role: iam.WorkspaceViewer}}}, 403},
		{"nested workspace mismatch", `{"workspaceId":"w","definition":{"workspaceId":"other"}}`, iam.Principal{SubjectID: "member", WorkspaceIDs: []string{"w"}}, 400},
		{"mode is not part of graph", `{"workspaceId":"w","definition":{"workspaceId":"w","workGraph":{"mode":"simple","workNodes":[],"edges":[]}}}`, iam.Principal{SubjectID: "member", WorkspaceIDs: []string{"w"}}, 400},
		{"completion criteria removed", `{"workspaceId":"w","definition":{"workspaceId":"w","criteria":["done"]}}`, iam.Principal{SubjectID: "member", WorkspaceIDs: []string{"w"}}, 400},
		{"trailing object", `{"workspaceId":"w"}{}`, iam.Principal{SubjectID: "member", WorkspaceIDs: []string{"w"}}, 400},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("POST", "/api/v1/cowork/definition-save", strings.NewReader(tc.body))
			r = r.WithContext(iam.WithPrincipal(r.Context(), tc.principal))
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != tc.status {
				t.Fatal(w.Code, w.Body.String())
			}
		})
	}
}

func TestMissingWorkspaceCredentialExplainsRequiredConfiguration(t *testing.T) {
	w := httptest.NewRecorder()
	failure(w, httptest.NewRequest("POST", "/", nil), agentsservice.ErrModelCredential)
	if w.Code != 422 || !strings.Contains(w.Body.String(), "workspace_credential_required") || !strings.Contains(w.Body.String(), "平台 Key") {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestAdmissionFailuresKeepDistinctCodes(t *testing.T) {
	replay := fmt.Errorf("%w: 同一 Idempotency-Key 已因缺少 平台 Key 被拒绝", agentsservice.ErrIdempotencyRejected)
	cases := []struct {
		name, code, info string
		err              error
		status           int
	}{
		{"unpublished", "cowork.revision_not_published", "尚未发布", agentsservice.ErrRevisionUnpublished, 404},
		{"credential", "cowork.workspace_credential_required", "平台 Key", agentsservice.ErrModelCredential, 422},
		{"replay", "cowork.idempotency_rejected", "Idempotency-Key", replay, 409},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			failure(w, httptest.NewRequest("POST", "/api/v1/cowork/run-create", nil), tc.err)
			body := w.Body.String()
			if w.Code != tc.status || !strings.Contains(body, tc.code) || !strings.Contains(body, tc.info) || strings.Contains(body, "cowork.invalid") || strings.Contains(body, "invalid Cowork request") {
				t.Fatalf("status=%d body=%s", w.Code, body)
			}
		})
	}
}

func TestDashboardRejectsUnauthorizedScopeAndInvalidPeriod(t *testing.T) {
	h := Handler{Service: &agentsservice.Service{}}
	for _, tc := range []struct {
		query  string
		p      iam.Principal
		status int
	}{
		{"workspaceId=w&period=7d", iam.Principal{}, 403},
		{"workspaceId=other&period=7d", iam.Principal{SubjectID: "u", WorkspaceIDs: []string{"w"}}, 403},
		{"workspaceId=w&period=all", iam.Principal{SubjectID: "u", WorkspaceIDs: []string{"w"}}, 400},
	} {
		r := httptest.NewRequest("GET", "/api/v1/cowork/dashboard?"+tc.query, nil)
		r = r.WithContext(iam.WithPrincipal(r.Context(), tc.p))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.status {
			t.Fatal(w.Code, w.Body.String())
		}
	}
}

// run-create 拒绝已退役的助手字段；准入拒绝在响应体中保留拒绝代码。
func TestRunCreateRejectsTheRetiredAssistantFieldAndReportsAdmissionCode(t *testing.T) {
	h := Handler{Service: &agentsservice.Service{}}
	body := `{"workspaceId":"w","definitionId":"d","revision":1,"inputs":{},"agentCoworkId":"acw-1"}`
	r := httptest.NewRequest("POST", "/api/v1/cowork/run-create", strings.NewReader(body))
	r.Header.Set("Idempotency-Key", "key")
	r = r.WithContext(iam.WithPrincipal(r.Context(), workspaceAdmin()))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 400 {
		t.Fatal("the retired assistant field was accepted", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	failure(w, r, &agentsservice.AdmissionError{Code: agentsservice.CodeEnvironmentRequired, NodeID: "agent"})
	if w.Code != 400 || !strings.Contains(w.Body.String(), agentsservice.CodeEnvironmentRequired) || !strings.Contains(w.Body.String(), "agent") {
		t.Fatal(w.Code, w.Body.String())
	}
}

// 能力的拒绝码作为响应的错误码返回，data 指出步骤和引用。
func TestFailureReturnsCapabilityCodes(t *testing.T) {
	r := httptest.NewRequest("POST", "/api/v1/cowork/definition-publish", nil)
	for _, code := range []string{agentsservice.CodeCapabilityUnresolved, agentsservice.CodeCapabilityPlatformMismatch, agentsservice.CodeCapabilityDuplicateName} {
		w := httptest.NewRecorder()
		failure(w, r, fmt.Errorf("check: %w", &agentsservice.AdmissionError{Code: code, NodeID: "a", Detail: "skill/x@1.0.0"}))
		var body struct {
			Code string                       `json:"code"`
			Data agentsservice.AdmissionError `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || w.Code != 400 || body.Code != code || body.Data.NodeID != "a" || body.Data.Detail != "skill/x@1.0.0" {
			t.Fatal(w.Code, w.Body.String(), err)
		}
	}
}

func workspaceAdmin() iam.Principal {
	return iam.Principal{SubjectID: "admin", WorkspaceIDs: []string{"w"}, Memberships: []iam.Membership{{WorkspaceID: "w", Role: iam.WorkspaceAdmin}}}
}

func workspaceMember() iam.Principal {
	return iam.Principal{SubjectID: "member", WorkspaceIDs: []string{"w"}, Memberships: []iam.Membership{{WorkspaceID: "w", Role: iam.WorkspaceMember}}}
}

// 普通工作区成员可以创建 Run。503 是这个测试没有配置 Worker，说明请求通过了授权。
func TestRunCreateAcceptsAWorkspaceMember(t *testing.T) {
	h := Handler{Service: &agentsservice.Service{}}
	r := httptest.NewRequest("POST", "/api/v1/cowork/run-create", strings.NewReader(`{"workspaceId":"w","definitionId":"d","revision":1,"inputs":{}}`))
	r.Header.Set("Idempotency-Key", "key")
	r = r.WithContext(iam.WithPrincipal(r.Context(), workspaceMember()))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 503 {
		t.Fatal(w.Code, w.Body.String())
	}
}

func TestRecoveryTransportRequiresFixedGenerationAndCommandIdentity(t *testing.T) {
	h := Handler{Service: &agentsservice.Service{}}
	for _, tc := range []struct {
		body, key string
		status    int
	}{
		{`{"workspaceId":"w","runId":"r","expectedGeneration":1}`, "", 400},
		{`{"workspaceId":"w","runId":"r"}`, "key", 400},
		{`{"workspaceId":"w","runId":"r","expectedGeneration":1}`, "key", 503},
		{`{"workspaceId":"other","runId":"r","expectedGeneration":1}`, "key", 403},
	} {
		r := httptest.NewRequest("POST", "/api/v1/cowork/run-recover", strings.NewReader(tc.body))
		r.Header.Set("Idempotency-Key", tc.key)
		r = r.WithContext(iam.WithPrincipal(r.Context(), workspaceMember()))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.status {
			t.Fatalf("%s: %d %s", tc.body, w.Code, w.Body)
		}
	}
}
