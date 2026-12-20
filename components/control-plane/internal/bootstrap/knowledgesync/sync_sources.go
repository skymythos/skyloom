package knowledgesync

import (
	"context"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"

	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	documentsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync/githubwiki"
)

func (s *SyncService) sourceForConfiguration(ctx context.Context, p iam.Principal, ws, connector, authorization string) (iam.Principal, knowledgeSyncSource, error) {
	p, err := s.actor(ctx, p, ws, true)
	if err != nil {
		return p, knowledgeSyncSource{}, err
	}
	sources, err := s.sourceCatalog(ctx, p, ws)
	if err != nil {
		return p, knowledgeSyncSource{}, err
	}
	source, err := findKnowledgeSyncSource(sources, connector)
	if err != nil {
		return p, source, err
	}
	if source.SourceType == "api" {
		return p, source, documentsync.ErrInvalid
	}
	if err = requireKnowledgeSyncSource(source); err != nil {
		return p, source, err
	}
	if authorization != "" && authorization != source.Authorization.ID {
		return p, source, documentsync.ErrAuthorization
	}
	return p, source, nil
}
func (s *SyncService) Sources(ctx context.Context, p iam.Principal, input knowledgeSyncSourcesRequest) (enterpriseconnector.DocumentSourcePage, error) {
	p, source, err := s.sourceForConfiguration(ctx, p, input.WorkspaceID, input.ConnectorID, input.AuthorizationID)
	if err != nil {
		return enterpriseconnector.DocumentSourcePage{}, err
	}
	ctx = iam.WithPrincipal(ctx, p)
	if source.SourceType != "github_wiki" {
		if s.tree == nil {
			return enterpriseconnector.DocumentSourcePage{}, documentsync.ErrInvalid
		}
		page, readErr := s.tree.Browse(ctx, source.Authorization.ID, input.WorkspaceID, p.SubjectID, input.ParentID, input.Cursor)
		if readErr != nil {
			return page, readErr
		}
		_, _, err = s.sourceForConfiguration(ctx, p, input.WorkspaceID, input.ConnectorID, source.Authorization.ID)
		return page, err
	}
	if input.Repository == "" {
		return s.githubRepositoryNodes(ctx, source, input.Cursor)
	}
	snapshot, err := s.readWikiForConfiguration(ctx, p, input.WorkspaceID, input.ConnectorID, input.Repository)
	if err != nil {
		return enterpriseconnector.DocumentSourcePage{}, err
	}
	nodes, err := knowledgeSyncWikiNodes(snapshot, input.ParentID)
	if err != nil {
		return enterpriseconnector.DocumentSourcePage{}, err
	}
	return knowledgeSyncNodePage(nodes, input.Cursor)
}
func (s *SyncService) githubRepositoryNodes(ctx context.Context, source knowledgeSyncSource, cursor string) (enterpriseconnector.DocumentSourcePage, error) {
	if s.git == nil {
		return enterpriseconnector.DocumentSourcePage{}, documentsync.ErrInvalid
	}
	values, err := s.git.ListRemoteRepositories(ctx, strings.TrimPrefix(source.ConnectorID, "git-"))
	if err != nil {
		return enterpriseconnector.DocumentSourcePage{}, err
	}
	nodes := []enterpriseconnector.DocumentSourceNode{}
	for _, value := range values {
		if value.Provider == gitconnector.ProviderGitHub {
			nodes = append(nodes, enterpriseconnector.DocumentSourceNode{ID: value.FullName, Name: value.FullName, Path: value.FullName, URL: value.WebURL, Kind: "repository", HasChildren: true, Selectable: true})
		}
	}
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].ID < nodes[j].ID })
	return knowledgeSyncNodePage(nodes, cursor)
}
func (s *SyncService) readWikiForConfiguration(ctx context.Context, p iam.Principal, ws, connector, repository string) (githubwiki.Snapshot, error) {
	if s.wiki == nil {
		return githubwiki.Snapshot{}, documentsync.ErrInvalid
	}
	request, err := s.wiki.Prepare(ctx, githubwiki.Request{Repository: repository, Credential: gitconnector.ReadOnlySyncRequest{Source: gitconnector.CredentialUser, UserID: p.SubjectID, WorkspaceID: ws, ConnectorID: strings.TrimPrefix(connector, "git-")}})
	if err != nil {
		return githubwiki.Snapshot{}, err
	}
	snapshot, err := s.wiki.Read(ctx, request)
	if err != nil {
		return snapshot, err
	}
	_, _, err = s.sourceForConfiguration(ctx, p, ws, connector, "")
	return snapshot, err
}
func knowledgeSyncWikiNodes(snapshot githubwiki.Snapshot, parent string) ([]enterpriseconnector.DocumentSourceNode, error) {
	prefix, err := knowledgeSyncWikiPrefix(parent)
	if err != nil {
		return nil, err
	}
	nodes := map[string]enterpriseconnector.DocumentSourceNode{}
	for _, document := range snapshot.Documents {
		if !strings.HasPrefix(document.Path, prefix) {
			continue
		}
		node := knowledgeSyncWikiNode(document, parent, prefix)
		nodes[node.ID] = node
	}
	if len(nodes) == 0 && prefix != "" {
		return nil, documentsync.ErrNotFound
	}
	result := make([]enterpriseconnector.DocumentSourceNode, 0, len(nodes))
	for _, node := range nodes {
		result = append(result, node)
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].HasChildren != result[j].HasChildren {
			return result[i].HasChildren
		}
		return result[i].ID < result[j].ID
	})
	return result, nil
}

