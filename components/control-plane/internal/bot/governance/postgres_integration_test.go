package botgovernance

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	botschema "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/schema/bot"
	"github.com/jackc/pgx/v5/pgxpool"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
)

func TestPostgresAllowlistIsReadFromTheStoredPolicy(t *testing.T) {
	databaseURL := pgtest.Isolated(t)
	pool, err := pgxpool.New(t.Context(), databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	identityRepository := iam.NewPostgresRepository(pool)
	if err = identityRepository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	repository, err := NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = botschema.Migrate(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	if err = botschema.Migrate(t.Context(), pool); err != nil {
		t.Fatalf("migration is not idempotent: %v", err)
	}
	now := time.Now().UTC()
	suffix := now.UnixNano()
	adminID := fmt.Sprintf("00000000-0000-4000-8000-%012x", suffix&0xffffffffffff)
	if _, err = pool.Exec(t.Context(), `INSERT INTO organizations(id,slug,name,status,revision,created_at,updated_at) VALUES($1,'acme','Acme','active',1,$2,$2) ON CONFLICT (id) DO NOTHING`, iam.DefaultOrganizationID, now); err != nil {
		t.Fatal(err)
	}
	if err = identityRepository.CreateUser(t.Context(), iam.User{ID: adminID, Email: fmt.Sprintf("acw-governance-%d@example.com", suffix), DisplayName: "Admin", Status: iam.UserActive, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	workspaceID := fmt.Sprintf("acw-governance-workspace-%d", suffix)
	if err = identityRepository.CreateWorkspace(t.Context(), iam.Workspace{ID: workspaceID, OrganizationID: iam.DefaultOrganizationID, Name: "Governance", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DELETE FROM bot_chat_allowlist WHERE workspace_id=$1", workspaceID)
		_, _ = pool.Exec(context.Background(), "DELETE FROM bot_workspace_policies WHERE workspace_id=$1", workspaceID)
		_, _ = pool.Exec(context.Background(), "DELETE FROM workspaces WHERE id=$1", workspaceID)
		_, _ = pool.Exec(context.Background(), "DELETE FROM users WHERE id=$1", adminID)
	})
	// A Workspace without a row reads as "enforcement off".
	policy, err := repository.GetPolicy(t.Context(), workspaceID)
	if !errors.Is(err, ErrNotFound) || policy.EnforceChatAllowlist {
		t.Fatalf("policy=%#v err=%v", policy, err)
	}
	service, err := New(repository)
	if err != nil {
		t.Fatal(err)
	}
	if allowed, allowErr := service.ChatAllowed(t.Context(), "lark", "tenant", workspaceID, "oc_unknown"); allowErr != nil || !allowed {
		t.Fatalf("an ungoverned Workspace refused a chat: %t %v", allowed, allowErr)
	}
	if allowed, e := service.CollectionAllowed(t.Context(), iam.DefaultOrganizationID, "lark", "oc_unknown"); e != nil || !allowed {
		t.Fatal(allowed, e)
	}
	if allowed, e := service.CollectionAllowed(t.Context(), iam.DefaultOrganizationID, "feishu", "oc_unknown"); e != nil || !allowed {
		t.Fatal("Feishu family rejected", allowed, e)
	}
	// 允许列表只读：已有的策略和条目继续生效。
	for _, statement := range []string{
		`INSERT INTO bot_workspace_policies(workspace_id,enforce_chat_allowlist,revision,updated_by,updated_at) VALUES($1,true,1,$2,$3)`,
		`INSERT INTO bot_chat_allowlist(workspace_id,provider,external_chat_id,note,created_by,created_at) VALUES($1,'lark','oc_group','客服群',$2,$3)`,
	} {
		if _, err = pool.Exec(t.Context(), statement, workspaceID, adminID, now); err != nil {
			t.Fatal(err)
		}
	}
	if policy, err = repository.GetPolicy(t.Context(), workspaceID); err != nil || !policy.EnforceChatAllowlist {
		t.Fatalf("policy=%#v err=%v", policy, err)
	}
	for chatID, want := range map[string]bool{"oc_group": true, "oc_unknown": false} {
		if allowed, e := service.CollectionAllowed(t.Context(), iam.DefaultOrganizationID, "lark", chatID); e != nil || allowed != want {
			t.Fatal(allowed, e)
		}
		if allowed, allowErr := service.ChatAllowed(t.Context(), "lark", "tenant", workspaceID, chatID); allowErr != nil || allowed != want {
			t.Fatalf("%s allowed=%v want %v err=%v", chatID, allowed, want, allowErr)
		}
	}
	if allowed, e := service.CollectionAllowed(t.Context(), iam.DefaultOrganizationID, "feishu", "oc_group"); e != nil || allowed {
		t.Fatal("provider-specific allowlist bypassed", allowed, e)
	}
	if _, err = pool.Exec(t.Context(), `INSERT INTO bot_chat_allowlist(workspace_id,provider,external_chat_id,created_by,created_at) VALUES($1,'feishu','oc_group',$2,now())`, workspaceID, adminID); err != nil {
		t.Fatal(err)
	}
	if allowed, e := service.CollectionAllowed(t.Context(), iam.DefaultOrganizationID, "feishu", "oc_group"); e != nil || !allowed {
		t.Fatal("Feishu explicit grant lost", allowed, e)
	}
	if allowed, e := service.CollectionAllowed(t.Context(), "00000000-0000-0000-0000-000000000000", "lark", "oc_group"); e != nil || allowed {
		t.Fatal(allowed, e)
	}
	if _, e := service.CollectionAllowed(t.Context(), "", "lark", "oc_group"); !errors.Is(e, ErrInvalid) {
		t.Fatal(e)
	}
	missing, _ := New(fakeRepository{})
	if _, e := missing.CollectionAllowed(t.Context(), iam.DefaultOrganizationID, "lark", "oc_group"); !errors.Is(e, ErrUnavailable) {
		t.Fatal(e)
	}
	// 撤销飞书显式授权立即生效；同一群 ID 的 Lark 授权仍独立保留。
	if _, err = pool.Exec(t.Context(), `DELETE FROM bot_chat_allowlist WHERE workspace_id=$1 AND provider='feishu' AND external_chat_id='oc_group'`, workspaceID); err != nil {
		t.Fatal(err)
	}
	for provider, want := range map[string]bool{"lark": true, "feishu": false} {
		if allowed, e := service.CollectionAllowed(t.Context(), iam.DefaultOrganizationID, provider, "oc_group"); e != nil || allowed != want {
			t.Fatalf("%s collection after Feishu revocation: allowed=%t want=%t err=%v", provider, allowed, want, e)
		}
		if allowed, e := service.ChatAllowed(t.Context(), provider, "tenant", workspaceID, "oc_group"); e != nil || allowed != want {
			t.Fatalf("%s chat after Feishu revocation: allowed=%t want=%t err=%v", provider, allowed, want, e)
		}
	}
	// The primary key is (workspace, provider, chat) and blanks are refused.
	if _, err = pool.Exec(t.Context(), `INSERT INTO bot_chat_allowlist(workspace_id,provider,external_chat_id,created_by,created_at) VALUES($1,'lark','',$2,now())`, workspaceID, adminID); err == nil {
		t.Fatal("an empty chat id was accepted")
	}
	if _, err = pool.Exec(t.Context(), `INSERT INTO bot_chat_allowlist(workspace_id,provider,external_chat_id,created_by,created_at) VALUES($1,'lark','oc_pk',$2,now()),($1,'lark','oc_pk',$2,now())`, workspaceID, adminID); err == nil {
		t.Fatal("a duplicate chat was accepted")
	}
}
