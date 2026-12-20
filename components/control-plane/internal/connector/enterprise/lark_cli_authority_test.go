package enterpriseconnector_test

import (
	"context"
	"errors"
	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	enterpriseconnectortest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/enterpriseconnectortest"
	"slices"
	"strings"
	"testing"
	"time"
)

func cliAuthorityFixture(t *testing.T) (*enterpriseconnector.ServiceImpl, *enterpriseconnectortest.MemoryRepository, enterpriseconnector.Principal, enterpriseconnector.ContentConnection) {
	t.Helper()
	s, repo, p, c := larkContentFixture(t)
	record, err := repo.GetProviderConfig(t.Context(), enterpriseconnector.DefaultOrganizationID, "lark")
	if err != nil {
		t.Fatal(err)
	}
	record.Config.LarkCLIEnabled = true
	if _, err = repo.SaveProviderConfig(t.Context(), record, nil, record.Config.Revision); err != nil {
		t.Fatal(err)
	}
	return s, repo, p, c
}

func TestCLIUsesCurrentOwnerGrantAndRejectsOtherUsers(t *testing.T) {
	s, repo, p, c := cliAuthorityFixture(t)
	calls := 0
	use := func(a enterpriseconnector.LarkCLIAccess) error {
		calls++
		if a.UserAccessToken != "user-token" || a.ExternalSubject != "ou_u1" || a.Provider != "lark" {
			t.Fatal("incorrect credential binding")
		}
		return nil
	}
	q := enterpriseconnector.LarkCLIRequest{WorkspaceID: "w1", ConnectionID: c.ID}
	if err := s.WithLarkCLICredential(t.Context(), p, q, use); err != nil {
		t.Fatal(err)
	}
	other := p
	other.SubjectID = "u2"
	if err := s.WithLarkCLICredential(t.Context(), other, q, use); !errors.Is(err, enterpriseconnector.ErrForbidden) {
		t.Fatalf("other user: %v", err)
	}
	q.WorkspaceID = "w2"
	if err := s.WithLarkCLICredential(t.Context(), p, q, use); !errors.Is(err, enterpriseconnector.ErrForbidden) {
		t.Fatalf("other workspace: %v", err)
	}
	if calls != 1 {
		t.Fatalf("callbacks=%d", calls)
	}
	rows, err := s.ListLarkCLIConnections(t.Context(), p, "w1")
	if err != nil || len(rows) != 1 || !rows[0].Active || !rows[0].Ready || !slices.Contains(rows[0].GrantedScopes, "docx:document:readonly") {
		t.Fatalf("discovery rows=%+v err=%v", rows, err)
	}
	if err := repo.RevokeConnection(t.Context(), c.ID, s.NowForTest()); err != nil {
		t.Fatal(err)
	}
	rows, err = s.ListLarkCLIConnections(t.Context(), p, "w1")
	if err != nil || len(rows) != 1 || rows[0].Ready || rows[0].Active {
		t.Fatalf("revoked discovery rows=%+v err=%v", rows, err)
	}
	q.WorkspaceID = "w1"
	if err := s.WithLarkCLICredential(t.Context(), p, q, use); !errors.Is(err, enterpriseconnector.ErrProviderUnavailable) {
		t.Fatalf("revoked: %v", err)
	}
}

type revokedCLIDiscovery struct{ enterpriseconnector.Repository }

func (r revokedCLIDiscovery) ListConnections(ctx context.Context, workspace, owner string) ([]enterpriseconnector.ContentConnection, error) {
	rows, err := r.Repository.ListConnections(ctx, workspace, owner)
	if err == nil && len(rows) != 0 {
		err = r.RevokeConnection(ctx, rows[0].ID, time.Now())
	}
	return rows, err
}

func TestCLIDiscoveryRejectsRevocationAfterListing(t *testing.T) {
	s, repo, p, _ := cliAuthorityFixture(t)
	s.SetRepositoryForTest(revokedCLIDiscovery{Repository: repo})
	rows, err := s.ListLarkCLIConnections(t.Context(), p, "w1")
	if err != nil || len(rows) != 1 || rows[0].Active || rows[0].Ready {
		t.Fatalf("stale listing allowed revoked recovery: rows=%+v err=%v", rows, err)
	}
}

