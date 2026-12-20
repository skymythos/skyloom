package enterpriseconnector_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
)

type linkCaptureIssuer struct {
	fakeIssuer
	calls  int
	lastID enterpriseconnector.ExternalIdentity
	policy enterpriseconnector.LinkIdentityPolicy
	err    error
}

func (l *linkCaptureIssuer) LinkExternalIdentity(_ context.Context, identity enterpriseconnector.ExternalIdentity, policy enterpriseconnector.LinkIdentityPolicy) error {
	l.calls++
	l.lastID = identity
	l.policy = policy
	return l.err
}

func TestBeginAndFinishIdentityLinkRequiresValidBrowserProof(t *testing.T) {
	t.Parallel()
	for _, provider := range []string{"lark", "feishu", "slack"} {
		t.Run(provider, func(t *testing.T) {
			connector := newTestService(t, &fakeProvider{id: provider})
			linker := &linkCaptureIssuer{}
			connector.(*enterpriseconnector.ServiceImpl).SetIssuerForTest(linker)
			principal := enterpriseconnector.Principal{SubjectID: "user-1", OrganizationIDs: []string{enterpriseconnector.DefaultOrganizationID}}
			proof := "browser-proof-secret"
			proofHash := sha256.Sum256([]byte(proof))

			redirect, err := connector.BeginIdentityLink(t.Context(), principal, enterpriseconnector.BeginIdentityLinkRequest{
				Provider: provider, ReturnTo: "/account/profile", BrowserProofHash: proofHash[:],
			})
			if err != nil {
				t.Fatal(err)
			}
			state := stateFromURL(t, redirect.URL)

			// 缺少或伪造 BrowserProof 时拒绝绑定且消费 state。
			if outcome, linkErr := connector.FinishAuthorization(t.Context(), enterpriseconnector.OAuthCallback{Provider: provider, State: state, Code: "code", BrowserProof: "wrong"}); !errors.Is(linkErr, enterpriseconnector.ErrAuthorizationExpired) || outcome.Purpose != enterpriseconnector.PurposeIdentityLink || linker.calls != 0 {
				t.Fatalf("wrong proof outcome=%+v err=%v calls=%d", outcome, linkErr, linker.calls)
			}

			// 重新发起并携带正确 BrowserProof 绑定成功。
			redirect2, err := connector.BeginIdentityLink(t.Context(), principal, enterpriseconnector.BeginIdentityLinkRequest{
				Provider: provider, ReturnTo: "/account/profile", BrowserProofHash: proofHash[:],
			})
			if err != nil {
				t.Fatal(err)
			}
			outcome, err := connector.FinishAuthorization(t.Context(), enterpriseconnector.OAuthCallback{
				Provider: provider, State: stateFromURL(t, redirect2.URL), Code: "code", BrowserProof: proof,
			})
			if err != nil || outcome.Purpose != enterpriseconnector.PurposeIdentityLink || outcome.IdentityLink.UserID != "user-1" || outcome.IdentityLink.Provider != provider || linker.calls != 1 || linker.policy.UserID != "user-1" {
				t.Fatalf("outcome=%+v err=%v linker=%+v", outcome, err, linker)
			}
		})
	}
}

func TestIdentityLinkAccessDeniedPreservesPurposeAndConsumesState(t *testing.T) {
	t.Parallel()
	connector := newTestService(t, &fakeProvider{id: "feishu"})
	linker := &linkCaptureIssuer{}
	connector.(*enterpriseconnector.ServiceImpl).SetIssuerForTest(linker)
	proofHash := sha256.Sum256([]byte("proof"))
	redirect, err := connector.BeginIdentityLink(t.Context(), enterpriseconnector.Principal{SubjectID: "user-1"}, enterpriseconnector.BeginIdentityLinkRequest{
		Provider: "feishu", ReturnTo: "/account/profile", BrowserProofHash: proofHash[:],
	})
	if err != nil {
		t.Fatal(err)
	}
	state := stateFromURL(t, redirect.URL)
	outcome, err := connector.FinishAuthorization(t.Context(), enterpriseconnector.OAuthCallback{
		Provider: "feishu", State: state, Error: "access_denied", BrowserProof: "proof",
	})
	if !errors.Is(err, enterpriseconnector.ErrAuthorizationDenied) || outcome.Purpose != enterpriseconnector.PurposeIdentityLink || linker.calls != 0 {
		t.Fatalf("denied outcome=%+v err=%v calls=%d", outcome, err, linker.calls)
	}
	if _, replayErr := connector.FinishAuthorization(t.Context(), enterpriseconnector.OAuthCallback{Provider: "feishu", State: state, Code: "code", BrowserProof: "proof"}); !errors.Is(replayErr, enterpriseconnector.ErrAuthorizationExpired) {
		t.Fatalf("replayed denied state err=%v", replayErr)
	}
}

func TestPostgresIdentityLinkTransactionAndMigrationReplay(t *testing.T) {
	dsn := pgtest.Isolated(t)
	pool, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repository, err := enterpriseconnector.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	// 迁移必须幂等可重放。
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatalf("replay migrate: %v", err)
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	suffix := now.Format("150405.000000000")
	txID := "oauth-link-" + suffix
	state := sha256.Sum256([]byte("state-" + suffix))
	proof := sha256.Sum256([]byte("proof-" + suffix))
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM enterprise_connector.oauth_transactions WHERE id=$1`, txID)
	})
	// identity_link 缺少 browser_proof_hash 时必须被数据库 CHECK 约束拒绝。
	if err = repository.CreateAuthorization(t.Context(), enterpriseconnector.AuthorizationTransaction{
		ID: txID, OrganizationID: enterpriseconnector.DefaultOrganizationID, Purpose: enterpriseconnector.PurposeIdentityLink, Provider: "feishu",
		StateHash: state[:], Verifier: enterpriseconnector.TokenEnvelope{KeyVersion: "test-v1", Ciphertext: "enc"}, Nonce: "n",
		OwnerUserID: "user-1", ReturnTo: "/account/profile", RedirectURI: "https://fusion.example/auth/enterprise/feishu/callback",
		CreatedAt: now, ExpiresAt: now.Add(time.Minute),
	}); err == nil {
		t.Fatal("expected CHECK constraint failure without browser_proof_hash")
	}
	if err = repository.CreateAuthorization(t.Context(), enterpriseconnector.AuthorizationTransaction{
		ID: txID, OrganizationID: enterpriseconnector.DefaultOrganizationID, Purpose: enterpriseconnector.PurposeIdentityLink, Provider: "feishu",
		StateHash: state[:], Verifier: enterpriseconnector.TokenEnvelope{KeyVersion: "test-v1", Ciphertext: "enc"}, Nonce: "n",
		OwnerUserID: "user-1", BrowserProofHash: proof[:], ReturnTo: "/account/profile",
		RedirectURI: "https://fusion.example/auth/enterprise/feishu/callback", CreatedAt: now, ExpiresAt: now.Add(time.Minute),
	}); err != nil {
		t.Fatal(err)
	}
	consumed, err := repository.ConsumeAuthorization(t.Context(), state[:], now)
	if err != nil || consumed.Purpose != enterpriseconnector.PurposeIdentityLink || consumed.OwnerUserID != "user-1" || len(consumed.BrowserProofHash) != sha256.Size {
		t.Fatalf("consumed=%+v err=%v", consumed, err)
	}
}
