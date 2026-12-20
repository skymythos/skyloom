package notificationconnection

import "testing"

func TestHTTPAndHTTPSCallbackCredentialsRoundTrip(t *testing.T) {
	for _, target := range []string{"http://hooks.example/callback?token=test", "http://hooks.example:8080/callback", "https://hooks.example/callback"} {
		t.Run(target, func(t *testing.T) {
			s, admin, member := fixture(t)
			c, err := s.Save(t.Context(), admin, SaveRequest{Connection: Connection{Name: "notify", Scope: "workspace", WorkspaceID: "a", URL: target, AuthType: "none", AllowedFields: []string{"status"}, Enabled: true}})
			if err != nil {
				t.Fatal(err)
			}
			if c.URL != "" || !c.URLConfigured {
				t.Fatal("callback URL must remain private")
			}
			c, err = s.Save(t.Context(), admin, SaveRequest{Connection: c, ExpectedRevision: c.Revision})
			if err != nil {
				t.Fatal(err)
			}
			credentials, err := s.DeliveryCredentials(t.Context(), member, "a", c, map[string]string{"status": "status"})
			if err != nil || credentials.URL != target || credentials.Secret != "" {
				t.Fatalf("callback credentials changed: %v", err)
			}
		})
	}
}
