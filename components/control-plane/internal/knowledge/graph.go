package knowledge

import (
	"context"
	"errors"
	"math"
	"sort"
	"strings"
	"unicode/utf8"
)

var ErrGraphUnsupported = errors.New("knowledge graph is not supported by the backend")

type GraphRequest struct {
	KnowledgeBaseID string `json:"knowledgeBaseId"`
	Query           string `json:"query,omitempty"`
	MaxDepth        int    `json:"maxDepth,omitempty"`
	MaxNodes        int    `json:"maxNodes,omitempty"`
}

type GraphSource struct {
	DocumentID         string `json:"documentId"`
	VersionID          string `json:"versionId"`
	DocumentRevisionID string `json:"documentRevisionId"`
	ChunkID            string `json:"chunkId"`
	Title              string `json:"title"`
	Content            string `json:"content"`
}
type GraphNode struct {
	ID          string        `json:"id"`
	Label       string        `json:"label"`
	EntityType  string        `json:"entityType"`
	Description string        `json:"description"`
	Sources     []GraphSource `json:"sources"`
}
type GraphEdge struct {
	ID          string        `json:"id"`
	Source      string        `json:"source"`
	Target      string        `json:"target"`
	Label       string        `json:"label"`
	Description string        `json:"description"`
	Weight      float64       `json:"weight"`
	Sources     []GraphSource `json:"sources"`
}
type Graph struct {
	Nodes       []GraphNode `json:"nodes"`
	Edges       []GraphEdge `json:"edges"`
	IsTruncated bool        `json:"isTruncated"`
}

// GraphBackend keeps graph capability explicit for backends which only index text.
type GraphBackend interface {
	GetGraph(context.Context, BackendTarget, GraphRequest) (Graph, error)
}

func normalizeGraphRequest(input GraphRequest) (GraphRequest, error) {
	input.KnowledgeBaseID = strings.TrimSpace(input.KnowledgeBaseID)
	input.Query = strings.TrimSpace(input.Query)
	if input.MaxDepth == 0 {
		input.MaxDepth = 2
	}
	if input.MaxNodes == 0 {
		input.MaxNodes = 100
	}
	if input.KnowledgeBaseID == "" || utf8.RuneCountInString(input.Query) > 256 || input.MaxDepth < 1 || input.MaxDepth > 3 || input.MaxNodes < 1 || input.MaxNodes > 200 {
		return input, ErrInvalid
	}
	return input, nil
}

func (s *Service) graphBase(ctx context.Context, principal Principal, id string) (KnowledgeBase, error) {
	if strings.TrimSpace(principal.SubjectID) == "" {
		return KnowledgeBase{}, ErrForbidden
	}
	base, err := s.repository.GetKnowledgeBase(ctx, id)
	if err != nil {
		return base, err
	}
	allowed, err := s.canRead(ctx, principal, base)
	if err != nil {
		return base, err
	}
	if !allowed {
		return base, ErrForbidden
	}
	if base.Status != KnowledgeBaseActive {
		return base, ErrConflict
	}
	return base, nil
}

// GetGraph uses current read authorization, never the caller's supplied namespace.
// Filtering whole records preserves the provenance of merged descriptions.
func (s *Service) GetGraph(ctx context.Context, principal Principal, input GraphRequest) (Graph, error) {
	input, err := normalizeGraphRequest(input)
	if err != nil {
		return Graph{}, err
	}
	base, err := s.graphBase(ctx, principal, input.KnowledgeBaseID)
	if err != nil {
		return Graph{}, err
	}
	backend, ok := s.backend.(GraphBackend)
	if !ok {
		return Graph{}, ErrGraphUnsupported
	}
	target, err := s.backendTargetForBase(ctx, base, CredentialRetrieve)
	if err != nil {
		return Graph{}, err
	}
	result, err := backend.GetGraph(ctx, target, input)
	if err != nil {
		return Graph{}, err
	}
	// A grant or Knowledge Base may have been revoked while the backend was reading.
	if _, err = s.graphBase(ctx, principal, base.ID); err != nil {
		return Graph{}, err
	}
	documents, err := s.repository.ListWorkspaceDocuments(ctx, base.ID)
	if err != nil {
		return Graph{}, err
	}
	published := map[string]DocumentRevision{}
	for _, doc := range documents {
		if doc.KnowledgeBaseID != base.ID || doc.ArchivedAt != nil || doc.PublishedRevisionID == "" {
			continue
		}
		revision, getErr := s.repository.GetDocumentRevision(ctx, doc.PublishedRevisionID)
		if getErr != nil {
			return Graph{}, getErr
		}
		if revision.DocumentID == doc.ID && revision.Status == "ready" {
			published[doc.ID] = revision
		}
	}
	return filterGraph(result, published, input.MaxNodes)
}

func filterGraph(input Graph, published map[string]DocumentRevision, maxNodes int) (Graph, error) {
	output := Graph{Nodes: []GraphNode{}, Edges: []GraphEdge{}, IsTruncated: input.IsTruncated}
	if len(input.Nodes) > maxNodes || len(input.Edges) > 2000 {
		return Graph{}, ErrBackendUnavailable
	}
	sources := func(items []GraphSource) ([]GraphSource, bool) {
		if len(items) == 0 || len(items) > 16 {
			return nil, false
		}
		result := make([]GraphSource, 0, len(items))
		seen := map[string]bool{}
		for _, item := range items {
			revision, ok := published[item.DocumentID]
			if !ok || item.VersionID != revision.ID || item.ChunkID == "" || len(item.ChunkID) > 512 || len(item.Content) > 16384 {
				return nil, false
			}
			key := item.DocumentID + "\x00" + item.VersionID + "\x00" + item.ChunkID
			if seen[key] {
				continue
			}
			seen[key] = true
			item.DocumentRevisionID = revision.ID
			item.Title = revision.Title
			result = append(result, item)
		}
		return result, true
	}
	seenNodes := map[string]bool{}
	kept := map[string]bool{}
	for _, node := range input.Nodes {
		if node.ID == "" || node.Label == "" || len(node.ID) > 1024 || len(node.Label) > 4096 || len(node.EntityType) > 512 || len(node.Description) > 32768 || seenNodes[node.ID] {
			return Graph{}, ErrBackendUnavailable
		}
		seenNodes[node.ID] = true
		clean, ok := sources(node.Sources)
		if !ok {
			output.IsTruncated = true
			continue
		}
		node.Sources = clean
		kept[node.ID] = true
		output.Nodes = append(output.Nodes, node)
	}
	seenEdges := map[string]bool{}
	for _, edge := range input.Edges {
		if edge.ID == "" || len(edge.ID) > 2048 || len(edge.Label) > 4096 || len(edge.Description) > 32768 || math.IsNaN(edge.Weight) || math.IsInf(edge.Weight, 0) || seenEdges[edge.ID] {
			return Graph{}, ErrBackendUnavailable
		}
		seenEdges[edge.ID] = true
		if !kept[edge.Source] || !kept[edge.Target] {
			output.IsTruncated = true
			continue
		}
		clean, ok := sources(edge.Sources)
		if !ok {
			output.IsTruncated = true
			continue
		}
		edge.Sources = clean
		output.Edges = append(output.Edges, edge)
	}
	sort.Slice(output.Nodes, func(i, j int) bool { return output.Nodes[i].ID < output.Nodes[j].ID })
	sort.Slice(output.Edges, func(i, j int) bool { return output.Edges[i].ID < output.Edges[j].ID })
	return output, nil
}
