package taskcontract

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestTaskCredentialGuidanceKeepsAnImmutableSafeConfigurationLink(t *testing.T) {
	missing := []CredentialRequirement{{Kind: "llm", Message: "请配置个人模型凭据。"}, {Kind: "git", Message: "请完成 Git 授权。"}}
	required := NewTaskCredentialsRequired("workspace/a?b#c", missing)
	missing[0].Message = "caller-mutated"
	if required.ConfigurationLink != "/w/workspace%2Fa%3Fb%23c/connectors" || required.Missing[0].Message == "caller-mutated" {
		t.Fatalf("unsafe or mutable guidance = %#v", required)
	}
	wrapped := fmt.Errorf("creation preflight: %w", required)
	var found *TaskCredentialsRequiredError
	if !errors.Is(wrapped, ErrTaskCredentialsRequired) || !errors.As(wrapped, &found) || found != required {
		t.Fatal("credential failure lost its domain type")
	}
	if required.Error() != "请配置个人模型凭据。 请完成 Git 授权。" {
		t.Fatalf("credential guidance = %q", required.Error())
	}
	encoded, err := json.Marshal(required)
	if err != nil || strings.Contains(string(encoded), "caller-mutated") {
		t.Fatalf("encoded guidance=%s error=%v", encoded, err)
	}
}
