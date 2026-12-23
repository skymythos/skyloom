package knowledgesync

import (
	"context"
	"errors"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	documentsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync/githubwiki"
)

type knowledgeSyncRunProvider struct {
	service                 *SyncService
	root                    documentsync.SourceRoot
	wikiRequest             *githubwiki.Request
	wikiSnapshot            atomic.Pointer[wikiLookupSnapshot]
	apiDocument             *documentsync.ProviderDocument
	authorizationGeneration uint64
	apiContent              documentsync.ProviderContent
}

func (p *knowledgeSyncRunProvider) ListDocuments(ctx context.Context, _ documentsync.ListRequest) (documentsync.ProviderPage, error) {
	if p.apiDocument != nil {
		return documentsync.ProviderPage{Documents: []documentsync.ProviderDocument{*p.apiDocument}, Complete: true, Incremental: true}, nil
	}
	if p.root.Task.SourceType == "github_wiki" {
		return p.githubDocuments(ctx)
	}
	return p.larkDocuments(ctx)
}
func (p *knowledgeSyncRunProvider) githubDocuments(ctx context.Context) (documentsync.ProviderPage, error) {
	request, err := p.service.wiki.Prepare(ctx, knowledgeSyncWikiRequest(p.root))
	if err != nil {
		return documentsync.ProviderPage{}, err
	}
	p.wikiRequest = &request
	snapshot, err := p.service.wiki.Read(ctx, request)
	if err != nil {
		return documentsync.ProviderPage{}, err
	}
	p.wikiSnapshot.Store(&wikiLookupSnapshot{snapshot: snapshot})
	documents := []documentsync.ProviderDocument{}
	for _, document := range snapshot.Documents {
		if !knowledgeSyncWikiSelected(document.Path, p.root.Task.Selection) {
			continue
		}
		documents = append(documents, documentsync.ProviderDocument{ExternalID: document.Path, Name: document.Title, Path: document.Path, CanonicalURL: document.CanonicalURL, Revision: document.Revision})
	}
	return documentsync.ProviderPage{Documents: documents, Checkpoint: snapshot.Commit, Complete: true}, nil
}
func (p *knowledgeSyncRunProvider) larkDocuments(ctx context.Context) (documentsync.ProviderPage, error) {
	if err := p.prepareLarkSnapshot(ctx); err != nil {
		return documentsync.ProviderPage{}, err
	}
	selected := map[string]documentsync.ProviderDocument{}
	known := map[string]documentsync.ProviderDocument{}
	for _, rule := range knowledgeSyncRules(p.root.Task.Selection) {
		documents, err := p.larkRuleDocuments(ctx, rule)
		if err != nil {
			return documentsync.ProviderPage{}, err
		}
		knowledgeSyncApplyLarkRule(selected, known, rule, documents)
	}
	documents := make([]documentsync.ProviderDocument, 0, len(selected))
	for _, document := range selected {
		documents = append(documents, document)
	}
	sort.Slice(documents, func(i, j int) bool { return documents[i].ExternalID < documents[j].ExternalID })
	return documentsync.ProviderPage{Documents: documents, Complete: true}, nil
}

func (p *knowledgeSyncRunProvider) prepareLarkSnapshot(ctx context.Context) error {
	if p.service.tree == nil {
		return documentsync.ErrInvalid
	}
	if err := p.service.tree.ValidateRoot(ctx, p.root, p.root.Task.OwnerUserID); err != nil {
		return err
	}
	source, err := p.service.sourceForRoot(ctx, p.root)
	if err != nil {
		return err
	}
	if source.Authorization != nil {
		p.authorizationGeneration = source.Authorization.Generation
	}
	return nil
}

func (p *knowledgeSyncRunProvider) larkRuleDocuments(ctx context.Context, rule documentsync.SelectionRule) ([]documentsync.ProviderDocument, error) {
	root := p.root
	root.ExternalRootID = rule.ID
	page, err := p.service.tree.ListDocuments(ctx, documentsync.ListRequest{Root: root})
	if err != nil {
		return nil, err
	}
	if !page.Complete || page.NextCursor != "" {
		return nil, documentsync.ErrInvalid
	}
	return page.Documents, nil
}

