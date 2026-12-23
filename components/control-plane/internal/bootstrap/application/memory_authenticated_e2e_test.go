package application

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
)

type memoryAuthEnvelope[T any] struct {
	Data T `json:"data"`
}

// TestNativeMemoryAuthenticatedRealModel 使用真实 IAM/Cookie 与 fusion_agent_memory PostgreSQL 验证完整个人记忆链路。
func TestNativeMemoryAuthenticatedRealModel(t *testing.T) {
	if os.Getenv("FUSION_MEMORY_REAL_E2E") != "1" {
		t.Skip("requires explicitly enabled real-model authenticated memory acceptance")
	}
	if os.Getenv("FUSION_TEST_DATABASE_URL") == "" {
		t.Fatal("missing FUSION_TEST_DATABASE_URL")
	}
	f := newMemoryAuthFixture(t)
	generated := f.extractRealFacts(t)
	f.verifyAuthentication(t, generated)
	f.verifyRecall(t, generated)
	f.verifyMutationAndHistory(t)
	f.verifyPages(t, generated)
	f.holdForBrowser(t)
	t.Log("PASS: native extraction, lexical recall, Cookie authentication, ownership, cursor pages, mutation CAS, expiry and native history")
}

func (f *memoryAuthFixture) extractRealFacts(t *testing.T) []personalmemory.DistillationResultRef {
	t.Helper()
	evidence, err := f.stack.rt.services.memory.personal.CaptureEvidence(t.Context(), f.principal, personalmemory.CaptureEvidenceRequest{
		IdempotencyKey: "memory-auth-real-extraction",
		Scope:          personalmemory.ScopeConversation,
		ScopeID:        "memory-real-source",
		Title:          "霁蓝工程交付偏好",
		Content:        "在霁蓝工程中，我偏好所有交付先用中文给出结论，再列出修改范围和实际测试结果。我希望发布前检查回滚方案。",
		Source:         personalmemory.Source{Kind: "user", Label: "Isolated native memory acceptance"},
	})
	if err != nil || len(evidence.Results) == 0 {
		t.Fatal("native memory extraction produced no facts", err)
	}
	t.Logf("native extraction produced %d facts", len(evidence.Results))
	return evidence.Results
}

func (f *memoryAuthFixture) verifyAuthentication(t *testing.T, generated []personalmemory.DistillationResultRef) {
	t.Helper()
	f.call(t, &http.Client{}, "GET", "/api/v1/personal-memory/list", nil, 401, nil)
	other := f.secondUser(t)
	f.call(t, other, "GET", "/api/v1/personal-memory/get?memoryId="+url.QueryEscape(generated[0].ID), nil, 403, nil)
	var page memoryAuthEnvelope[personalmemory.MemoryPage]
	f.call(t, other, "GET", "/api/v1/personal-memory/list", nil, 200, &page)
	if len(page.Data.Items) != 0 {
		t.Fatal("another authenticated user can see owner memory")
	}
}

func (f *memoryAuthFixture) verifyRecall(t *testing.T, generated []personalmemory.DistillationResultRef) {
	t.Helper()
	var recall memoryAuthEnvelope[personalmemory.RecallResult]
	f.call(t, f.client, "POST", "/api/v1/personal-memory/recall", map[string]any{"query": "霁蓝工程交付 中文 回滚", "limit": 10}, 200, &recall)
	found := false
	for _, entry := range recall.Data.Items {
		for _, fact := range generated {
			found = found || entry.ID == fact.ID
		}
	}
	if !found || recall.Data.Event.RetrievalBackend != "native" {
		t.Fatal("native recall did not select an extracted fact")
	}
	f.call(t, f.client, "GET", "/api/v1/personal-memory/recalls-list?page=1&size=1", nil, 200, nil)
}

func (f *memoryAuthFixture) save(t *testing.T, body map[string]any) personalmemory.Memory {
	t.Helper()
	var result memoryAuthEnvelope[personalmemory.Memory]
	status := http.StatusOK
	if body["id"] == nil {
		status = http.StatusCreated
	}
	f.call(t, f.client, "POST", "/api/v1/personal-memory/save", body, status, &result)
	return result.Data
}

