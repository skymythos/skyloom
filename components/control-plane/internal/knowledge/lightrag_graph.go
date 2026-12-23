package knowledge

import (
	"context"
	"errors"
	"net/http"
)

type lightRAGGraphSource struct {
	DocumentID string `json:"document_id"`
	VersionID  string `json:"version_id"`
	ChunkID    string `json:"chunk_id"`
	Content    string `json:"content"`
}

func graphSources(items []lightRAGGraphSource) []GraphSource {
	result := make([]GraphSource, 0, len(items))
	for _, item := range items {
		result = append(result, GraphSource{DocumentID: item.DocumentID, VersionID: item.VersionID, ChunkID: item.ChunkID, Content: item.Content})
	}
	return result
}
func (b *LightRAGBackend) GetGraph(ctx context.Context, target BackendTarget, input GraphRequest) (Graph, error) {
	input, err := normalizeGraphRequest(input)
	if err != nil {
		return Graph{}, err
	}
	label := input.Query
	if label == "" {
		label = "*"
	}
	payload := map[string]any{"label": label, "max_depth": input.MaxDepth, "max_nodes": input.MaxNodes}
	var wire struct {
		Nodes []struct {
			ID          string                `json:"id"`
			Label       string                `json:"label"`
			EntityType  string                `json:"entity_type"`
			Description string                `json:"description"`
			Sources     []lightRAGGraphSource `json:"sources"`
		} `json:"nodes"`
		Edges []struct {
			ID          string                `json:"id"`
			Source      string                `json:"source"`
			Target      string                `json:"target"`
			Label       string                `json:"label"`
			Description string                `json:"description"`
			Weight      float64               `json:"weight"`
			Sources     []lightRAGGraphSource `json:"sources"`
		} `json:"edges"`
		IsTruncated *bool `json:"is_truncated"`
	}
	err = b.doJSON(ctx, target, http.MethodPost, lightRAGInternalPrefix+"/graph", payload, &wire)
	if errors.Is(err, ErrNotFound) {
		return Graph{}, ErrGraphUnsupported
	}
	if err != nil {
		return Graph{}, err
	}
	if wire.Nodes == nil || wire.Edges == nil || wire.IsTruncated == nil || len(wire.Nodes) > input.MaxNodes || len(wire.Edges) > 2000 {
		return Graph{}, ErrBackendUnavailable
	}
	result := Graph{Nodes: []GraphNode{}, Edges: []GraphEdge{}, IsTruncated: *wire.IsTruncated}
	for _, node := range wire.Nodes {
		result.Nodes = append(result.Nodes, GraphNode{ID: node.ID, Label: node.Label, EntityType: node.EntityType, Description: node.Description, Sources: graphSources(node.Sources)})
	}
	for _, edge := range wire.Edges {
		result.Edges = append(result.Edges, GraphEdge{ID: edge.ID, Source: edge.Source, Target: edge.Target, Label: edge.Label, Description: edge.Description, Weight: edge.Weight, Sources: graphSources(edge.Sources)})
	}
	return result, nil
}
