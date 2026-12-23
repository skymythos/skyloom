package notificationconnection

import (
	"context"
	"errors"
	"testing"

	custom "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/custom"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

type notificationOAuth struct {
	custom.Service
	connector             custom.Connector
	authorized            bool
	owner                 string
	calls                 int
	afterList             func()
	authorizationRevision uint64
}

func (s *notificationOAuth) List(context.Context, iam.Principal, string) ([]custom.Connector, error) {
	if s.calls > 0 && s.afterList != nil {
		hook := s.afterList
		s.afterList = nil
		hook()
	}
	return []custom.Connector{s.connector}, nil
}
func (s *notificationOAuth) SelectedAuthorization(_ context.Context, p iam.Principal, workspace, id string) (custom.SelectedConnection, error) {
	if !s.authorized || p.SubjectID != s.owner || workspace != s.connector.WorkspaceID || id != s.connector.ID {
		return custom.SelectedConnection{}, custom.ErrAuthorization
	}
	return custom.SelectedConnection{ID: id, Revision: s.connector.Revision, AuthorizationRevision: s.authorizationRevision, EnvironmentName: "APP_TOKEN"}, nil
}

func TestOAuthDeliveryRechecksGrantAfterDefinitionLookup(t *testing.T) {
	for _, change := range []string{"revoke", "reauthorize"} {
		t.Run(change, func(t *testing.T) {
			s, admin, member := fixture(t)
			oauth := &notificationOAuth{connector: custom.Connector{ID: "app", WorkspaceID: "a", Revision: 1, Exposed: true, NotificationOrigins: []string{"https://api.example"}}, owner: member.SubjectID, authorized: true, authorizationRevision: 1}
			s.OAuth = oauth
			c, err := s.Save(t.Context(), admin, SaveRequest{Connection: Connection{Name: "OAuth", Scope: "workspace", WorkspaceID: "a", URL: "https://api.example/send", AuthType: "oauth2", OAuthConnectorID: "app", AllowedFields: []string{"status"}, Enabled: true}})
			if err != nil {
				t.Fatal(err)
			}
			oauth.afterList = func() {
				if change == "revoke" {
					oauth.authorized = false
				} else {
					oauth.authorizationRevision++
				}
			}
			credentials, err := s.DeliveryCredentials(t.Context(), member, "a", c, nil)
			if !errors.Is(err, ErrAuthorization) || credentials.Secret != "" {
				t.Fatal("stale OAuth token was returned", err)
			}
		})
	}
}
func (s *notificationOAuth) ResolveSelected(ctx context.Context, owner, workspace, id string) (custom.SelectedConnection, sandbox.SecretMaterial, error) {
	p, ok := iam.PrincipalFromContext(ctx)
	if !ok || p.SubjectID != owner {
		return custom.SelectedConnection{}, nil, custom.ErrForbidden
	}
	ref, err := s.SelectedAuthorization(ctx, p, workspace, id)
	if err != nil {
		return ref, nil, err
	}
	s.calls++
	ref.EnvironmentName = "APP_TOKEN"
	return ref, sandbox.SecretMaterial{"APP_TOKEN": []byte("fresh-personal-token")}, nil
}

func TestOAuthNotificationsUseOnlyCurrentOwnerGrantAndPinnedApplication(t *testing.T) {
	s, admin, member := fixture(t)
	oauth := &notificationOAuth{connector: custom.Connector{ID: "app", Name: "App", WorkspaceID: "a", Revision: 7, Exposed: true, NotificationOrigins: []string{"https://api.example"}}, owner: member.SubjectID, authorized: true}
	s.OAuth = oauth
	c, err := s.Save(t.Context(), admin, SaveRequest{Connection: Connection{Name: "OAuth", Scope: "workspace", WorkspaceID: "a", URL: "https://api.example/send", AuthType: "oauth2", OAuthConnectorID: "app", OAuthConnectorRevision: 999, AllowedFields: []string{"status"}, Enabled: true}})
	if err != nil || c.OAuthConnectorRevision != 7 || c.SecretConfigured {
		t.Fatal("shared OAuth definition was not pinned without storing tokens", err)
	}
	if _, err = s.ResolveExport(t.Context(), member, "a", c.ID, c.Revision, map[string]string{"state": "status"}); err != nil {
		t.Fatal(err)
	}
	credentials, err := s.DeliveryCredentials(t.Context(), member, "a", c, nil)
	if err != nil || credentials.Secret != "fresh-personal-token" || oauth.calls != 1 {
		t.Fatal("creator credential was not resolved", err)
	}
	stored, err := s.Credentials(t.Context(), member, "a", c.ID, c.Revision)
	if err != nil || stored.Secret != "" {
		t.Fatal("OAuth token was copied into notification storage", err)
	}
	other := member
	other.SubjectID = "another-member"
	if err = s.CheckAuthorization(t.Context(), other, "a", c.ID, c.Revision); !errors.Is(err, ErrAuthorization) {
		t.Fatal("another user's grant was borrowed", err)
	}
	oauth.authorized = false
	if _, err = s.DeliveryCredentials(t.Context(), member, "a", c, nil); !errors.Is(err, ErrAuthorization) {
		t.Fatal("revoked grant was accepted", err)
	}
	oauth.authorized = true
	oauth.connector.Revision++
	if _, err = s.DeliveryCredentials(t.Context(), member, "a", c, nil); !errors.Is(err, ErrConflict) {
		t.Fatal("changed OAuth application was substituted", err)
	}
	if oauth.calls != 1 {
		t.Fatal("blocked requests reached the token resolver")
	}
}

func TestOAuthNotificationsRejectDestinationsOutsideApplicationPolicy(t *testing.T) {
	s, admin, _ := fixture(t)
	s.OAuth = &notificationOAuth{connector: custom.Connector{ID: "app", Name: "App", WorkspaceID: "a", Revision: 1, Exposed: true, NotificationOrigins: []string{"https://api.example"}}}
	for _, target := range []string{"http://api.example/send", "https://api.example.evil/send", "https://evil.example/send", "https://api.example:444/send"} {
		_, err := s.Save(t.Context(), admin, SaveRequest{Connection: Connection{Name: "OAuth", Scope: "workspace", WorkspaceID: "a", URL: target, AuthType: "oauth2", OAuthConnectorID: "app", AllowedFields: []string{"status"}}})
		if !errors.Is(err, ErrForbidden) {
			t.Fatal("OAuth destination policy bypassed", err)
		}
	}
	options, err := s.OAuthOptions(t.Context(), admin, "a")
	if err != nil || len(options) != 1 || options[0].ID != "app" {
		t.Fatal(options, err)
	}
}