func TestCLIRecoveryMetadataDoesNotRequireUsableCredential(t *testing.T) {
	s, repo, p, c := cliAuthorityFixture(t)
	_, credential, err := repo.GetConnection(t.Context(), c.ID)
	if err != nil {
		t.Fatal(err)
	}
	credential.RefreshState = enterpriseconnector.RefreshReauthorize
	credential.Token.Ciphertext = ""
	if err := repo.UpdateCredential(t.Context(), c.ID, credential, s.NowForTest()); err != nil {
		t.Fatal(err)
	}
	rows, err := s.ListLarkCLIConnections(t.Context(), p, "w1")
	if err != nil || len(rows) != 1 || !rows[0].Active || rows[0].Ready {
		t.Fatalf("invalid token blocked recovery metadata: rows=%+v err=%v", rows, err)
	}
	err = s.WithLarkCLICredential(t.Context(), p, enterpriseconnector.LarkCLIRequest{WorkspaceID: "w1", ConnectionID: c.ID}, func(enterpriseconnector.LarkCLIAccess) error {
		t.Error("invalid token allowed business execution")
		return nil
	})
	if !errors.Is(err, enterpriseconnector.ErrAuthorization) {
		t.Fatalf("invalid credential error=%v", err)
	}
}

func TestCLIRejectsDisableAndRevocationDuringRequest(t *testing.T) {
	for _, revoke := range []bool{false, true} {
		t.Run(map[bool]string{false: "disabled", true: "revoked"}[revoke], func(t *testing.T) {
			s, repo, p, c := cliAuthorityFixture(t)
			err := s.WithLarkCLICredential(t.Context(), p, enterpriseconnector.LarkCLIRequest{WorkspaceID: "w1", ConnectionID: c.ID}, func(enterpriseconnector.LarkCLIAccess) error {
				if revoke {
					return repo.RevokeConnection(t.Context(), c.ID, s.NowForTest())
				}
				record, e := repo.GetProviderConfig(t.Context(), enterpriseconnector.DefaultOrganizationID, "lark")
				if e != nil {
					return e
				}
				record.Config.LarkCLIEnabled = false
				_, e = repo.SaveProviderConfig(t.Context(), record, nil, record.Config.Revision)
				return e
			})
			if err == nil {
				t.Fatal("late response accepted after revoke/disable")
			}
		})
	}
}

func TestCLIUsesSupplierScopeFactsWithoutLocalAllowlist(t *testing.T) {
	for _, granted := range [][]string{nil, {"offline_access"}, {"calendar:calendar.event:create"}} {
		t.Run(strings.Join(granted, ","), func(t *testing.T) {
			s, repo, p, c := cliAuthorityFixture(t)
			c.GrantedScopes = granted
			replaceLarkContentConnection(t, repo, c)
			rows, err := s.ListLarkCLIConnections(t.Context(), p, "w1")
			if err != nil || len(rows) != 1 || !rows[0].Ready || !slices.Equal(rows[0].GrantedScopes, granted) {
				t.Fatalf("rows=%+v err=%v", rows, err)
			}
			denied := errors.New("supplier denied this operation")
			err = s.WithLarkCLICredential(t.Context(), p, enterpriseconnector.LarkCLIRequest{WorkspaceID: "w1", ConnectionID: c.ID}, func(access enterpriseconnector.LarkCLIAccess) error {
				if !slices.Equal(access.GrantedScopes, granted) {
					t.Fatalf("scopes=%v want=%v", access.GrantedScopes, granted)
				}
				return denied
			})
			if !errors.Is(err, denied) {
				t.Fatalf("supplier error lost: %v", err)
			}
		})
	}
}

func TestCLICanceledRequestDoesNotUseCredential(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	s, _, p, c := cliAuthorityFixture(t)
	if err := s.WithLarkCLICredential(ctx, p, enterpriseconnector.LarkCLIRequest{WorkspaceID: "w1", ConnectionID: c.ID}, func(enterpriseconnector.LarkCLIAccess) error { t.Fatal("cancelled callback ran"); return nil }); err == nil {
		t.Fatal("cancelled request accepted")
	}
}
