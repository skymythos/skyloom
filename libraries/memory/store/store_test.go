package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
	"github.com/google/uuid"
)

func TestTokenizerCJKBigramAndIdentifiers(t *testing.T) {
	tokens := store.BuildTokens("排空流量再回滚 pgx/v5 --strict ERR_409")
	for _, want := range []string{"排空", "空流", "流量", "回滚", "pgx/v5", "pgx", "v5", "--strict", "strict", "err_409", "err", "409"} {
		if !strings.Contains(tokens, want) {
			t.Fatalf("expected token %q in %q", want, tokens)
		}
	}
	qStr, terms := store.TokenizeQuery("回滚 回滚 --strict")
	if len(terms) != 2 || qStr == "" {
		t.Fatalf("unexpected query tokens: %q %v", qStr, terms)
	}
	if ch, ok := store.SingleHanQuery(" 锁 "); !ok || ch != "锁" {
		t.Fatalf("expected single han query, got %q %v", ch, ok)
	}
	if _, ok := store.SingleHanQuery("回滚"); ok {
		t.Fatal("two-char han should not be treated as single-han")
	}
}

func TestMarkdownCoreAndMethodDerivation(t *testing.T) {
	oldBody := store.RenderCorePersisted(store.CoreSections{
		Pinned:    "- 始终使用中文",
		Consensus: "- 默认运行 go test",
	})
	badEdit := store.RenderCorePersisted(store.CoreSections{
		Pinned:    "- 被篡改的铁律",
		Consensus: "- 新共识",
	})
	if err := store.ValidateCoreMutation(oldBody, badEdit, true); !errors.Is(err, store.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for automated pinned edit, got %v", err)
	}
	goodEdit := store.RenderCorePersisted(store.CoreSections{
		Pinned:    "- 始终使用中文",
		Consensus: "- 新共识",
	})
	if err := store.ValidateCoreMutation(oldBody, goodEdit, true); err != nil {
		t.Fatalf("expected allowed consensus edit, got %v", err)
	}

	var docs []store.Document
	for i := range 55 {
		docs = append(docs, store.Document{
			VirtualPath: fmt.Sprintf("methods/m-%02d.md", i),
			Title:       fmt.Sprintf("方法 %d", i),
			Summary:     "执行校验步骤",
		})
	}
	rendered, sub := store.RenderCoreWithIndex(store.ParseCoreSections(goodEdit), docs)
	if len(rendered) > store.CoreMaxBytes {
		t.Fatalf("rendered L0 exceeded budget: %d", len(rendered))
	}
	if _, ok := sub["methods/index.md"]; !ok || !strings.Contains(rendered, "methods/index.md") {
		t.Fatalf("expected collapsed methods/index.md, got rendered=%s sub=%v", rendered, sub)
	}

	methodMD := "# 对账\n## When\n月底导出\n## How\n跑脚本\n## Verify\n对比总额\n## Pitfall\n别漏时区"
	payload := store.DeriveMethodPayload(methodMD)
	if payload["when"] != "月底导出" || payload["verify"] != "对比总额" || payload["pitfall"] != "别漏时区" {
		t.Fatalf("unexpected derived payload: %#v", payload)
	}

	longMD := "# 标题\n\n## Alpha\n普通描述\n\n## Beta\n回滚步骤：先排空流量" + strings.Repeat("填充", 1000)
	sec := store.ExtractMatchedSection(longMD, "回滚", 512)
	if !strings.Contains(sec, "先排空流量") {
		t.Fatalf("expected matched section, got %q", sec)
	}
}

func TestVirtualPathAndReadPageBudget(t *testing.T) {
	if p, err := store.ValidateVirtualPath(store.LevelCore, "/MEMORY.md"); err != nil || p != "MEMORY.md" {
		t.Fatalf("unexpected core path: %q %v", p, err)
	}
	if _, err := store.ValidateVirtualPath(store.LevelTopic, "../secret.md"); !errors.Is(err, store.ErrInvalid) {
		t.Fatalf("expected ErrInvalid for traversal, got %v", err)
	}
	if _, err := store.ValidateVirtualPath(store.LevelEpisode, "topics/a.md"); !errors.Is(err, store.ErrInvalid) {
		t.Fatalf("expected ErrInvalid for wrong level path, got %v", err)
	}

	id1 := uuid.NewString()
	id2 := uuid.NewString()
	if id1 > id2 {
		id1, id2 = id2, id1
	}
	big := strings.Repeat("a", (3 << 20))
	page, err := store.ReadPage("", 10, func(cursor string, _ int) (store.ResultPage[store.Document], error) {
		if cursor == "" {
			return store.ResultPage[store.Document]{
				Items:      []store.Document{{ID: id1, BodyMarkdown: big}, {ID: id2, BodyMarkdown: big}},
				NextCursor: id2,
			}, nil
		}
		return store.ResultPage[store.Document]{Items: []store.Document{{ID: id2, BodyMarkdown: big}}}, nil
	}, func(d store.Document) (store.Document, bool, error) {
		return d, true, nil
	})
	if err != nil || len(page.Items) != 1 || page.NextCursor != id1 {
		t.Fatalf("expected 4MB byte budget split, got items=%d next=%q err=%v", len(page.Items), page.NextCursor, err)
	}
	raw, _ := json.Marshal(page.Items[0])
	if len(raw) > store.ResponseByteBudget {
		t.Fatal("returned item exceeded budget")
	}
}

