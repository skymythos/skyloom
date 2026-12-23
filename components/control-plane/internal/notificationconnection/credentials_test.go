package notificationconnection

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

type rejectingCipher struct{ Cipher }

func (rejectingCipher) Wrap(context.Context, []byte, []byte) (string, error) {
	return "", ErrUnavailable
}

type unreadableCipher struct{ Cipher }

func (unreadableCipher) Unwrap(context.Context, string, string, []byte) ([]byte, error) {
	return nil, ErrUnavailable
}

func TestCompleteReplacementCanRecoverUnreadableCredentials(t *testing.T) {
	for _, auth := range []string{"bearer", "none"} {
		t.Run(auth, func(t *testing.T) {
			s, admin, member := fixture(t)
			c := create(t, s, admin, "workspace", "a")
			cipher := s.Cipher
			s.Cipher = unreadableCipher{Cipher: cipher}
			if _, err := s.Save(t.Context(), admin, SaveRequest{Connection: c, ExpectedRevision: 1}); !errors.Is(err, ErrUnavailable) {
				t.Fatal("partial update discarded an unreadable destination", err)
			}
			c.URL, c.AuthType = "https://hooks.example/replacement", auth
			request := SaveRequest{Connection: c, ExpectedRevision: 1}
			secret := "replacement-token"
			if auth == "bearer" {
				request.Secret = &secret
			} else {
				secret = ""
			}
			c, err := s.Save(t.Context(), admin, request)
			if err != nil {
				t.Fatal("complete replacement depended on the old key", err)
			}
			s.Cipher = cipher
			credentials, err := s.Credentials(t.Context(), member, "a", c.ID, c.Revision)
			if err != nil || credentials != (Credentials{URL: "https://hooks.example/replacement", Secret: secret}) {
				t.Fatal("replacement was not saved", err)
			}
		})
	}
}

func TestURLAndCredentialStayPrivateAndCanBeRetained(t *testing.T) {
	s, admin, member := fixture(t)
	address := "https://hooks.example/private-url-token?access_token=query-token"
	secret := "bearer-token"
	c, err := s.Save(t.Context(), admin, SaveRequest{Connection: Connection{Name: "notify", Scope: "workspace", WorkspaceID: "a", URL: address, AuthType: "bearer", AllowedFields: []string{"status"}, Enabled: true}, Secret: &secret})
	if err != nil {
		t.Fatal(err)
	}
	stored, err := s.Store.Get(t.Context(), c.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	listed, err := s.List(t.Context(), admin, "workspace", "a")
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []any{c, stored, listed} {
		raw, err := json.Marshal(value)
		if err != nil || strings.Contains(string(raw), "private-url-token") || strings.Contains(string(raw), "query-token") || strings.Contains(string(raw), secret) {
			t.Fatal("credentials escaped into public or stored metadata", err)
		}
	}
	if c.URL != "" || !c.URLConfigured || !c.SecretConfigured {
		t.Fatal("missing private configuration flags")
	}
	c.Name = "renamed"
	c, err = s.Save(t.Context(), admin, SaveRequest{Connection: c, ExpectedRevision: 1})
	if err != nil {
		t.Fatal(err)
	}
	credentials, err := s.Credentials(t.Context(), member, "a", c.ID, 2)
	if err != nil || credentials != (Credentials{URL: address, Secret: secret}) {
		t.Fatal("blank update changed credentials", err)
	}
	c.AuthType = "basic"
	c.Username = "sender"
	if _, err = s.Save(t.Context(), admin, SaveRequest{Connection: c, ExpectedRevision: 2}); !errors.Is(err, ErrInvalid) {
		t.Fatal("changed auth type reused an incompatible secret", err)
	}
	c.AuthType, c.Username = "none", ""
	c, err = s.Save(t.Context(), admin, SaveRequest{Connection: c, ExpectedRevision: 2})
	if err != nil || c.SecretConfigured {
		t.Fatal("URL credential mode retained an unrelated secret", err)
	}
	credentials, err = s.Credentials(t.Context(), member, "a", c.ID, 3)
	if err != nil || credentials.URL != address || credentials.Secret != "" {
		t.Fatal("URL credential mode lost its destination", err)
	}
}

func TestAuthenticationValidation(t *testing.T) {
	for _, tc := range []struct {
		name, auth, header, username, secret, response string
		valid                                          bool
	}{
		{"hmac", "hmac", "", "", strings.Repeat("s", 32), "http", true},
		{"short hmac", "hmac", "", "", "short", "http", false},
		{"bearer", "bearer", "", "", "token", "slack", true},
		{"bearer spaces", "bearer", "", "", "two tokens", "http", false},
		{"header", "header", "X-Api-Key", "", "key", "lark", true},
		{"routing header", "header", "Host", "", "key", "http", false},
		{"override auth", "header", "Authorization", "", "key", "http", false},
		{"event header", "header", "x-cowork-event-id", "", "key", "http", false},
		{"invalid header", "header", "X Key", "", "key", "http", false},
		{"header injection", "header", "X-Key", "", "key\r\nHost:evil", "http", false},
		{"basic", "basic", "", "sender", "password", "http", true},
		{"ambiguous basic user", "basic", "", "user:pass", "password", "http", false},
		{"none", "none", "", "", "", "http", true},
		{"unknown auth", "oauth", "", "", "token", "http", false},
		{"unknown response", "bearer", "", "", "token", "unknown", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, admin, _ := fixture(t)
			_, err := s.Save(t.Context(), admin, SaveRequest{Connection: Connection{Name: "notify", Scope: "workspace", WorkspaceID: "a", URL: "https://hooks.example", AllowedFields: []string{"status"}, AuthType: tc.auth, HeaderName: tc.header, Username: tc.username, ResponseType: tc.response}, Secret: &tc.secret})
			if (err == nil) != tc.valid || err != nil && !errors.Is(err, ErrInvalid) {
				t.Fatal("unexpected validation result", err)
			}
		})
	}
}
