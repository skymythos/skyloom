package nativereport

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestTextMessageLimitsIncludeHeader(t *testing.T) {
	prefix, err := TextMessage("标题", 1, "")
	if err != nil {
		t.Fatal(err)
	}
	body := strings.Repeat("x", 4500-utf8.RuneCountInString(prefix))
	if _, err = TextMessage("标题", 1, body); err != nil {
		t.Fatal(err)
	}
	if _, err = TextMessage("标题", 1, body+"x"); !errors.Is(err, ErrMessageSize) {
		t.Fatalf("rune limit: %v", err)
	}
	if _, err = TextMessage("标题", 1, strings.Repeat("界", 2800)); !errors.Is(err, ErrMessageSize) {
		t.Fatalf("byte limit: %v", err)
	}
}

func TestTextProviderValidationAndStateTransition(t *testing.T) {
	scope := Scope{RootID: "root", OwnerID: "owner", GroupID: "group", TopicID: "topic", ExternalChatID: "chat", InstallationID: "installation", RequirementRevision: 1}
	input := Input{CommandID: "command", Title: "报告", Markdown: "完整正文"}
	for _, provider := range []string{"slack", "wecom", "dingtalk"} {
		scope.Provider = provider
		if err := validate(scope, input); err != nil {
			t.Fatalf("%s: %v", provider, err)
		}
	}
	scope.Provider = "lark"
	if err := validate(scope, input); !errors.Is(err, ErrInvalid) {
		t.Fatalf("Lark without personal connection: %v", err)
	}
	scope.Provider = "unknown"
	if err := validate(scope, input); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown provider: %v", err)
	}
	if !validTransition("generated", "queued", "", "", 1) || validTransition("generated", "queued", "fake", "", 1) || validTransition("generated", "queued", "", "", 0) {
		t.Fatal("invalid text delivery transition")
	}
}
