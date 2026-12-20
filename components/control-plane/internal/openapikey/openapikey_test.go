package openapikey_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/openapikey"
	openapikeytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/openapikeytest"
)

type fakeCatalog struct{}

func (fakeCatalog) ListAutomationFlows(_ context.Context, _ string) ([]openapikey.ResourceOption, error) {
	return []openapikey.ResourceOption{{ID: "flow-1", Name: "订单履约", Status: "published"}}, nil
}

func (fakeCatalog) ListKnowledgeSyncTasks(_ context.Context, _ string) ([]openapikey.ResourceOption, error) {
	return []openapikey.ResourceOption{{ID: "task-1", Name: "CRM 每日同步", Status: "waiting"}}, nil
}

func (fakeCatalog) ListWorkspaceKnowledgeBases(_ context.Context, _ iam.Principal, _ string) ([]openapikey.ResourceOption, error) {
	return []openapikey.ResourceOption{{ID: "kb-1", Name: "产品手册库"}}, nil
}

func (fakeCatalog) ListManagedAgents(_ context.Context, _ string) ([]openapikey.ResourceOption, error) {
	return []openapikey.ResourceOption{{ID: "ma_ops", Name: "线上值守专家", Status: "published"}}, nil
}

func adminPrincipal(id, ws string) iam.Principal {
	return iam.Principal{
		SubjectID:    id,
		DisplayName:  "管理员 " + id,
		Status:       iam.UserActive,
		PlatformRole: iam.PlatformRoleMember,
		Memberships:  []iam.Membership{{WorkspaceID: ws, Role: iam.WorkspaceAdmin}},
	}
}

func memberPrincipal(id, ws string) iam.Principal {
	return iam.Principal{
		SubjectID:    id,
		DisplayName:  "成员 " + id,
		Status:       iam.UserActive,
		PlatformRole: iam.PlatformRoleMember,
		Memberships:  []iam.Membership{{WorkspaceID: ws, Role: iam.WorkspaceMember}},
	}
}

func newTestService(t *testing.T, clock *time.Time, activeOwners map[string]iam.Principal) (openapikey.Service, *openapikeytest.MemoryStore) {
	t.Helper()
	store := openapikeytest.NewMemoryStore()
	svc := openapikey.Service{
		Store: store,
		Resolve: func(_ context.Context, userID string) (iam.Principal, error) {
			p, ok := activeOwners[userID]
			if !ok {
				return iam.Principal{}, iam.ErrAuthenticationFailed
			}
			return p, nil
		},
		Catalog:   fakeCatalog{},
		Now:       func() time.Time { return *clock },
		TouchSync: true,
	}
	return svc, store
}

