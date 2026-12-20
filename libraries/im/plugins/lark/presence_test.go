package lark

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDecidePresenceAllowsSendOnlyAfterJoinAndScope(t *testing.T) {
	state, send := DecidePresence(PresenceFacts{HasBot: true, InChat: true})
	if state != "action_required" || send {
		t.Fatalf("visible without send scope = %s send=%v", state, send)
	}
	state, send = DecidePresence(PresenceFacts{HasBot: true, Unknown: true, Scopes: []string{"im:message"}, InChat: true})
	if state != "joining" || send {
		t.Fatalf("unknown = %s send=%v", state, send)
	}
	state, send = DecidePresence(PresenceFacts{HasBot: true, Scopes: []string{"im:message"}, InChat: true})
	if state != "joined" || !send {
		t.Fatalf("joined = %s send=%v", state, send)
	}
	state, send = DecidePresence(PresenceFacts{HasBot: true, Scopes: []string{"im:message"}})
	if state != "joining" || send {
		t.Fatalf("scope without membership = %s send=%v", state, send)
	}
	state, send = DecidePresence(PresenceFacts{})
	if state != "internal" || send {
		t.Fatalf("no bot = %s send=%v", state, send)
	}
}

type larkFixture struct {
	scopes   string
	inChat   bool
	joinLost bool
	joined   bool
	calls    []string
}

func (f *larkFixture) handler(t *testing.T) http.Handler {
	t.Helper()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.calls = append(f.calls, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "/messages") {
			t.Fatalf("presence sent a message: %s", r.URL.Path)
		}
		if r.URL.Path == "/open-apis/auth/v3/tenant_access_token/internal" {
			_, _ = io.WriteString(w, `{"code":0,"tenant_access_token":"tenant-token","expire":7200}`)
			return
		}
		if r.Header.Get("Authorization") != "Bearer tenant-token" {
			t.Fatalf("authorization = %q", r.Header.Get("Authorization"))
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/open-apis/application/v6/scopes":
			_, _ = io.WriteString(w, f.scopes)
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/members/is_in_chat"):
			value := "false"
			if f.inChat || f.joined {
				value = "true"
			}
			_, _ = io.WriteString(w, `{"code":0,"data":{"is_in_chat":`+value+`}}`)
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/open-apis/im/v1/chats/"):
			_, _ = io.WriteString(w, `{"code":0,"data":{"chat_mode":"group","chat_type":"public"}}`)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/members"):
			if f.joinLost {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			f.joined = true
			_, _ = io.WriteString(w, `{"code":0,"data":{}}`)
		default:
			t.Fatalf("unexpected %s %s", r.Method, r.URL.Path)
		}
	})
}

func TestReadableGroupDoesNotImplyMembershipOrSendScope(t *testing.T) {
	fixture := &larkFixture{scopes: `{"code":0,"data":{"scopes":[{"scope_name":"im:chat","grant_status":1},{"scope_name":"im:message","grant_status":2}]}}`}
	server := httptest.NewServer(fixture.handler(t))
	defer server.Close()
	client := Client{BaseURL: server.URL}
	observed, err := client.InspectPresence(t.Context(), "cli_app", "secret", "oc_chat")
	if err != nil || observed.InChat || observed.Unknown || !observed.CanJoin || hasSendScope(observed.Scopes) {
		t.Fatalf("readable group without membership or send grant = %+v %v", observed, err)
	}
	state, send := DecidePresence(PresenceFacts{HasBot: observed.HasBot, Scopes: observed.Scopes, InChat: observed.InChat, Forbidden: observed.Forbidden, Unknown: observed.Unknown})
	if state != "action_required" || send {
		t.Fatalf("send allowed from a readable group = %s %v", state, send)
	}
}