func (f *memoryAuthFixture) verifyMutationAndHistory(t *testing.T) {
	t.Helper()
	first := f.save(t, map[string]any{"category": "preference", "title": "API 版本与到期验收", "content": "使用完整正文保存记忆。", "expectedRevision": 0, "expirationDate": "2027-12-31"})
	input := map[string]any{"id": first.ID, "category": first.Category, "title": first.Title, "content": "修改后的正文保持到期日期。", "expectedRevision": first.Revision}
	updated := f.save(t, input)
	if updated.ExpirationDate != "2027-12-31" || updated.Revision == first.Revision {
		t.Fatal("native revision or explicit expiry lost")
	}
	f.call(t, f.client, "POST", "/api/v1/personal-memory/save", input, 409, nil)
	for _, enabled := range []bool{false, true} {
		var changed memoryAuthEnvelope[personalmemory.Memory]
		f.call(t, f.client, "POST", "/api/v1/personal-memory/set-state", map[string]any{"id": updated.ID, "enabled": enabled, "expectedRevision": updated.Revision}, 200, &changed)
		updated = changed.Data
		if updated.Enabled != enabled || updated.ExpirationDate != "2027-12-31" {
			t.Fatal("toggle lost native state or expiry")
		}
	}
	f.verifyHistory(t, updated.ID)
	f.call(t, f.client, "POST", "/api/v1/personal-memory/delete", map[string]any{"id": updated.ID, "expectedRevision": updated.Revision}, 200, nil)
	f.call(t, f.client, "GET", "/api/v1/personal-memory/get?memoryId="+updated.ID, nil, 404, nil)
}

func (f *memoryAuthFixture) verifyHistory(t *testing.T, id string) {
	t.Helper()
	cursor, count, pages := "", 0, 0
	for {
		var history memoryAuthEnvelope[personalmemory.HistoryPage]
		f.call(t, f.client, "GET", "/api/v1/personal-memory/history?memoryId="+id+"&size=2&cursor="+cursor, nil, 200, &history)
		count += len(history.Data.Items)
		pages++
		if history.Data.NextCursor == "" {
			break
		}
		cursor = history.Data.NextCursor
	}
	if count < 4 || pages < 2 {
		t.Fatalf("native history incomplete: events=%d pages=%d", count, pages)
	}
}

func (f *memoryAuthFixture) verifyPages(t *testing.T, generated []personalmemory.DistillationResultRef) {
	t.Helper()
	for i := range 24 {
		f.save(t, map[string]any{"category": "preference", "title": fmt.Sprintf("原生记忆界面验收 %02d", i), "content": fmt.Sprintf("这是第 %02d 条隔离分页素材，只用于原生记忆全链路验收。", i), "expectedRevision": 0})
	}
	seen := map[string]bool{}
	cursor, pages := "", 0
	for {
		var page memoryAuthEnvelope[personalmemory.MemoryPage]
		f.call(t, f.client, "GET", "/api/v1/personal-memory/list?size=7&cursor="+cursor, nil, 200, &page)
		pages++
		for _, item := range page.Data.Items {
			if seen[item.ID] {
				t.Fatal("duplicate native cursor row")
			}
			seen[item.ID] = true
		}
		if page.Data.NextCursor == "" {
			break
		}
		cursor = page.Data.NextCursor
	}
	if len(seen) != 24+len(generated) || pages < 4 {
		t.Fatalf("native management pages incomplete: rows=%d pages=%d", len(seen), pages)
	}
	for _, fact := range generated {
		if !seen[fact.ID] {
			t.Fatal("extracted fact missing from authenticated management")
		}
	}
	t.Logf("authenticated management: %d rows over %d native cursor pages", len(seen), pages)
}

func (f *memoryAuthFixture) holdForBrowser(t *testing.T) {
	t.Helper()
	dir := os.Getenv("FUSION_MEMORY_E2E_OUTPUT")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	payload, _ := json.Marshal(map[string]any{"baseURL": f.server.URL, "workspaceId": f.workspace, "loginEmail": "memory-e2e@fusion-local.test", "apiVerified": true, "realModel": os.Getenv("FUSION_MEMORY_E2E_MODEL")})
	if err := os.WriteFile(filepath.Join(dir, "ready.json"), payload, 0o600); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("FUSION_MEMORY_E2E_HOLD") != "1" {
		return
	}
	t.Log("real authenticated instance ready; waiting for browser acceptance completion file")
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		if _, err := os.Stat(filepath.Join(dir, "browser-complete")); err == nil {
			return
		}
		select {
		case <-t.Context().Done():
			t.Fatal("browser acceptance canceled")
		case <-ticker.C:
		}
	}
}