func TestCreateAuthenticateRenewRotateRevokeLifecycle(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	admin := adminPrincipal("u-admin", "ws-1")
	owners := map[string]iam.Principal{"u-admin": admin}
	svc, _ := newTestService(t, &now, owners)

	created, err := svc.Create(t.Context(), admin, openapikey.CreateInput{
		WorkspaceID:   "ws-1",
		Name:          "ERP 集成",
		ExpiresInDays: new(30),
		Grants: []openapikey.Grant{
			{Scope: openapikey.ScopeAutomationRunsCreate, ResourceType: openapikey.ResourceAutomationFlow, ResourceIDs: []string{"flow-1", "flow-missing"}},
			{Scope: openapikey.ScopeKnowledgeBasesSearch, ResourceType: openapikey.ResourceWorkspace},
		},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if !strings.HasPrefix(created.Token, "fok_"+created.Key.ID+"_") || created.Key.Revision != 1 {
		t.Fatalf("unexpected created key: %+v", created)
	}
	if len(created.Key.Grants[0].Resources) != 2 || created.Key.Grants[0].Resources[0].ResourceMissing || !created.Key.Grants[0].Resources[1].ResourceMissing {
		t.Fatalf("expected resource ref hydration: %+v", created.Key.Grants[0].Resources)
	}

	caller, err := svc.Authenticate(t.Context(), created.Token)
	if err != nil {
		t.Fatalf("Authenticate: %v", err)
	}
	if !caller.Allows(openapikey.ScopeAutomationRunsCreate, openapikey.ResourceAutomationFlow, "flow-1") {
		t.Fatal("expected flow-1 allowed")
	}
	if caller.Allows(openapikey.ScopeAutomationRunsCreate, openapikey.ResourceAutomationFlow, "flow-other") {
		t.Fatal("expected flow-other denied")
	}
	if !caller.Allows(openapikey.ScopeKnowledgeBasesSearch, openapikey.ResourceKnowledgeBase, "any-kb") {
		t.Fatal("expected workspace-scoped kb allowed")
	}

	// 过期后鉴权失败，但允许管理员原位续期且不换明文
	now = now.AddDate(0, 0, 31)
	if _, err = svc.Authenticate(t.Context(), created.Token); !errors.Is(err, openapikey.ErrInvalidToken) {
		t.Fatalf("expected ErrInvalidToken after expiry, got %v", err)
	}
	renewed, err := svc.Renew(t.Context(), admin, openapikey.RenewInput{
		WorkspaceID:      "ws-1",
		KeyID:            created.Key.ID,
		ExpectedRevision: created.Key.Revision,
		ExpiresInDays:    new(90),
	})
	if err != nil || renewed.Status != openapikey.StatusActive {
		t.Fatalf("Renew failed: err=%v key=%+v", err, renewed)
	}
	if _, err = svc.Authenticate(t.Context(), created.Token); err != nil {
		t.Fatalf("Authenticate after renew failed: %v", err)
	}

	// CAS 冲突校验
	if _, err = svc.Renew(t.Context(), admin, openapikey.RenewInput{
		WorkspaceID: "ws-1", KeyID: created.Key.ID, ExpectedRevision: 1, ExpiresInDays: new(30),
	}); !errors.Is(err, openapikey.ErrConflict) {
		t.Fatalf("expected ErrConflict, got %v", err)
	}

	// 轮换升级与旧明文作废
	rotated, err := svc.Rotate(t.Context(), admin, openapikey.RotateInput{
		WorkspaceID:      "ws-1",
		KeyID:            created.Key.ID,
		ExpectedRevision: renewed.Revision,
	})
	if err != nil || rotated.Token == created.Token {
		t.Fatalf("Rotate failed: %v", err)
	}
	if _, err = svc.Authenticate(t.Context(), created.Token); !errors.Is(err, openapikey.ErrInvalidToken) {
		t.Fatalf("expected old token invalid after rotate, got %v", err)
	}
	if _, err = svc.Authenticate(t.Context(), rotated.Token); err != nil {
		t.Fatalf("new token auth failed: %v", err)
	}

	// 吊销后不可认证且不可续期
	revoked, err := svc.Revoke(t.Context(), admin, "ws-1", created.Key.ID, rotated.Key.Revision)
	if err != nil || revoked.Status != openapikey.StatusRevoked {
		t.Fatalf("Revoke failed: err=%v key=%+v", err, revoked)
	}
	if _, err = svc.Renew(t.Context(), admin, openapikey.RenewInput{
		WorkspaceID: "ws-1", KeyID: created.Key.ID, ExpectedRevision: revoked.Revision, ExpiresInDays: new(30),
	}); !errors.Is(err, openapikey.ErrRevokedImmutable) {
		t.Fatalf("expected ErrRevokedImmutable, got %v", err)
	}
}

func TestLegacySchemesAndOwnerTakeoverAndPermissions(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	admin1 := adminPrincipal("u-1", "ws-1")
	admin2 := adminPrincipal("u-2", "ws-1")
	member := memberPrincipal("u-member", "ws-1")
	owners := map[string]iam.Principal{"u-1": admin1, "u-2": admin2, "u-member": member}
	svc, store := newTestService(t, &now, owners)

	// 构造存量 fsk 与 ksk
	fskID := "abcdef234567"
	fskSecret := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	fskHash := sha256.Sum256([]byte(fskSecret))
	store.SeedLegacyForTest(openapikey.StoredRecord{
		Key: openapikey.Key{
			ID: fskID, WorkspaceID: "ws-1", Name: "存量 fsk", DisplayPrefix: "fsk_" + fskID + "_...",
			HashScheme: openapikey.HashSchemeLegacyFsk, Revision: 1, CreatedBy: "u-1",
			CreatedAt: now, ExpiresAt: now.AddDate(0, 0, 30), LegacySource: "agent_flow_token",
			Grants: []openapikey.Grant{{Scope: openapikey.ScopeAutomationRunsCreate, ResourceType: openapikey.ResourceAutomationFlow, ResourceIDs: []string{"flow-1"}}},
		},
		SecretHash: fskHash[:],
	})

	kskSecret := base64.RawURLEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	kskToken := "ksk_" + kskSecret
	kskHash := sha256.Sum256([]byte(kskToken))
	store.SeedLegacyForTest(openapikey.StoredRecord{
		Key: openapikey.Key{
			ID: "9c8b7a6d-1234-4321-abcd-001122334455", WorkspaceID: "ws-1", Name: "存量 ksk", DisplayPrefix: "ksk_••••••••",
			HashScheme: openapikey.HashSchemeLegacyKsk, Revision: 1, CreatedBy: "u-1",
			CreatedAt: now, ExpiresAt: now.AddDate(0, 0, 30), LegacySource: "knowledge_sync_import_token",
			LegacyConstraints: &openapikey.LegacyConstraints{TargetHash: "target-digest"},
			Grants:            []openapikey.Grant{{Scope: openapikey.ScopeKnowledgeSyncImport, ResourceType: openapikey.ResourceKnowledgeSyncTask, ResourceIDs: []string{"task-1"}}},
		},
		SecretHash: kskHash[:],
	})

	if _, err := svc.Authenticate(t.Context(), "fsk_"+fskID+"_"+fskSecret); err != nil {
		t.Fatalf("legacy fsk auth failed: %v", err)
	}
	kskCaller, err := svc.Authenticate(t.Context(), kskToken)
	if err != nil || kskCaller.LegacyConstraints == nil || kskCaller.LegacyConstraints.TargetHash != "target-digest" {
		t.Fatalf("legacy ksk auth failed: err=%v caller=%+v", err, kskCaller)
	}

	// 普通 Member 不能看全表或创建，但能按资源查看关联摘要
	if _, err := svc.List(t.Context(), member, "ws-1", openapikey.ListFilter{}); !errors.Is(err, openapikey.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for member workspace list, got %v", err)
	}
	scoped, err := svc.List(t.Context(), member, "ws-1", openapikey.ListFilter{
		ResourceType: openapikey.ResourceAutomationFlow, ResourceID: "flow-1",
	})
	if err != nil || len(scoped) != 1 || scoped[0].ID != fskID {
		t.Fatalf("expected 1 scoped key for member, got err=%v list=%+v", err, scoped)
	}

	// 委托人 u-1 降权/离职后应触发 ErrOwnerInactive，管理员接管后恢复
	owners["u-1"] = member
	if _, err := svc.Authenticate(t.Context(), kskToken); !errors.Is(err, openapikey.ErrOwnerInactive) {
		t.Fatalf("expected ErrOwnerInactive, got %v", err)
	}
	rebound, err := svc.RebindOwner(t.Context(), admin2, "ws-1", kskCaller.KeyID, 1)
	if err != nil || !rebound.OwnerActive || rebound.CreatedBy != "u-2" {
		t.Fatalf("RebindOwner failed: err=%v key=%+v", err, rebound)
	}
	if _, err := svc.Authenticate(t.Context(), kskToken); err != nil {
		t.Fatalf("expected auth restored after rebind, got %v", err)
	}
}

func TestCreateLimitAndExpiryBounds(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	admin := adminPrincipal("u-admin", "ws-1")
	svc, _ := newTestService(t, &now, map[string]iam.Principal{"u-admin": admin})

	tooFar := now.Add(367 * 24 * time.Hour)
	if _, err := svc.Create(t.Context(), admin, openapikey.CreateInput{
		WorkspaceID: "ws-1", Name: "too-long", ExpiresAt: &tooFar,
		Grants: []openapikey.Grant{{Scope: openapikey.ScopeAutomationRunsRead, ResourceType: openapikey.ResourceWorkspace}},
	}); !errors.Is(err, openapikey.ErrInvalidExpiry) {
		t.Fatalf("expected ErrInvalidExpiry, got %v", err)
	}

	for i := range openapikey.MaxActiveKeysPerWorkspace {
		_, err := svc.Create(t.Context(), admin, openapikey.CreateInput{
			WorkspaceID: "ws-1", Name: fmt.Sprintf("key-%02d", i), ExpiresInDays: new(30),
			Grants: []openapikey.Grant{{Scope: openapikey.ScopeAutomationRunsRead, ResourceType: openapikey.ResourceWorkspace}},
		})
		if err != nil {
			t.Fatalf("create #%d failed: %v", i, err)
		}
	}
	if _, err := svc.Create(t.Context(), admin, openapikey.CreateInput{
		WorkspaceID: "ws-1", Name: "overflow", ExpiresInDays: new(30),
		Grants: []openapikey.Grant{{Scope: openapikey.ScopeAutomationRunsRead, ResourceType: openapikey.ResourceWorkspace}},
	}); !errors.Is(err, openapikey.ErrLimitReached) {
		t.Fatalf("expected ErrLimitReached, got %v", err)
	}
}

func TestManagedAgentScopeAndCatalog(t *testing.T) {
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	admin := adminPrincipal("u-admin", "ws-1")
	svc, _ := newTestService(t, &now, map[string]iam.Principal{"u-admin": admin})

	catalog, err := svc.ScopeCatalog(t.Context(), admin, "ws-1")
	if err != nil {
		t.Fatalf("ScopeCatalog err = %v", err)
	}
	var foundInvoke bool
	for _, s := range catalog.Scopes {
		if s.Scope == openapikey.ScopeAutopilotSessionsInvoke {
			foundInvoke = s.Domain == openapikey.DomainAutopilot && s.ResourceType == openapikey.ResourceManagedAgent && len(s.Options) == 1 && s.Options[0].ID == "ma_ops"
		}
	}
	if !foundInvoke {
		t.Fatalf("expected ScopeAutopilotSessionsInvoke with managed_agent option in catalog: %+v", catalog.Scopes)
	}

	created, err := svc.Create(t.Context(), admin, openapikey.CreateInput{
		WorkspaceID:   "ws-1",
		Name:          "agent-sdk",
		ExpiresInDays: new(30),
		Grants: []openapikey.Grant{
			{Scope: openapikey.ScopeAutopilotSessionsInvoke, ResourceType: openapikey.ResourceManagedAgent, ResourceIDs: []string{"ma_ops"}},
		},
	})
	if err != nil || len(created.Key.Grants) != 1 || len(created.Key.Grants[0].Resources) != 1 || created.Key.Grants[0].Resources[0].Name != "线上值守专家" {
		t.Fatalf("Create with ResourceManagedAgent = %+v err=%v", created, err)
	}
	caller, err := svc.Authenticate(t.Context(), created.Token)
	if err != nil || !caller.Allows(openapikey.ScopeAutopilotSessionsInvoke, openapikey.ResourceManagedAgent, "ma_ops") || caller.Allows(openapikey.ScopeAutopilotSessionsInvoke, openapikey.ResourceManagedAgent, "ma_other") {
		t.Fatalf("caller auth/allows mismatch: caller=%+v err=%v", caller, err)
	}
}
