package agentconversation

import (
	"errors"
	"strings"
	"testing"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// 客户端伪造角色、旧主会话恢复和子会话必须统一按当前项目绑定裁决。
func TestProjectCoordinatorRoleComesFromAuthoritativeMainBinding(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	project, parent, _ := threadFixture(t, store)
	server := &Server{store: store}
	request := native.RunRequest{WorkspaceID: project.WorkspaceID, ConversationID: parent.ID, ActionMode: "automatic"}
	main, err := server.projectCoordinatorRequest(t.Context(), request, parent)
	if err != nil || !main.ProjectCoordinator || main.ActionMode != "automatic" || !strings.Contains(main.Context, "本机命令执行和文件写入工具不可用") {
		t.Fatalf("main=%+v err=%v", main, err)
	}
	for _, mutate := range []func(*api.Conversation, *native.RunRequest){
		func(c *api.Conversation, _ *native.RunRequest) { c.ID = "discussion" },
		func(c *api.Conversation, _ *native.RunRequest) { c.ThreadID = "execution" },
		func(c *api.Conversation, _ *native.RunRequest) { c.ProjectID = "" },
		func(c *api.Conversation, _ *native.RunRequest) { c.Type = "assistant_chat" },
		func(_ *api.Conversation, r *native.RunRequest) { r.MemberID = "member" },
	} {
		conversation, input := parent, request
		input.ProjectCoordinator = true
		mutate(&conversation, &input)
		got, err := server.projectCoordinatorRequest(t.Context(), input, conversation)
		if err != nil || got.ProjectCoordinator {
			t.Fatalf("untrusted role retained: %+v err=%v", got, err)
		}
	}
	parent.ProjectID = "missing"
	if _, err = server.projectCoordinatorRequest(t.Context(), request, parent); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unavailable project must block admission: %v", err)
	}
}
