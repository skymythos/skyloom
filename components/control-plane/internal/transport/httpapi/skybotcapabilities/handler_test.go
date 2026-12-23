package skybotcapabilities

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/openapikey"
	domain "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/skybotcapabilities"
)

type stubService struct {
	listFn      func(context.Context, iam.Principal, string) (domain.Snapshot, error)
	installFn   func(context.Context, iam.Principal, domain.InstallRequest) (domain.Snapshot, error)
	toggleFn    func(context.Context, iam.Principal, string, string, bool, string) (domain.Snapshot, error)
	uninstallFn func(context.Context, iam.Principal, string, string, string) (domain.Snapshot, error)
	syncFn      func(context.Context, iam.Principal, string) (domain.Snapshot, error)
}

func (s *stubService) List(ctx context.Context, p iam.Principal, workspaceID string) (domain.Snapshot, error) {
	return s.listFn(ctx, p, workspaceID)
}

func (s *stubService) Install(ctx context.Context, p iam.Principal, req domain.InstallRequest) (domain.Snapshot, error) {
	return s.installFn(ctx, p, req)
}

func (s *stubService) Toggle(ctx context.Context, p iam.Principal, kind, id string, enabled bool, workspaceID string) (domain.Snapshot, error) {
	return s.toggleFn(ctx, p, kind, id, enabled, workspaceID)
}

func (s *stubService) Uninstall(ctx context.Context, p iam.Principal, kind, id, workspaceID string) (domain.Snapshot, error) {
	return s.uninstallFn(ctx, p, kind, id, workspaceID)
}

func (s *stubService) Sync(ctx context.Context, p iam.Principal, workspaceID string) (domain.Snapshot, error) {
	return s.syncFn(ctx, p, workspaceID)
}

func testPrincipal(kind iam.UserKind) iam.Principal {
	return iam.Principal{SubjectID: "user-1", Kind: kind}
}

func serveWithPrincipal(h Handler, ctx context.Context, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	req = req.WithContext(ctx)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestHandlerEndpointsAndErrorMapping(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	svc := &stubService{
		listFn: func(_ context.Context, p iam.Principal, ws string) (domain.Snapshot, error) {
			if p.SubjectID != "user-1" || ws != "ws-1" {
				t.Fatalf("unexpected list args: %+v ws=%q", p, ws)
			}
			return domain.Snapshot{Revision: 3, SyncStatus: domain.SyncPendingSandbox}, nil
		},
		installFn: func(_ context.Context, _ iam.Principal, req domain.InstallRequest) (domain.Snapshot, error) {
			if req.Kind != domain.KindMCP || req.ID != "mcp-github" || req.WorkspaceID != "ws-1" {
				t.Fatalf("unexpected install req: %+v", req)
			}
			return domain.Snapshot{
				Revision:   4,
				SyncStatus: domain.SyncSynced,
				Items: []domain.InstalledCapability{{
					Kind: domain.KindMCP, ID: "mcp-github", SourceType: domain.SourceAsset,
					Name: "github", DisplayName: "GitHub", Scope: "public", Enabled: true,
					Status: domain.StatusReady, InstalledAt: now, UpdatedAt: now,
				}},
			}, nil
		},
		toggleFn: func(_ context.Context, _ iam.Principal, kind, id string, enabled bool, _ string) (domain.Snapshot, error) {
			if kind != domain.KindSkill || id != "skill-a" || enabled {
				t.Fatalf("unexpected toggle args: %s %s %v", kind, id, enabled)
			}
			return domain.Snapshot{Revision: 5, SyncStatus: domain.SyncSynced}, nil
		},
		uninstallFn: func(_ context.Context, _ iam.Principal, kind, id, _ string) (domain.Snapshot, error) {
			if kind != domain.KindSkill || id != "missing" {
				t.Fatalf("unexpected uninstall args: %s %s", kind, id)
			}
			return domain.Snapshot{}, domain.ErrNotFound
		},
		syncFn: func(_ context.Context, _ iam.Principal, _ string) (domain.Snapshot, error) {
			return domain.Snapshot{}, domain.ErrReservedSkill
		},
	}

	h := New(svc)
	humanCtx := iam.WithPrincipal(context.Background(), testPrincipal(iam.UserKindHuman))

	rec := serveWithPrincipal(h, humanCtx, http.MethodGet, Prefix+"list?workspaceId=ws-1", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list status=%d body=%s", rec.Code, rec.Body.String())
	}
	var env struct {
		Code string          `json:"code"`
		Data domain.Snapshot `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("unmarshal list: %v", err)
	}
	if env.Code != "ok" || env.Data.Revision != 3 || env.Data.Items == nil {
		t.Fatalf("unexpected list envelope: %+v", env)
	}

	rec = serveWithPrincipal(h, humanCtx, http.MethodPost, Prefix+"install", `{"kind":"mcp","id":"mcp-github","workspaceId":"ws-1"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("install status=%d body=%s", rec.Code, rec.Body.String())
	}

	rec = serveWithPrincipal(h, humanCtx, http.MethodPost, Prefix+"toggle", `{"kind":"skill","id":"skill-a","enabled":false}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("toggle status=%d body=%s", rec.Code, rec.Body.String())
	}

	rec = serveWithPrincipal(h, humanCtx, http.MethodPost, Prefix+"toggle", `{"kind":"skill","id":"skill-a"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("missing enabled status=%d", rec.Code)
	}

	rec = serveWithPrincipal(h, humanCtx, http.MethodPost, Prefix+"uninstall", `{"kind":"skill","id":"missing"}`)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("not found status=%d", rec.Code)
	}

	rec = serveWithPrincipal(h, humanCtx, http.MethodPost, Prefix+"sync", `{}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("reserved skill status=%d", rec.Code)
	}

	rec = serveWithPrincipal(h, humanCtx, http.MethodPost, Prefix+"install", `{"kind":"mcp","id":"mcp-github","unknown":1}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown field status=%d", rec.Code)
	}
}

func TestHandlerAuthRejections(t *testing.T) {
	t.Parallel()
	h := New(&stubService{})

	if rec := serveWithPrincipal(h, context.Background(), http.MethodGet, Prefix+"list", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous status=%d", rec.Code)
	}
	svcCtx := iam.WithPrincipal(context.Background(), testPrincipal(iam.UserKindService))
	if rec := serveWithPrincipal(h, svcCtx, http.MethodGet, Prefix+"list", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("service principal status=%d", rec.Code)
	}
	machineCtx := openapikey.WithCaller(iam.WithPrincipal(context.Background(), testPrincipal(iam.UserKindHuman)), openapikey.Caller{KeyID: "key-1"})
	if rec := serveWithPrincipal(h, machineCtx, http.MethodGet, Prefix+"list", ""); rec.Code != http.StatusForbidden {
		t.Fatalf("machine key status=%d", rec.Code)
	}
	if rec := serveWithPrincipal(h, iam.WithPrincipal(context.Background(), testPrincipal(iam.UserKindHuman)), http.MethodDelete, Prefix+"list", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("unsupported method status=%d", rec.Code)
	}
}
