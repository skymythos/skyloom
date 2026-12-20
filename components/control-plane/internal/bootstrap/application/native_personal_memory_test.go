package application

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	memory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	memorytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/personalmemory"
	knowledgehttp "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/knowledge"
)

func TestNativePersonalMemoryToolsCorrectThroughRealHandlerAndRespectCancellation(t *testing.T) {
	t.Parallel()
	f := newNativeToolsFixture(t)
	service, _, _, _, _ := memorytest.NativeService(t)
	handler := f.operations.Authenticator(&platformBridgeExternalAuth{}).Middleware(knowledgehttp.New(knowledgehttp.Config{Memory: service}))
	for _, route := range []string{"GET /api/v1/personal-memory/list", "GET /api/v1/personal-memory/get", "POST /api/v1/personal-memory/save"} {
		f.mux.Handle(route, handler)
	}
	original, err := service.SaveMemory(t.Context(), f.principal, memory.SaveMemoryRequest{Category: memory.CategoryPreference, Title: "海榆汇报语言", Content: "使用法语"})
	if err != nil {
		t.Fatal(err)
	}
	search, err := f.call(t, 3, `{"query":"海榆"}`)
	if err != nil || !strings.Contains(string(search), original.ID) || !strings.Contains(string(search), "使用法语") || f.calls != 0 {
		t.Fatalf("search=%s err=%v questions=%d", search, err, f.calls)
	}
	exact, err := f.call(t, 3, fmt.Sprintf(`{"id":%q}`, original.ID))
	if err != nil || !strings.Contains(string(exact), fmt.Sprintf(`"revision":%d`, original.Revision)) {
		t.Fatalf("current version unavailable: %s %v", exact, err)
	}
	f.beforeAnswer = func(ctx context.Context) {
		current, err := service.GetMemory(ctx, f.principal, original.ID)
		if err != nil || current.Content != "使用法语" {
			t.Fatalf("memory changed before approval: %+v %v", current, err)
		}
	}
	body := fmt.Sprintf(`{"id":%q,"category":"preference","title":"海榆汇报语言","content":"使用德语","expectedRevision":%d}`, original.ID, original.Revision)
	if _, err = f.call(t, 4, body); err != nil {
		t.Fatal(err)
	}
	updated, err := service.GetMemory(t.Context(), f.principal, original.ID)
	if err != nil || updated.Content != "使用德语" || updated.Revision <= original.Revision || f.calls != 1 {
		t.Fatalf("correction=%+v %v questions=%d", updated, err, f.calls)
	}
	f.beforeAnswer = nil
	f.action = "cancel"
	f.resolve(t)
	cancelled, err := f.call(t, 4, fmt.Sprintf(`{"id":%q,"category":"preference","title":"海榆汇报语言","content":"使用西班牙语","expectedRevision":%d}`, updated.ID, updated.Revision))
	var result struct {
		Result struct{ Status string } `json:"result"`
	}
	if err != nil || json.Unmarshal(cancelled, &result) != nil || result.Result.Status != "cancelled" {
		t.Fatalf("cancellation=%s %v", cancelled, err)
	}
	current, err := service.GetMemory(t.Context(), f.principal, updated.ID)
	if err != nil || current.Content != updated.Content || current.Revision != updated.Revision {
		t.Fatalf("cancelled update changed memory: %+v %v", current, err)
	}
}
