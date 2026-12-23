package sandbox

import (
	"strings"
	"testing"
)

func TestGroupSandboxEnvironmentSelection(t *testing.T) {
	for _, environment := range []map[string]string{
		{"FUSION_GROUP_SANDBOX_ID": "group"}, {"FUSION_GROUP_SANDBOX_ENVIRONMENT_ID": "environment"}, {"FUSION_GROUP_SANDBOX_ID": ""},
	} {
		if !groupSandboxEnvironment(func(key string) (string, bool) { value, ok := environment[key]; return value, ok }) {
			t.Fatalf("group environment not selected: %v", environment)
		}
	}
	if groupSandboxEnvironment(func(string) (string, bool) { return "", false }) {
		t.Fatal("personal environment selected group mode")
	}
}

func TestSandboxCommandRejectsIncompleteGroupInsteadOfPersonalFallback(t *testing.T) {
	t.Setenv("FUSION_GROUP_SANDBOX_ID", "group")
	t.Setenv("FUSION_GROUP_SANDBOX_ENVIRONMENT_ID", "")
	command := NewCommand()
	command.SetArgs(nil)
	if err := command.Execute(); err == nil || !strings.Contains(err.Error(), "group sandbox identity") {
		t.Fatalf("partial group config fell back: %v", err)
	}
}