func TestPresenceFixtureInvitesThenObservesWithoutSending(t *testing.T) {
	fixture := &larkFixture{scopes: `{"code":0,"data":{"scopes":[{"scope_name":"im:message","grant_status":1},{"scope_name":"im:chat","grant_status":1}]}}`}
	server := httptest.NewServer(fixture.handler(t))
	defer server.Close()
	client := Client{BaseURL: server.URL}
	observed, err := client.InspectPresence(t.Context(), "cli_app", "secret", "oc_chat")
	if err != nil || observed.InChat || !observed.CanJoin || observed.Forbidden || !hasSendScope(observed.Scopes) {
		t.Fatalf("inspect = %+v %v calls=%v", observed, err, fixture.calls)
	}
	ensured, err := client.EnsurePresence(t.Context(), "cli_app", "secret", "oc_chat")
	if err != nil || !ensured.InChat || ensured.Unknown || !hasSendScope(ensured.Scopes) {
		t.Fatalf("ensure = %+v %v calls=%v", ensured, err, fixture.calls)
	}
	state, send := DecidePresence(PresenceFacts{HasBot: ensured.HasBot, Scopes: ensured.Scopes, InChat: ensured.InChat})
	if state != "joined" || !send {
		t.Fatalf("joined observation cannot send: %s %v", state, send)
	}
	if !strings.Contains(strings.Join(fixture.calls, "\n"), "/members") || strings.Contains(strings.Join(fixture.calls, "\n"), "/messages") {
		t.Fatalf("invite or send calls = %v", fixture.calls)
	}
}

func TestLostJoinResponseStaysUnknownUntilMembershipIsReread(t *testing.T) {
	fixture := &larkFixture{joinLost: true, scopes: `{"code":0,"data":{"scopes":[{"scope_name":"im:message","grant_status":1},{"scope_name":"im:chat","grant_status":1}]}}`}
	server := httptest.NewServer(fixture.handler(t))
	defer server.Close()
	client := Client{BaseURL: server.URL}
	ensured, err := client.EnsurePresence(t.Context(), "cli_app", "secret", "oc_chat")
	if err != nil || !ensured.Unknown || ensured.InChat {
		t.Fatalf("lost join = %+v %v", ensured, err)
	}
	observed, err := client.ObservePresence(t.Context(), "cli_app", "secret", "oc_chat")
	if err != nil || observed.Unknown || observed.InChat {
		t.Fatalf("observe after lost join = %+v %v", observed, err)
	}
	_, send := DecidePresence(PresenceFacts{HasBot: observed.HasBot, Scopes: observed.Scopes, InChat: observed.InChat, Unknown: observed.Unknown})
	if send {
		t.Fatal("lost join allowed send")
	}
}

func TestPermissionChangeRemovesSendAllowance(t *testing.T) {
	fixture := &larkFixture{inChat: true, scopes: `{"code":0,"data":{"scopes":[{"scope_name":"im:message","grant_status":1}]}}`}
	server := httptest.NewServer(fixture.handler(t))
	defer server.Close()
	client := Client{BaseURL: server.URL}
	first, err := client.ObservePresence(t.Context(), "cli_app", "secret", "oc_chat")
	if err != nil || !first.InChat || !hasSendScope(first.Scopes) {
		t.Fatalf("first = %+v %v", first, err)
	}
	fixture.scopes = `{"code":0,"data":{"scopes":[{"scope_name":"im:message","grant_status":2}]}}`
	second, err := client.ObservePresence(t.Context(), "cli_app", "secret", "oc_chat")
	if err != nil || !second.InChat || second.Unknown || hasSendScope(second.Scopes) {
		t.Fatalf("revoked scope = %+v %v", second, err)
	}
	state, send := DecidePresence(PresenceFacts{HasBot: second.HasBot, Scopes: second.Scopes, InChat: second.InChat})
	if state != "action_required" || send {
		t.Fatalf("revoked scope still sends: %s %v", state, send)
	}
}

func TestUnknownScopeListDoesNotInventSendPermission(t *testing.T) {
	fixture := &larkFixture{inChat: true, scopes: `{"code":99991400,"msg":"temporary"}`}
	server := httptest.NewServer(fixture.handler(t))
	defer server.Close()
	observed, err := Client{BaseURL: server.URL}.InspectPresence(t.Context(), "cli_app", "secret", "oc_chat")
	if err != nil || !observed.Unknown || observed.InChat || len(observed.Scopes) != 0 {
		t.Fatalf("unknown scopes = %+v %v", observed, err)
	}
	_, send := DecidePresence(PresenceFacts{HasBot: true, Unknown: observed.Unknown, InChat: true, Scopes: []string{"im:message"}})
	if send {
		t.Fatal("unknown authorization allowed send")
	}
}
