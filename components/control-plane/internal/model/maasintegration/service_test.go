package maasintegration

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	gateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
)

// 未选择时启动和重试都不得开户；明确选择后所有账号仅得到各自默认 Key。
func TestReconcileRequiresSelectionAndKeepsPersonalKeysSeparate(t *testing.T) {
	f := newFixture(t)
	if err := f.service.Reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.Retry(f.memberCtx); err != nil {
		t.Fatal(err)
	}
	if f.remote.calls != 0 {
		t.Fatal("unselected integration performed remote work")
	}
	if _, err := f.service.Select(f.memberCtx, SelectRequest{}); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	f.selectAndReconcile(t)
	first, err := f.service.gateways.StatusCurrent(f.memberCtx, GatewayID)
	if err != nil || len(first) != 1 || first[0].Revision != 1 {
		t.Fatalf("status=%+v err=%v", first, err)
	}
	for range 3 {
		if err = f.service.Reconcile(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	again, _ := f.service.gateways.StatusCurrent(f.memberCtx, GatewayID)
	if again[0].Revision != 1 {
		t.Fatal("ensure rotated the local key")
	}
	personal, err := f.service.gateways.ResolveUserCredential(f.memberCtx, f.member.ID, GatewayID, 1)
	if err != nil || personal != "secret-"+f.member.ID {
		t.Fatalf("personal key delivery failed: %v", err)
	}
	project, err := f.service.gateways.ResolvePlatformCredential(f.adminCtx, GatewayID, 1)
	if err != nil || project != "secret-platform-project" || project == personal {
		t.Fatalf("project key separation failed: %v", err)
	}
	state, err := f.service.Account(f.memberCtx)
	if err != nil || state.State != "ready" {
		t.Fatalf("account=%+v %v", state, err)
	}
	platform, err := f.service.Platform(f.adminCtx)
	if err != nil || !platform.Ready {
		t.Fatalf("platform=%+v %v", platform, err)
	}
}

// 远端创建成功但响应丢失、本地密文成功但回执失败，两种重放都保留同一 Key。
func TestReconcileRecoversLostRemoteResponseAndLocalReceipt(t *testing.T) {
	f := newFixture(t)
	if _, err := f.service.Select(f.adminCtx, SelectRequest{}); err != nil {
		t.Fatal(err)
	}
	f.remote.loseNext = true
	if err := f.service.Reconcile(t.Context()); err == nil {
		t.Fatal("lost response reported success")
	}
	f.store.failAccount = true
	if err := f.service.Reconcile(t.Context()); err == nil {
		t.Fatal("failed receipt reported success")
	}
	if err := f.service.Reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, ctx := range []context.Context{f.adminCtx, f.memberCtx} {
		states, err := f.service.gateways.StatusCurrent(ctx, GatewayID)
		if err != nil || states[0].Revision != 1 {
			t.Fatalf("replay rotated credential: %+v %v", states, err)
		}
	}
	for _, key := range f.remote.keys {
		if key.Generation != 1 {
			t.Fatal("remote key rotated")
		}
	}
}

func TestReconcileDoesNotOverwriteManualKeyOrRestoreDeletion(t *testing.T) {
	f := newFixture(t)
	f.selectAndReconcile(t)
	if _, err := f.service.gateways.SetCurrent(f.memberCtx, gateway.SetCredentialRequest{GatewayID: GatewayID, APIKey: "manual-user-choice", ExpectedRevision: 1}); err != nil {
		t.Fatal(err)
	}
	if err := f.service.Reconcile(t.Context()); !errors.Is(err, gateway.ErrRevisionConflict) {
		t.Fatal(err)
	}
	state, err := f.service.Account(f.memberCtx)
	if err != nil || state.State != "conflict" {
		t.Fatalf("state=%+v %v", state, err)
	}
	secret, err := f.service.gateways.ResolveUserCredential(f.memberCtx, f.member.ID, GatewayID, 2)
	if err != nil || secret != "manual-user-choice" {
		t.Fatal("manual credential overwritten")
	}
	if _, err = f.service.gateways.DeleteCurrent(f.memberCtx, gateway.DeleteCredentialRequest{GatewayID: GatewayID, ExpectedRevision: 2}); err != nil {
		t.Fatal(err)
	}
	if err = f.service.Reconcile(t.Context()); !errors.Is(err, gateway.ErrRevisionConflict) {
		t.Fatal(err)
	}
	states, _ := f.service.gateways.StatusCurrent(f.memberCtx, GatewayID)
	if states[0].Configured || states[0].Revision != 3 {
		t.Fatal("deleted credential restored")
	}
}

func TestSuspensionIsAccountScopedAndFailedPropagationRemainsFailed(t *testing.T) {
	f := newFixture(t)
	f.selectAndReconcile(t)
	for _, id := range []string{"workspace-a", "workspace-b"} {
		if err := f.users.CreateWorkspace(t.Context(), identity.Workspace{ID: id, OrganizationID: identity.DefaultOrganizationID, Name: id, Status: "active"}); err != nil {
			t.Fatal(err)
		}
		if err := f.users.UpsertMembership(t.Context(), identity.Membership{UserID: f.member.ID, WorkspaceID: id, OrganizationID: identity.DefaultOrganizationID, Role: identity.WorkspaceAdmin}); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.service.Reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
	if f.remote.members[f.member.ID].Role != "member" {
		t.Fatal("workspace administrator was promoted")
	}
	member, _ := f.users.FindUserByID(t.Context(), f.member.ID)
	member.Status = identity.UserSuspended
	if _, err := f.users.SaveUser(t.Context(), member, member.Revision); err != nil {
		t.Fatal(err)
	}
	f.remote.failSuspension = true
	if err := f.service.Reconcile(t.Context()); err == nil {
		t.Fatal("failed suspension was reported as successful")
	}
	stored, _ := f.store.LoadAccount(t.Context(), f.member.ID)
	if stored.State != "failed" {
		t.Fatal("failed synchronization hidden")
	}
	if _, err := f.service.Account(f.memberCtx); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	f.remote.failSuspension = false
	if err := f.service.Reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
	stored, _ = f.store.LoadAccount(t.Context(), f.member.ID)
	if stored.State != "suspended" || f.remote.members[f.member.ID].AccessStatus != "suspended" {
		t.Fatal("suspension was not persisted")
	}
	member, _ = f.users.FindUserByID(t.Context(), f.member.ID)
	member.Status = identity.UserActive
	if _, err := f.users.SaveUser(t.Context(), member, member.Revision); err != nil {
		t.Fatal(err)
	}
	if err := f.service.Reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
	states, _ := f.service.gateways.StatusCurrent(f.memberCtx, GatewayID)
	if states[0].Revision != 1 {
		t.Fatal("restoring membership rotated the key")
	}
}

func TestConcurrentRetriesRemainIdempotentAndRunCancels(t *testing.T) {
	f := newFixture(t)
	f.selectAndReconcile(t)
	var wait sync.WaitGroup
	for range 8 {
		wait.Go(func() {
			if _, err := f.service.Retry(f.memberCtx); err != nil {
				t.Error(err)
			}
		})
	}
	wait.Wait()
	states, _ := f.service.gateways.StatusCurrent(f.memberCtx, GatewayID)
	if states[0].Revision != 1 {
		t.Fatal("concurrent retries rotated a key")
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { f.service.Run(ctx, time.Hour, nil); close(done) }()
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("reconciliation loop did not cancel")
	}
}

func TestDeploymentBindingEditNeverReauthorizesNewEndpoint(t *testing.T) {
	f := newFixture(t)
	f.selectAndReconcile(t)
	value, err := f.service.gateways.GetAdmin(f.adminCtx, GatewayID)
	if err != nil {
		t.Fatal(err)
	}
	value.BaseURL = "https://different.example.test/v1"
	if _, err = f.service.gateways.Save(f.adminCtx, gateway.SaveRequest{Gateway: value, ExpectedRevision: value.Revision}); err != nil {
		t.Fatal(err)
	}
	if err = f.service.Reconcile(t.Context()); err == nil {
		t.Fatal("changed endpoint silently authorized")
	}
	states, _ := f.service.gateways.StatusCurrent(f.memberCtx, GatewayID)
	if states[0].Configured || !states[0].NeedsReauthorization || states[0].Revision != 1 {
		t.Fatal("managed credential rebound to changed endpoint")
	}
	// A changed gateway must not prevent account suspension from reaching MaaS.
	member, _ := f.users.FindUserByID(t.Context(), f.member.ID)
	member.Status = identity.UserSuspended
	if _, err = f.users.SaveUser(t.Context(), member, member.Revision); err != nil {
		t.Fatal(err)
	}
	_ = f.service.Reconcile(t.Context())
	if f.remote.members[f.member.ID].AccessStatus != "suspended" {
		t.Fatal("gateway conflict prevented suspension")
	}
}

// 发钥后身份变化必须拒绝交付，并只保存一次失败回执。
func TestAccountIdentityRecheckedAfterRemoteGrant(t *testing.T) {
	f := newFixture(t)
	if _, err := f.service.Select(f.adminCtx, SelectRequest{}); err != nil {
		t.Fatal(err)
	}
	f.remote.afterKey = func(id string) {
		if id != f.member.ID {
			return
		}
		user, err := f.users.FindUserByID(t.Context(), id)
		if err != nil {
			t.Error(err)
			return
		}
		user.Status = identity.UserSuspended
		if _, err = f.users.SaveUser(t.Context(), user, user.Revision); err != nil {
			t.Error(err)
		}
	}
	err := f.service.reconcileAccount(t.Context(), f.member.ID)
	if err == nil {
		t.Fatal("suspended account accepted")
	}
	value, _ := f.store.LoadAccount(t.Context(), f.member.ID)
	if value.State != "failed" || value.Error != "account_changed" || f.store.accountWrites != 1 {
		t.Fatalf("account=%+v writes=%d", value, f.store.accountWrites)
	}
}

func TestSuccessfulDeliveryWritesOneReceiptPerCredential(t *testing.T) {
	f := newFixture(t)
	if _, err := f.service.Select(f.adminCtx, SelectRequest{}); err != nil {
		t.Fatal(err)
	}
	before := f.store.platformWrites
	if err := f.service.reconcilePlatform(f.adminCtx); err != nil {
		t.Fatal(err)
	}
	if f.store.platformWrites != before+1 {
		t.Fatalf("platform writes=%d", f.store.platformWrites-before)
	}
	if err := f.service.reconcileAccount(t.Context(), f.member.ID); err != nil {
		t.Fatal(err)
	}
	value, _ := f.store.LoadAccount(t.Context(), f.member.ID)
	if f.store.accountWrites != 1 || value.RemoteKeyID != "key-"+f.member.ID || value.Generation != 1 || value.CredentialRevision != 1 {
		t.Fatalf("account=%+v writes=%d", value, f.store.accountWrites)
	}
}