func knowledgeSyncApplyLarkRule(selected, known map[string]documentsync.ProviderDocument, rule documentsync.SelectionRule, documents []documentsync.ProviderDocument) {
	for _, document := range documents {
		if !rule.Include {
			delete(selected, document.ExternalID)
			continue
		}
		selected[document.ExternalID] = knowledgeSyncPreferredPath(known, document)
	}
}

func (p *knowledgeSyncRunProvider) FetchDocument(ctx context.Context, input documentsync.FetchRequest) (documentsync.ProviderContent, error) {
	if p.apiDocument != nil {
		return p.apiContent, nil
	}
	if snapshot := p.wikiSnapshot.Load(); snapshot != nil {
		return snapshot.fetch(input.Document.ExternalID)
	}
	return p.service.tree.FetchDocument(ctx, input)
}
func (p *knowledgeSyncRunProvider) Authorize(ctx context.Context) error {
	if p.apiDocument != nil {
		return nil
	}
	if p.wikiRequest != nil {
		return p.service.wiki.Authorize(ctx, *p.wikiRequest)
	}
	if err := p.service.tree.ValidateRoot(ctx, p.root, p.root.Task.OwnerUserID); err != nil {
		return err
	}
	source, err := p.service.sourceForRoot(ctx, p.root)
	if err != nil {
		return err
	}
	if source.Authorization == nil || p.authorizationGeneration != 0 && source.Authorization.Generation != p.authorizationGeneration {
		return documentsync.ErrAuthorization
	}
	return nil
}
func knowledgeSyncRules(selection documentsync.Selection) []documentsync.SelectionRule {
	if len(selection.Rules) > 0 {
		return selection.Rules
	}
	rules := []documentsync.SelectionRule{}
	for _, id := range selection.Include {
		rules = append(rules, documentsync.SelectionRule{ID: id, Include: true})
	}
	for _, id := range selection.Exclude {
		rules = append(rules, documentsync.SelectionRule{ID: id, Include: false})
	}
	return rules
}
func knowledgeSyncWikiSelected(file string, selection documentsync.Selection) bool {
	selected := false
	for _, rule := range knowledgeSyncRules(selection) {
		if rule.ID == "wiki:*" || rule.ID == file || strings.HasSuffix(rule.ID, "/") && strings.HasPrefix(file, rule.ID) {
			selected = rule.Include
		}
	}
	return selected
}
func isKnowledgeSyncUnavailable(err error) bool {
	return errors.Is(err, errKnowledgeSyncSourceUnavailable)
}

func knowledgeSyncPreferredPath(known map[string]documentsync.ProviderDocument, value documentsync.ProviderDocument) documentsync.ProviderDocument {
	old, exists := known[value.ExternalID]
	if exists && (strings.Count(old.Path, "/") > strings.Count(value.Path, "/") || strings.Count(old.Path, "/") == strings.Count(value.Path, "/") && old.Path < value.Path) {
		return old
	}
	known[value.ExternalID] = value
	return value
}

type wikiLookupSnapshot struct {
	snapshot githubwiki.Snapshot
	fetches  atomic.Uint32
	once     sync.Once
	index    atomic.Pointer[map[string]int]
}

func (s *wikiLookupSnapshot) fetch(path string) (documentsync.ProviderContent, error) {
	index := s.index.Load()
	if index == nil && s.fetches.Add(1) >= 8 {
		s.once.Do(func() {
			paths := make(map[string]int, len(s.snapshot.Documents))
			for i, document := range s.snapshot.Documents {
				if _, exists := paths[document.Path]; !exists {
					paths[document.Path] = i
				}
			}
			s.index.Store(&paths)
		})
		index = s.index.Load()
	}
	if index != nil {
		if i, ok := (*index)[path]; ok {
			document := s.snapshot.Documents[i]
			return documentsync.ProviderContent{Body: document.Content, MediaType: document.MediaType}, nil
		}
		return documentsync.ProviderContent{}, documentsync.ErrNotFound
	}
	for _, document := range s.snapshot.Documents {
		if document.Path == path {
			return documentsync.ProviderContent{Body: document.Content, MediaType: document.MediaType}, nil
		}
	}
	return documentsync.ProviderContent{}, documentsync.ErrNotFound
}
