package autopilot

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
)

type rejectIMVerifier struct{}

func (rejectIMVerifier) Verify(context.Context, IMVerifyRequest) (IMVerifiedBot, error) {
	return IMVerifiedBot{}, ErrCredentialInvalid
}

type noopIMCipher struct{}

func (noopIMCipher) Version() string { return "v1" }
func (noopIMCipher) Wrap(_ context.Context, plaintext, _ []byte) (string, error) {
	return string(plaintext), nil
}
func (noopIMCipher) Unwrap(_ context.Context, _, ciphertext string, _ []byte) ([]byte, error) {
	return []byte(ciphertext), nil
}

func TestPostgresUpsertIMBindingConflictReturnsHolderName(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	ctx := t.Context()
	store := NewPostgresStore(pool)
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
CREATE TABLE IF NOT EXISTS im_application_claims (
    provider_family TEXT NOT NULL,
    app_id TEXT NOT NULL,
    connection_table TEXT NOT NULL,
    connection_id TEXT NOT NULL,
    PRIMARY KEY (provider_family, app_id)
)`); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	a1, err := store.SaveAgent(ctx, ManagedAgent{
		ID: "ma-1", WorkspaceID: "ws-1", Slug: "billing-bot", Name: "账单查询助手",
		SourceMode: SourceModeDirect, CreatedAt: now, UpdatedAt: now,
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	a2, err := store.SaveAgent(ctx, ManagedAgent{
		ID: "ma-2", WorkspaceID: "ws-1", Slug: "ops-bot", Name: "运维助手",
		SourceMode: SourceModeDirect, CreatedAt: now, UpdatedAt: now,
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	conn1 := IMConnection{
		ID: "imc-1", WorkspaceID: "ws-1", AgentID: a1.ID,
		Provider: "feishu", ProviderFamily: "lark", AppID: "cli_conflict_1",
		ExternalScope: "tenant", ExternalBotID: "bot-1", BotName: "Billing",
		Enabled: true, CredentialCiphertext: "enc-1", Health: IMHealthPending,
		UpdatedBy: "u-1", CreatedAt: now, UpdatedAt: now,
	}
	binding1 := IMChannelBinding{
		Provider: "feishu", Enabled: true, BotName: "Billing", AppID: "cli_conflict_1", UpdatedAt: now,
	}
	if _, _, err := store.upsertIMBindingTx(ctx, "ws-1", a1.ID, conn1, binding1, "u-1", now); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
INSERT INTO im_application_claims (provider_family, app_id, connection_table, connection_id)
VALUES ('lark', 'cli_conflict_1', 'autopilot_im_connections', 'imc-1')
ON CONFLICT (provider_family, app_id) DO UPDATE SET connection_table=EXCLUDED.connection_table, connection_id=EXCLUDED.connection_id`); err != nil {
		t.Fatal(err)
	}
	conn2 := conn1
	conn2.ID = "imc-2"
	conn2.AgentID = a2.ID
	_, _, err = store.upsertIMBindingTx(ctx, "ws-1", a2.ID, conn2, binding1, "u-1", now)
	var boundErr *IMAppAlreadyBoundError
	if !errors.As(err, &boundErr) {
		t.Fatalf("expected *IMAppAlreadyBoundError, got %T: %v", err, err)
	}
	if boundErr.HolderKind != "managed_agent" || boundErr.HolderName != "账单查询助手" || boundErr.HolderID != a1.ID {
		t.Fatalf("unexpected conflict details: %+v", boundErr)
	}

	svc := &Service{
		Store:      store,
		IMCipher:   noopIMCipher{},
		IMVerifier: rejectIMVerifier{},
	}
	admin := iam.Principal{
		SubjectID:    "u-1",
		Status:       iam.UserActive,
		PlatformRole: iam.PlatformRoleMember,
		Memberships:  []iam.Membership{{WorkspaceID: "ws-1", Role: iam.WorkspaceAdmin}},
	}
	_, err = svc.BindIMChannel(ctx, admin, "ws-1", a2.ID, BindIMChannelInput{
		Provider:    "feishu",
		Credentials: map[string]string{"appId": "cli_conflict_1", "appSecret": "invalid-dummy"},
	})
	boundErr = nil
	if !errors.As(err, &boundErr) || boundErr.HolderName != "账单查询助手" {
		t.Fatalf("BindIMChannel precheck expected *IMAppAlreadyBoundError for 账单查询助手, got %T: %v", err, err)
	}
	// Self-update on the owning agent skips conflict and proceeds to remote verification.
	_, err = svc.BindIMChannel(ctx, admin, "ws-1", a1.ID, BindIMChannelInput{
		Provider:    "feishu",
		Credentials: map[string]string{"appId": "cli_conflict_1", "appSecret": "invalid-dummy"},
	})
	if !errors.Is(err, ErrCredentialInvalid) {
		t.Fatalf("self update expected ErrCredentialInvalid from verifier, got %v", err)
	}
}
