package application

import (
	"os"
	"strings"
	"testing"
)

// buildWorkspace 创建会话工作区服务；buildRoles 在它之后运行，才把该服务绑定为 Agent Session sidecar。
func TestAgentSessionSidecarIsBoundAfterConversationWorkspaceConstruction(t *testing.T) {
	t.Parallel()
	read := func(name string) string {
		t.Helper()
		source, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return string(source)
	}
	if !strings.Contains(read("module_workspace_chat.go"), "service, err := conversationworkspace.New(") {
		t.Fatal("buildWorkspace does not construct the Conversation Workspace service")
	}
	if !strings.Contains(read("module_workspace_roles_execution.go"), "application.SetAgentSessionSidecar(conversations.service)") {
		t.Fatal("native Agent Session sidecar is not bound to the constructed Conversation Workspace service")
	}
	run := read("assemble_collaboration.go")
	constructed := strings.Index(run, "buildWorkspace(newWorkspaceDeps(")
	bound := strings.Index(run, "buildRoles(newRoleDeps(")
	if constructed < 0 || bound <= constructed {
		t.Fatal("assembleCollaboration binds the Agent Session sidecar before it constructs the Conversation Workspace service")
	}
}
