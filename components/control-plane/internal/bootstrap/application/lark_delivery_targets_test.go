package application

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	conversationtest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/conversationtest"
)

type stubDeliveryNames struct {
	names map[string]string
	err   error
}

func (stub stubDeliveryNames) DisplayName(_ context.Context, _, _, subject string) (string, error) {
	if stub.err != nil {
		return "", stub.err
	}
	return stub.names[subject], nil
}

func TestListDeliveryTargetsListsKnownChatsAndNamedMembers(t *testing.T) {
	t.Parallel()
	repository := conversationtest.NewMemoryRepository()
	now := time.Now().UTC()
	bindings := []conversation.ChatBinding{
		{Provider: "lark", TenantID: "tenant-a", ExternalChatID: "oc_group", ChatType: conversation.ChatTypeGroup, WorkspaceID: "workspace-a", Enabled: true, CreatedAt: now, UpdatedAt: now},
		{Provider: "lark", TenantID: "tenant-a", ExternalChatID: "oc_off", ChatType: conversation.ChatTypeGroup, WorkspaceID: "workspace-a", Enabled: false, CreatedAt: now, UpdatedAt: now},
		{Provider: "lark", TenantID: "tenant-a", ExternalChatID: "oc_me", ChatType: conversation.ChatTypeDirect, UserID: "user-member", WorkspaceID: "workspace-a", AgentBotID: "bot", Enabled: true, CreatedAt: now, UpdatedAt: now},
		{Provider: "lark", TenantID: "tenant-a", ExternalChatID: "oc_other", ChatType: conversation.ChatTypeDirect, UserID: "user-other", WorkspaceID: "workspace-a", AgentBotID: "bot", Enabled: true, CreatedAt: now, UpdatedAt: now},
	}
	for _, binding := range bindings {
		if err := repository.PutChatBinding(t.Context(), binding, 0); err != nil {
			t.Fatal(err)
		}
	}
	for _, sender := range []string{"ou-lin", "ou-raw"} {
		if _, err := repository.BeginMessage(t.Context(), conversation.MessageBinding{Provider: "lark", TenantID: "tenant-a", ExternalMessageID: sender, SenderExternalID: sender, WorkspaceID: "workspace-a", State: conversation.MessagePending, CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	handler := larkChannelHTTP{repository: repository, provider: "lark", tenantID: "tenant-a", names: stubDeliveryNames{names: map[string]string{"ou-lin": "林舟", "ou-raw": "ou-raw"}}}
	member := iam.Principal{SubjectID: "user-member", Status: iam.UserActive, WorkspaceIDs: []string{"workspace-a"}}
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/api/v1/lark/delivery-target-list?workspaceId=workspace-a", nil)
	handler.ListDeliveryTargets(recorder, request.WithContext(iam.WithPrincipal(request.Context(), member)))
	if recorder.Code != http.StatusOK {
		t.Fatal(recorder.Code, recorder.Body.String())
	}
	var body struct {
		Data []deliveryTargetOption `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Data) != 3 || body.Data[0].Kind != "group" || body.Data[0].Label != "oc_group" || body.Data[1].Kind != "direct" || body.Data[1].Label != "我和机器人的私聊" || body.Data[1].ExternalChatID != "oc_me" || body.Data[2].Kind != "user" || body.Data[2].Label != "林舟" || body.Data[2].ExternalUserID != "ou-lin" {
		t.Fatalf("options=%#v", body.Data)
	}
	if strings.Contains(body.Data[1].Label, "oc_") || strings.Contains(body.Data[2].Label, "ou-") {
		t.Fatalf("labels exposed ids: %#v", body.Data)
	}
	outsider := httptest.NewRecorder()
	handler.ListDeliveryTargets(outsider, request.WithContext(iam.WithPrincipal(request.Context(), iam.Principal{SubjectID: "user-x", Status: iam.UserActive})))
	if outsider.Code != http.StatusForbidden {
		t.Fatal(outsider.Code)
	}
	failing := handler
	failing.names = stubDeliveryNames{err: errors.New("down")}
	broken := httptest.NewRecorder()
	failing.ListDeliveryTargets(broken, request.WithContext(iam.WithPrincipal(request.Context(), member)))
	if broken.Code != http.StatusInternalServerError {
		t.Fatal(broken.Code)
	}
}
