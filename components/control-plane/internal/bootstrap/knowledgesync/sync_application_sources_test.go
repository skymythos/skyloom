package knowledgesync

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	documentsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync/githubwiki"
)

func TestKnowledgeSyncApplicationSourcesBrowseActualRepositoryAndWikiHierarchy(t *testing.T) {
	t.Parallel()
	f := newKnowledgeSyncApplicationFixture(t)
	request := knowledgeSyncSourcesRequest{WorkspaceID: knowledgeSyncApplicationWorkspace, ConnectorID: "git-github", AuthorizationID: "git-github"}
	repositories, err := f.service.Sources(t.Context(), f.owner, request)
	if err != nil || len(repositories.Nodes) != 1 || repositories.Nodes[0].ID != "acme/project" || repositories.Nodes[0].Kind != "repository" {
		t.Fatalf("repositories=%+v err=%v", repositories, err)
	}
	request.Repository = "acme/project"
	root, err := f.service.Sources(t.Context(), f.owner, request)
	if err != nil || len(root.Nodes) != 2 || root.Nodes[0].ID != "private/" || !root.Nodes[0].HasChildren || root.Nodes[1].ID != "Guide.md" {
		t.Fatalf("root=%+v err=%v", root, err)
	}
	request.ParentID = "private/"
	children, err := f.service.Sources(t.Context(), f.owner, request)
	if err != nil || len(children.Nodes) != 2 || children.Nodes[0].ID != "private/Public.md" || children.Nodes[0].ParentID != "private/" || !children.Nodes[0].Selectable {
		t.Fatalf("children=%+v err=%v", children, err)
	}
	request.ParentID = "missing/"
	if _, err = f.service.Sources(t.Context(), f.owner, request); !errors.Is(err, documentsync.ErrNotFound) {
		t.Fatalf("missing directory err=%v", err)
	}
	request.ParentID = "../escape/"
	if _, err = f.service.Sources(t.Context(), f.owner, request); !errors.Is(err, documentsync.ErrInvalid) {
		t.Fatalf("invalid directory err=%v", err)
	}
	request.ParentID = "wiki:*"
	request.Cursor = "-1"
	if _, err = f.service.Sources(t.Context(), f.owner, request); !errors.Is(err, documentsync.ErrInvalid) {
		t.Fatalf("invalid cursor err=%v", err)
	}
}

func TestKnowledgeSyncApplicationSourcesPaginationAndReauthorization(t *testing.T) {
	t.Parallel()
	f := newKnowledgeSyncApplicationFixture(t)
	f.wiki.snapshot.Documents = nil
	for index := range 105 {
		name := fmt.Sprintf("document-%03d.md", index)
		f.wiki.snapshot.Documents = append(f.wiki.snapshot.Documents, githubwiki.Document{Path: name, Title: name})
	}
	request := knowledgeSyncSourcesRequest{WorkspaceID: knowledgeSyncApplicationWorkspace, ConnectorID: "git-github", Repository: "acme/project"}
	first, err := f.service.Sources(t.Context(), f.owner, request)
	if err != nil || len(first.Nodes) != 100 || first.NextCursor != "100" {
		t.Fatalf("page1 count=%d next=%s err=%v", len(first.Nodes), first.NextCursor, err)
	}
	request.Cursor = first.NextCursor
	second, err := f.service.Sources(t.Context(), f.owner, request)
	if err != nil || len(second.Nodes) != 5 || second.NextCursor != "" || second.Nodes[0].ID != "document-100.md" {
		t.Fatalf("page2=%+v err=%v", second, err)
	}
	request.Cursor = "106"
	if _, err = f.service.Sources(t.Context(), f.owner, request); !errors.Is(err, documentsync.ErrInvalid) {
		t.Fatalf("past-end cursor err=%v", err)
	}
	request.Cursor = ""
	f.wiki.afterRead = func() { f.connectors.credentialConfigured = false }
	if _, err = f.service.Sources(t.Context(), f.owner, request); !errors.Is(err, documentsync.ErrAuthorization) {
		t.Fatalf("snapshot authorization changed err=%v", err)
	}
}