func TestDriverRegistry(t *testing.T) {
	store.Register("dummy-test-driver", func(_ context.Context, _ map[string]any) (store.Store, error) {
		return nil, nil
	})
	if _, err := store.Open(t.Context(), "missing-driver", nil); !errors.Is(err, store.ErrUnavailable) {
		t.Fatalf("expected ErrUnavailable, got %v", err)
	}
	if _, err := store.Open(t.Context(), "dummy-test-driver", nil); err != nil {
		t.Fatalf("unexpected open err: %v", err)
	}
	if len(store.RegisteredDrivers()) == 0 {
		t.Fatal("expected registered drivers")
	}
}

func TestScopeValidationAndMarkdownEdgeCases(t *testing.T) {
	scope := store.Scope{Owner: " alice ", Kind: " project "}
	if !scope.Valid() {
		t.Fatal("expected normalized scope to be valid")
	}
	norm := scope.Normalize()
	if norm.Agent != "root" || norm.AudienceKind != "personal" {
		t.Fatalf("unexpected normalized defaults: %+v", norm)
	}
	if (store.Scope{Owner: "", Kind: "project"}).Valid() {
		t.Fatal("empty owner should be invalid")
	}

	if _, err := store.ValidateVirtualPath(store.LevelCore, "topics/a.md"); !errors.Is(err, store.ErrInvalid) {
		t.Fatalf("expected core non-MEMORY.md error, got %v", err)
	}
	if _, err := store.ValidateVirtualPath(store.LevelTopic, "MEMORY.md"); !errors.Is(err, store.ErrInvalid) {
		t.Fatalf("expected topic invalid prefix error, got %v", err)
	}
	if _, err := store.ValidateVirtualPath(store.LevelTopic, "topics/../../x.md"); !errors.Is(err, store.ErrInvalid) {
		t.Fatalf("expected traversal error, got %v", err)
	}

	emptySectionDoc := store.ParseCoreSections("- 无标题行")
	if !strings.Contains(emptySectionDoc.Pinned, "无标题行") {
		t.Fatalf("expected fallback pinned parse, got %+v", emptySectionDoc)
	}
	renderedSmall, subSmall := store.RenderCoreWithIndex(store.CoreSections{Pinned: "- 铁律", Consensus: "- 共识"}, []store.Document{
		{VirtualPath: "topics/a.md", Title: "A", Summary: strings.Repeat("长摘要", 100)},
	})
	if len(subSmall) != 0 || !strings.Contains(renderedSmall, "topics/a.md") {
		t.Fatalf("expected flat small index, got sub=%v rendered=%s", subSmall, renderedSmall)
	}
	longConsensus := store.CoreSections{Pinned: "- " + strings.Repeat("铁", 700), Consensus: "- " + strings.Repeat("共", 700)}
	budgeted, _ := store.RenderCoreWithIndex(longConsensus, []store.Document{{VirtualPath: "topics/b.md", Title: "B", Summary: "摘要"}})
	if len(budgeted) > store.CoreMaxBytes {
		t.Fatalf("expected CoreMaxBytes cap, got %d", len(budgeted))
	}

	fallbackPayload := store.DeriveMethodPayload("只有普通一段正文，没有任何二级标题")
	if fallbackPayload["summary"] == "" || fallbackPayload["when"] == "" {
		t.Fatalf("unexpected fallback method payload: %+v", fallbackPayload)
	}

	if err := store.ValidateCoreMutation("- A", "- B", false); err != nil {
		t.Fatalf("manual edit without section header should not fail, got %v", err)
	}
	cur1, cur2 := "00000000-0000-0000-0000-000000000001", "00000000-0000-0000-0000-000000000002"
	if err := store.ValidateUUIDCursor("", []store.Document{{ID: cur1}}, cur2, 1); err != nil {
		t.Fatalf("valid cursor check failed: %v", err)
	}
	if err := store.ValidateUUIDCursor("", []store.Document{{ID: cur1}}, "not-a-uuid", 1); !errors.Is(err, store.ErrUnavailable) {
		t.Fatalf("expected ErrUnavailable for bad next cursor, got %v", err)
	}
	if _, err := store.ReadPage[store.Document]("", 0, nil, nil); !errors.Is(err, store.ErrInvalid) {
		t.Fatalf("expected ErrInvalid for page size 0, got %v", err)
	}
}
