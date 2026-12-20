package groupchat

import (
	"errors"
	"testing"
)

func TestCollectionProviderNamespacesRemainSeparate(t *testing.T) {
	service, _, _, _ := serviceFixture(t)
	request := collectionRequest()
	first, err := service.Collect(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	larkGroup, _, err := service.ResolveChannel(t.Context(), request.Channel)
	if err != nil {
		t.Fatal(err)
	}
	// 相同安装、群和消息 ID 不能跨提供方合并；作者也必须属于原提供方。
	request.Channel.Provider = "feishu"
	if _, err = service.Collect(t.Context(), request); !errors.Is(err, ErrInvalid) {
		t.Fatal("mismatched author provider accepted", err)
	}
	request.Author.Provider = "feishu"
	second, err := service.Collect(t.Context(), request)
	if err != nil || second.Replayed || second.Event.MessageID == first.Event.MessageID {
		t.Fatal("provider namespaces merged", second, err)
	}
	feishuGroup, _, err := service.ResolveChannel(t.Context(), request.Channel)
	if err != nil || feishuGroup == larkGroup {
		t.Fatal("provider groups merged", feishuGroup, err)
	}
	request.Channel.Provider, request.Author.Provider = "unknown", "unknown"
	if _, err = service.Collect(t.Context(), request); !errors.Is(err, ErrInvalid) {
		t.Fatal("unregistered collection protocol accepted", err)
	}
}
