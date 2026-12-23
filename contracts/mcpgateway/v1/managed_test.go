package mcpgateway

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestManagedToolCallFingerprint(t *testing.T) {
	canonical, hash, err := CanonicalToolCall(json.RawMessage(`{"z": [1,{"b":true,"a":null}], "a":9007199254740993}`))
	if err != nil || string(canonical) != `{"a":9007199254740993,"z":[1,{"a":null,"b":true}]}` {
		t.Fatalf("canonical=%s err=%v", canonical, err)
	}
	same, err := ToolArgumentsHash(canonical)
	if err != nil || hash != same {
		t.Fatal("canonicalization changed the approval")
	}
	for _, raw := range []string{`{"a":9007199254740992,"z":[1,{"a":null,"b":true}]}`, `{"a":9007199254740993,"z":[1,{"a":null,"b":false}]}`} {
		other, err := ToolArgumentsHash(json.RawMessage(raw))
		if err != nil || other == hash {
			t.Errorf("changed arguments matched approval: %s", raw)
		}
	}
	empty, err := ToolArgumentsHash(nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{"{}", "null", " { } "} {
		other, err := ToolArgumentsHash(json.RawMessage(raw))
		if err != nil || other != empty {
			t.Errorf("empty arguments not normalized: %q", raw)
		}
	}
	for _, raw := range []string{`{"item":1,"item":2}`, `{"obj":{"a":1,"\u0061":2}}`, `{}{}`, `[]`, `{"a":}`, `{"a":1`, `{"item":[}`} {
		if _, err := ToolArgumentsHash(json.RawMessage(raw)); err == nil {
			t.Errorf("ambiguous arguments accepted: %s", raw)
		}
	}
}

func TestManagedToolScopeValidation(t *testing.T) {
	scope := ManagedToolScope{WorkspaceID: "ws", SessionID: "sess", ServerName: "docs", DefaultPolicy: "ask", ToolPolicies: map[string]string{"read": "allow", "delete": "deny"}}
	if !scope.Valid() || scope.Policy("read") != "allow" || scope.Policy("delete") != "deny" || scope.Policy("write") != "ask" {
		t.Fatal("managed scope mismatch")
	}
	for _, invalid := range []string{"", " wrong", "a\nb", strings.Repeat("a", 257)} {
		bad := scope
		bad.SessionID = invalid
		if bad.Valid() {
			t.Errorf("invalid session %q", invalid)
		}
	}
	for _, rule := range []string{"", "ignore", "ALLOW"} {
		scope.ToolPolicies["read"] = rule
		if scope.Valid() {
			t.Errorf("invalid rule %q", rule)
		}
	}
}
