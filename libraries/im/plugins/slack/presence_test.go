package slack

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDecidePresenceAllowsSendOnlyAfterJoinAndScope(t *testing.T) {
	state, send := DecidePresence(PresenceFacts{})
	if state != "internal" || send {
		t.Fatalf("missing bot = %s send=%v", state, send)
	}
	state, send = DecidePresence(PresenceFacts{HasBot: true, Forbidden: true, Scopes: []string{"chat:write"}})
	if state != "action_required" || send {
		t.Fatalf("forbidden = %s send=%v", state, send)
	}
	state, send = DecidePresence(PresenceFacts{HasBot: true, Scopes: []string{"channels:history"}})
	if state != "action_required" || send {
		t.Fatalf("missing scope = %s send=%v", state, send)
	}
	state, send = DecidePresence(PresenceFacts{HasBot: true, Unknown: true, Scopes: []string{"chat:write"}})
	if state != "joining" || send {
		t.Fatalf("unknown = %s send=%v", state, send)
	}
	state, send = DecidePresence(PresenceFacts{HasBot: true, Scopes: []string{"chat:write"}, InChat: true})
	if state != "joined" || !send {
		t.Fatalf("joined = %s send=%v", state, send)
	}
}

func TestPresenceFixtureJoinsThenObservesWithoutSending(t *testing.T) {
	var calls []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.URL.Path)
		if strings.Contains(r.URL.Path, "chat.postMessage") || strings.Contains(r.URL.Path, "chat.scheduleMessage") {
			t.Fatalf("presence sent a message: %s", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer xoxb-test" {
			t.Fatalf("authorization = %q", r.Header.Get("Authorization"))
		}
		switch {
		case strings.HasSuffix(r.URL.Path, "/auth.test"):
			w.Header().Set("X-OAuth-Scopes", "chat:write,channels:join")
			_, _ = io.WriteString(w, `{"ok":true,"user_id":"UBOT"}`)
		case strings.HasSuffix(r.URL.Path, "/conversations.members"):
			if !strings.Contains(strings.Join(calls, " "), "conversations.join") {
				_, _ = io.WriteString(w, `{"ok":false,"error":"not_in_channel"}`)
				return
			}
			_, _ = io.WriteString(w, `{"ok":true,"members":["UBOT","UUSER"]}`)
		case strings.HasSuffix(r.URL.Path, "/conversations.join"):
			_, _ = io.WriteString(w, `{"ok":true}`)
		default:
			t.Fatalf("unexpected %s", r.URL.Path)
		}
	}))
	defer server.Close()
	client := Client{BaseURL: server.URL, HTTP: server.Client()}
	observed, err := client.InspectPresence(t.Context(), "xoxb-test", "C123")
	if err != nil || observed.InChat || !observed.CanJoin || observed.BotUserID != "UBOT" {
		t.Fatalf("inspect = %+v %v", observed, err)
	}
	ensured, err := client.EnsurePresence(t.Context(), "xoxb-test", "C123", observed.BotUserID)
	if err != nil || !ensured.InChat || ensured.Unknown || ensured.Forbidden {
		t.Fatalf("ensure = %+v %v", ensured, err)
	}
	state, send := DecidePresence(PresenceFacts{HasBot: ensured.HasBot, Scopes: observed.Scopes, InChat: ensured.InChat})
	if state != "joined" || !send {
		t.Fatalf("decision = %s send=%v", state, send)
	}
	again, err := client.ObservePresence(t.Context(), "xoxb-test", "C123", "UBOT")
	if err != nil || !again.InChat {
		t.Fatalf("observe = %+v %v", again, err)
	}
}

func TestObservePresenceRereadsCurrentScope(t *testing.T) {
	authCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "chat.postMessage") {
			t.Fatalf("observe sent a message")
		}
		switch {
		case strings.HasSuffix(r.URL.Path, "/conversations.members"):
			_, _ = io.WriteString(w, `{"ok":true,"members":["UBOT"]}`)
		case strings.HasSuffix(r.URL.Path, "/auth.test"):
			authCalls++
			if authCalls == 1 {
				w.Header().Set("X-OAuth-Scopes", "chat:write,channels:join")
				_, _ = io.WriteString(w, `{"ok":true,"user_id":"UBOT"}`)
				return
			}
			if authCalls == 2 {
				w.Header().Set("X-OAuth-Scopes", "channels:history")
				_, _ = io.WriteString(w, `{"ok":true,"user_id":"UBOT"}`)
				return
			}
			w.WriteHeader(http.StatusBadGateway)
		default:
			t.Fatalf("unexpected %s", r.URL.Path)
		}
	}))
	defer server.Close()
	client := Client{BaseURL: server.URL, HTTP: server.Client()}
	joined, err := client.ObservePresence(t.Context(), "xoxb-test", "C123", "UBOT")
	if err != nil || !joined.InChat || !hasScope(joined.Scopes, "chat:write") {
		t.Fatalf("joined = %+v %v", joined, err)
	}
	revoked, err := client.ObservePresence(t.Context(), "xoxb-test", "C123", "UBOT")
	if err != nil || !revoked.InChat || hasScope(revoked.Scopes, "chat:write") || revoked.Unknown {
		t.Fatalf("revoked = %+v %v", revoked, err)
	}
	state, send := DecidePresence(PresenceFacts{HasBot: revoked.HasBot, Scopes: revoked.Scopes, InChat: revoked.InChat})
	if state == "joined" || send {
		t.Fatalf("revoked scope still sends: %s %v", state, send)
	}
	unknown, err := client.ObservePresence(t.Context(), "xoxb-test", "C123", "UBOT")
	if err != nil || !unknown.Unknown || len(unknown.Scopes) != 0 {
		t.Fatalf("unknown = %+v %v", unknown, err)
	}
}

func TestPresenceMissingScopeDoesNotJoinOrSend(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "conversations.join") || strings.Contains(r.URL.Path, "chat.postMessage") {
			t.Fatalf("missing scope still called %s", r.URL.Path)
		}
		if strings.HasSuffix(r.URL.Path, "/auth.test") {
			w.Header().Set("X-OAuth-Scopes", "channels:history")
			_, _ = io.WriteString(w, `{"ok":true,"user_id":"UBOT"}`)
			return
		}
		_, _ = io.WriteString(w, `{"ok":false,"error":"missing_scope"}`)
	}))
	defer server.Close()
	observed, err := (Client{BaseURL: server.URL, HTTP: server.Client()}).InspectPresence(t.Context(), "xoxb-test", "C123")
	if err != nil || !observed.Forbidden || observed.CanJoin || observed.InChat {
		t.Fatalf("inspect = %+v %v", observed, err)
	}
	state, send := DecidePresence(PresenceFacts{HasBot: true, Forbidden: observed.Forbidden, Scopes: observed.Scopes})
	if state != "action_required" || send {
		t.Fatalf("decision = %s send=%v", state, send)
	}
}
