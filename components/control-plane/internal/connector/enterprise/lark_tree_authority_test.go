package enterpriseconnector_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	documentsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync"
	enterpriseconnectortest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/enterpriseconnectortest"
)

type authorityTreeBrowser struct {
	fakeProvider
	calls  atomic.Int64
	before func(context.Context)
}

func (p *authorityTreeBrowser) BrowseTree(ctx context.Context, _ enterpriseconnector.GrantedCredential, _, _ string) (enterpriseconnector.DocumentSourcePage, error) {
	p.calls.Add(1)
	if p.before != nil {
		p.before(ctx)
	}
	return enterpriseconnector.DocumentSourcePage{Nodes: []enterpriseconnector.DocumentSourceNode{{ID: "docx:doc_modern", Name: "Private document", Kind: "document", Selectable: true}}}, nil
}

func (p *authorityTreeBrowser) ResolveTreeLink(ctx context.Context, grant enterpriseconnector.GrantedCredential, raw string) (enterpriseconnector.DocumentSourceNode, error) {
	page, err := p.BrowseTree(ctx, grant, raw, "")
	return page.Nodes[0], err
}

func authorityTreeFixture(t *testing.T) (*enterpriseconnector.DocumentTreeProvider, *enterpriseconnectortest.MemoryRepository, *authorityTreeBrowser, enterpriseconnector.ContentConnection) {
	t.Helper()
	s, repo, _, connection := larkContentFixture(t)
	s.ClearProvidersForTest()
	adapter := &authorityTreeBrowser{fakeProvider: fakeProvider{id: "lark"}}
	s.StoreRuntimeForTest(enterpriseconnector.DefaultOrganizationID, "lark", enterpriseconnector.TestRuntimeConfig{Provider: adapter, Revision: 1, ContentEnabled: true, AppID: "app-a", ExternalTenantID: "tenant-a", Managed: true})
	tree, err := enterpriseconnector.NewDocumentTreeProvider(s)
	if err != nil {
		t.Fatal(err)
	}
	return tree, repo, adapter, connection
}

func TestDocumentSourceBrowserRequiresTheConnectionOwnerAndWorkspace(t *testing.T) {
	tree, _, adapter, connection := authorityTreeFixture(t)
	for _, tc := range []struct{ workspace, user string }{{"w2", "u1"}, {"w1", "other-user"}, {"w1", ""}} {
		if _, err := tree.Browse(t.Context(), connection.ID, tc.workspace, tc.user, "", ""); !errors.Is(err, documentsync.ErrAuthorization) {
			t.Fatalf("Browse %v error=%v", tc, err)
		}
		if _, err := tree.ResolveLink(t.Context(), connection.ID, tc.workspace, tc.user, "https://tenant.feishu.cn/docx/doc_modern"); !errors.Is(err, documentsync.ErrAuthorization) {
			t.Fatalf("ResolveLink %v error=%v", tc, err)
		}
	}
	if adapter.calls.Load() != 0 {
		t.Fatal("foreign actor reached provider")
	}
}

func TestDocumentSourceBrowserDiscardsResultsAfterRevocation(t *testing.T) {
	for _, resolve := range []bool{false, true} {
		t.Run(map[bool]string{false: "browse", true: "resolve"}[resolve], func(t *testing.T) {
			tree, repo, adapter, connection := authorityTreeFixture(t)
			adapter.before = func(ctx context.Context) {
				if err := repo.RevokeConnection(ctx, connection.ID, time.Now()); err != nil {
					t.Fatal(err)
				}
			}
			if resolve {
				node, err := tree.ResolveLink(t.Context(), connection.ID, "w1", "u1", "https://tenant.feishu.cn/docx/doc_modern")
				if node.ID != "" || !errors.Is(err, documentsync.ErrAuthorization) {
					t.Fatalf("late resolution escaped revocation: node=%+v err=%v", node, err)
				}
			} else {
				page, err := tree.Browse(t.Context(), connection.ID, "w1", "u1", "", "")
				if len(page.Nodes) != 0 || !errors.Is(err, documentsync.ErrAuthorization) {
					t.Fatalf("late listing escaped revocation: page=%+v err=%v", page, err)
				}
			}
		})
	}
}

func TestDocumentSourceBrowserDiscardsResultsAfterContentDisabling(t *testing.T) {
	tree, repo, adapter, connection := authorityTreeFixture(t)
	adapter.before = func(ctx context.Context) {
		record, err := repo.GetProviderConfig(ctx, enterpriseconnector.DefaultOrganizationID, "lark")
		if err != nil {
			t.Fatal(err)
		}
		record.Config.ContentEnabled = false
		if _, err := repo.SaveProviderConfig(ctx, record, nil, record.Config.Revision); err != nil {
			t.Fatal(err)
		}
	}
	page, err := tree.Browse(t.Context(), connection.ID, "w1", "u1", "", "")
	if len(page.Nodes) != 0 || !errors.Is(err, enterpriseconnector.ErrProviderUnavailable) {
		t.Fatalf("late listing escaped config change: page=%+v err=%v", page, err)
	}
}

func TestDocumentSourceBrowserReturnsAuthorizedRealData(t *testing.T) {
	tree, _, adapter, connection := authorityTreeFixture(t)
	page, err := tree.Browse(t.Context(), connection.ID, "w1", "u1", "", "")
	if err != nil || len(page.Nodes) != 1 || page.Nodes[0].Name != "Private document" {
		t.Fatalf("page=%+v err=%v", page, err)
	}
	node, err := tree.ResolveLink(t.Context(), connection.ID, "w1", "u1", "https://tenant.feishu.cn/docx/doc_modern")
	if err != nil || node.ID != "docx:doc_modern" || adapter.calls.Load() != 2 {
		t.Fatalf("node=%+v calls=%d err=%v", node, adapter.calls.Load(), err)
	}
}