func TestKnowledgeSyncApplicationResolveUsesEnabledPersonalSourceAndCanonicalHost(t *testing.T) {
	t.Parallel()
	f := newKnowledgeSyncApplicationFixture(t)
	request := knowledgeSyncResolveRequest{WorkspaceID: knowledgeSyncApplicationWorkspace, ConnectorID: "git-github", AuthorizationID: "git-github", URL: "https://github.com/acme/project/wiki/Guide"}
	node, err := f.service.Resolve(t.Context(), f.owner, request)
	if err != nil || node.ID != "Guide.md" || node.Kind != "document" {
		t.Fatalf("node=%+v err=%v", node, err)
	}
	request.URL = "https://github.com/acme/project/wiki"
	node, err = f.service.Resolve(t.Context(), f.owner, request)
	if err != nil || node.ID != "wiki:*" || !node.HasChildren {
		t.Fatalf("root=%+v err=%v", node, err)
	}
	for _, link := range []string{"https://attacker.invalid/acme/project/wiki/Guide", "https://github.com/acme/project/wiki/Absent", "http://github.com/acme/project/wiki/Guide"} {
		request.URL = link
		if _, err = f.service.Resolve(t.Context(), f.owner, request); !errors.Is(err, documentsync.ErrNotFound) {
			t.Errorf("canonical host/link=%q err=%v", link, err)
		}
	}
	for _, link := range []string{"https://user@github.com/acme/project/wiki/Guide", "https://github.com/acme/project/tree/main", strings.Repeat("x", 4097)} {
		request.URL = link
		if _, err = f.service.Resolve(t.Context(), f.owner, request); !errors.Is(err, documentsync.ErrInvalid) {
			t.Errorf("invalid link=%q err=%v", link[:min(len(link), 50)], err)
		}
	}
	request.URL = "https://github.com/acme/project/wiki/Guide"
	if _, err = f.service.Resolve(t.Context(), f.member, request); !errors.Is(err, documentsync.ErrAuthorization) {
		t.Fatalf("member resolved source err=%v", err)
	}
	request.AuthorizationID = "foreign-authorization"
	if _, err = f.service.Resolve(t.Context(), f.owner, request); !errors.Is(err, documentsync.ErrAuthorization) {
		t.Fatalf("foreign source err=%v", err)
	}
}

func TestKnowledgeSyncApplicationEnterpriseSourceBrowseAndResolve(t *testing.T) {
	t.Parallel()
	f := newKnowledgeSyncApplicationFixture(t)
	request := knowledgeSyncSourcesRequest{WorkspaceID: knowledgeSyncApplicationWorkspace, ConnectorID: "enterprise-feishu", AuthorizationID: "auth-feishu"}
	page, err := f.service.Sources(t.Context(), f.owner, request)
	if err != nil || len(page.Nodes) != 1 || page.Nodes[0].ID != "wiki:root" {
		t.Fatalf("enterprise page=%+v err=%v", page, err)
	}
	node, err := f.service.Resolve(t.Context(), f.owner, knowledgeSyncResolveRequest{WorkspaceID: knowledgeSyncApplicationWorkspace, ConnectorID: request.ConnectorID, AuthorizationID: request.AuthorizationID, URL: "https://example.feishu.cn/wiki/root"})
	if err != nil || node.ID != "wiki:root" {
		t.Fatalf("enterprise resolve=%+v err=%v", node, err)
	}
	request.ConnectorID = "api"
	request.AuthorizationID = ""
	if _, err = f.service.Sources(t.Context(), f.owner, request); !errors.Is(err, documentsync.ErrInvalid) {
		t.Fatalf("API browsed as Connector: %v", err)
	}
}
