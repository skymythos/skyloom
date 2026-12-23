package customconnector_test

import (
	"context"
	"errors"
	customconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/custom"
	"net/url"
	"testing"
)

type callbackExchangeHook struct {
	customconnector.OAuthExchanger
	duringExchange func()
}

func (e callbackExchangeHook) Exchange(ctx context.Context, c customconnector.Connector, secret, code, verifier, redirect string) (customconnector.TokenGrant, error) {
	e.duringExchange()
	return e.OAuthExchanger.Exchange(ctx, c, secret, code, verifier, redirect)
}

// 覆盖未回调和正在换 token 两种时序，旧浏览器页都不能恢复已撤销的账号。
func TestOAuthCallbackCannotUndoRevocationOrApplicationChange(t *testing.T) {
	for _, change := range []string{"before callback", "during exchange", "application changed"} {
		t.Run(change, func(t *testing.T) {
			svc, repo, owner := authorizedFixture(t)
			s := svc.(*customconnector.ServiceImpl)
			redirect, err := svc.Begin(t.Context(), owner, customconnector.BeginRequest{WorkspaceID: "workspace-a", ConnectorID: "internal-sso"})
			if err != nil {
				t.Fatal(err)
			}
			u, _ := url.Parse(redirect.URL)
			alter := func() {
				if change == "application changed" {
					c, err := repo.GetConnector(t.Context(), "workspace-a", "internal-sso")
					if err != nil {
						t.Fatal(err)
					}
					c.Exposed = false
					if _, err = repo.SaveConnector(t.Context(), c, nil, c.Revision); err != nil {
						t.Fatal(err)
					}
					return
				}
				if _, err := svc.Revoke(t.Context(), owner, "workspace-a", "internal-sso", 1); err != nil {
					t.Fatal(err)
				}
			}
			if change == "before callback" {
				alter()
			} else {
				customconnector.SetExchanger(s, callbackExchangeHook{OAuthExchanger: customconnector.GetExchanger(s), duringExchange: alter})
			}
			_, err = svc.Finish(t.Context(), customconnector.OAuthCallback{State: u.Query().Get("state"), Code: "old-code"})
			if !errors.Is(err, customconnector.ErrAuthorization) && !errors.Is(err, customconnector.ErrRevisionConflict) {
				t.Fatal("old callback was accepted", err)
			}
			a, err := repo.GetAuthorization(t.Context(), owner.SubjectID, "workspace-a", "internal-sso")
			if err != nil {
				t.Fatal(err)
			}
			if change != "application changed" && (a.Configured || a.Revision != 2) {
				t.Fatal("revocation was undone")
			}
			if change == "application changed" && a.Revision != 1 {
				t.Fatal("changed application wrote credentials")
			}
		})
	}
}

func TestRevocationOnlyCancelsOwnPendingOAuthAndAllowsNewAuthorization(t *testing.T) {
	svc, _, owner := authorizedFixture(t)
	other := owner
	other.SubjectID = "other-user"
	redirect, err := svc.Begin(t.Context(), other, customconnector.BeginRequest{WorkspaceID: "workspace-a", ConnectorID: "internal-sso"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = svc.Revoke(t.Context(), owner, "workspace-a", "internal-sso", 1); err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(redirect.URL)
	if _, err = svc.Finish(t.Context(), customconnector.OAuthCallback{State: u.Query().Get("state"), Code: "other-code"}); err != nil {
		t.Fatal("another user's pending login was revoked", err)
	}
	redirect, err = svc.Begin(t.Context(), owner, customconnector.BeginRequest{WorkspaceID: "workspace-a", ConnectorID: "internal-sso"})
	if err != nil {
		t.Fatal(err)
	}
	u, _ = url.Parse(redirect.URL)
	if _, err = svc.Finish(t.Context(), customconnector.OAuthCallback{State: u.Query().Get("state"), Code: "new-code"}); err != nil {
		t.Fatal("new explicit authorization was rejected", err)
	}
}