func knowledgeSyncWikiPrefix(parent string) (string, error) {
	if parent == "" || parent == "wiki:*" {
		return "", nil
	}
	prefix := strings.TrimSuffix(parent, "/")
	if err := knowledgeSyncSourcePath(prefix); err != nil {
		return "", err
	}
	return prefix + "/", nil
}

func knowledgeSyncWikiNode(document githubwiki.Document, parent, prefix string) enterpriseconnector.DocumentSourceNode {
	first, _, nested := strings.Cut(strings.TrimPrefix(document.Path, prefix), "/")
	if nested {
		id := prefix + first + "/"
		return enterpriseconnector.DocumentSourceNode{ID: id, ParentID: parent, Name: first, Path: id, Kind: "folder", HasChildren: true, Selectable: true}
	}
	return enterpriseconnector.DocumentSourceNode{ID: document.Path, ParentID: parent, Name: document.Title, Path: document.Path, URL: document.CanonicalURL, Kind: "document", Selectable: true}
}

func knowledgeSyncNodePage(nodes []enterpriseconnector.DocumentSourceNode, cursor string) (enterpriseconnector.DocumentSourcePage, error) {
	start := 0
	var err error
	if cursor != "" {
		start, err = strconv.Atoi(cursor)
		if err != nil || start < 0 || start > len(nodes) {
			return enterpriseconnector.DocumentSourcePage{}, documentsync.ErrInvalid
		}
	}
	end := min(start+100, len(nodes))
	next := ""
	if end < len(nodes) {
		next = strconv.Itoa(end)
	}
	return enterpriseconnector.DocumentSourcePage{Nodes: append([]enterpriseconnector.DocumentSourceNode{}, nodes[start:end]...), NextCursor: next}, nil
}
func (s *SyncService) Resolve(ctx context.Context, p iam.Principal, input knowledgeSyncResolveRequest) (enterpriseconnector.DocumentSourceNode, error) {
	p, source, err := s.sourceForConfiguration(ctx, p, input.WorkspaceID, input.ConnectorID, input.AuthorizationID)
	if err != nil {
		return enterpriseconnector.DocumentSourceNode{}, err
	}
	if len(input.URL) > 4096 {
		return enterpriseconnector.DocumentSourceNode{}, documentsync.ErrInvalid
	}
	if source.SourceType != "github_wiki" {
		if s.tree == nil {
			return enterpriseconnector.DocumentSourceNode{}, documentsync.ErrInvalid
		}
		node, resolveErr := s.tree.ResolveLink(ctx, source.Authorization.ID, input.WorkspaceID, p.SubjectID, input.URL)
		if resolveErr != nil {
			return node, resolveErr
		}
		_, _, err = s.sourceForConfiguration(ctx, p, input.WorkspaceID, input.ConnectorID, source.Authorization.ID)
		return node, err
	}
	return s.resolveWiki(ctx, p, input)
}
func (s *SyncService) resolveWiki(ctx context.Context, p iam.Principal, input knowledgeSyncResolveRequest) (enterpriseconnector.DocumentSourceNode, error) {
	u, err := url.Parse(strings.TrimSpace(input.URL))
	if err != nil || u.User != nil {
		return enterpriseconnector.DocumentSourceNode{}, documentsync.ErrInvalid
	}
	segments := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(segments) < 3 || segments[2] != "wiki" {
		return enterpriseconnector.DocumentSourceNode{}, documentsync.ErrInvalid
	}
	repository := strings.Join(segments[:2], "/")
	snapshot, err := s.readWikiForConfiguration(ctx, p, input.WorkspaceID, input.ConnectorID, repository)
	if err != nil {
		return enterpriseconnector.DocumentSourceNode{}, err
	}
	for _, document := range snapshot.Documents {
		node, matched := knowledgeSyncWikiLinkNode(u, repository, len(segments) == 3, document)
		if matched {
			return node, nil
		}
	}
	return enterpriseconnector.DocumentSourceNode{}, documentsync.ErrNotFound
}

func knowledgeSyncWikiLinkNode(link *url.URL, repository string, root bool, document githubwiki.Document) (enterpriseconnector.DocumentSourceNode, bool) {
	canonical, err := url.Parse(document.CanonicalURL)
	if err != nil || !strings.EqualFold(canonical.Host, link.Host) || canonical.Scheme != link.Scheme {
		return enterpriseconnector.DocumentSourceNode{}, false
	}
	if root {
		return enterpriseconnector.DocumentSourceNode{ID: "wiki:*", Name: repository + " Wiki", Path: repository + " Wiki", URL: link.String(), Kind: "folder", HasChildren: true, Selectable: true}, true
	}
	if path.Clean(canonical.Path) == path.Clean(link.Path) {
		return enterpriseconnector.DocumentSourceNode{ID: document.Path, Name: document.Title, Path: document.Path, URL: document.CanonicalURL, Kind: "document", Selectable: true}, true
	}
	return enterpriseconnector.DocumentSourceNode{}, false
}
