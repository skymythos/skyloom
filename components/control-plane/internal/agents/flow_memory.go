package agentsservice

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"sort"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/projectmemory"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
)

const (
	flowMemoryPageSize   = 24
	flowMemoryRecallSize = 8
	flowMemoryScopeKind  = "automation"
	flowMemoryCandidate  = "candidate"
	flowMemoryApproved   = "approved"
	flowMemoryRejected   = "rejected"
)

// FlowMemory 将 Automation 经验保存在工作区隔离的统一分层记忆作用域中。
type FlowMemory struct {
	Store     PostgresStore
	Backend   store.Store
	Distiller personalmemory.Distiller
	Lock      projectmemory.MutationLock
}

type FlowMemoryItem struct {
	automation.FlowMemoryEntry
	Status           string `json:"status"`
	SourceAttemptID  string `json:"sourceAttemptId"`
	SourceGeneration uint64 `json:"sourceGeneration"`
	ReviewedBy       string `json:"reviewedBy,omitempty"`
}

type FlowMemoryPage struct {
	Available  bool             `json:"available"`
	Enabled    bool             `json:"enabled"`
	CanEdit    bool             `json:"canEdit"`
	Items      []FlowMemoryItem `json:"items"`
	NextCursor string           `json:"nextCursor"`
}

type FlowMemoryDecision struct {
	WorkspaceID      string `json:"workspaceId"`
	DefinitionID     string `json:"definitionId"`
	MemoryID         string `json:"memoryId"`
	ExpectedRevision uint64 `json:"expectedRevision"`
	Decision         string `json:"decision"`
}

func flowMemoryScope(workspace, definition string) store.Scope {
	return store.Scope{Owner: "automation:" + workspace, Agent: definition, Workspace: workspace, Kind: flowMemoryScopeKind}.Normalize()
}

func flowMemoryItem(doc store.Document) FlowMemoryItem {
	meta := doc.Metadata
	status, _ := meta["review_state"].(string)
	if status == "" {
		status = string(doc.ReviewState)
	}
	node, _ := meta["source_node_id"].(string)
	run, _ := meta["source_run_id"].(string)
	attempt, _ := meta["source_attempt_id"].(string)
	reviewer, _ := meta["reviewed_by"].(string)
	return FlowMemoryItem{
		FlowMemoryEntry: automation.FlowMemoryEntry{
			ID:          doc.ID,
			Revision:    doc.Revision,
			Content:     doc.BodyMarkdown,
			NodeID:      node,
			SourceRunID: run,
		},
		Status:           status,
		SourceAttemptID:  attempt,
		SourceGeneration: metaUint64(meta["source_generation"]),
		ReviewedBy:       reviewer,
	}
}

func metaUint64(v any) uint64 {
	switch n := v.(type) {
	case float64:
		return uint64(max(0, int64(n)))
	case int:
		return uint64(max(0, n))
	case int64:
		return uint64(max(0, n))
	case uint64:
		return n
	default:
		return 0
	}
}

// ListFlowMemory returns only the current Automation's review records.
func (s *Service) ListFlowMemory(ctx context.Context, p iam.Principal, workspace, id, cursor string) (FlowMemoryPage, error) {
	page := FlowMemoryPage{Available: s.Memory != nil, CanEdit: allowed(p, workspace, true) && p.Kind != iam.UserKindService, Items: []FlowMemoryItem{}}
	if _, err := s.GetFlow(ctx, p, workspace, id); err != nil || s.Memory == nil {
		return page, err
	}
	var err error
	page.Enabled, err = s.Memory.Store.flowMemoryEnabled(ctx, workspace, id)
	if err != nil || !page.CanEdit || s.Memory.Backend == nil {
		return page, err
	}
	docs, err := s.Memory.Backend.ListPage(ctx, flowMemoryScope(workspace, id), store.ListQuery{
		Cursor:        cursor,
		Size:          flowMemoryPageSize,
		IncludeHidden: true,
	})
	if errors.Is(err, store.ErrInvalid) {
		return page, ErrInvalid
	}
	for _, doc := range docs.Items {
		if doc.Level == store.LevelCore || doc.Metadata["stage"] == "pending" {
			continue
		}
		page.Items = append(page.Items, flowMemoryItem(doc))
	}
	page.NextCursor = docs.NextCursor
	return page, err
}

// SetFlowMemory enables capture and recall for newly admitted published Runs.
func (s *Service) SetFlowMemory(ctx context.Context, p iam.Principal, workspace, id string, enabled bool) error {
	if err := s.canManageFlowMemory(ctx, p, workspace, id); err != nil {
		return err
	}
	return s.Memory.Store.setFlowMemory(ctx, workspace, id, enabled)
}

func (s *Service) canManageFlowMemory(ctx context.Context, p iam.Principal, workspace, id string) error {
	if !allowed(p, workspace, true) || p.Kind == iam.UserKindService {
		return ErrForbidden
	}
	if _, err := s.GetFlow(ctx, p, workspace, id); err != nil {
		return err
	}
	if s.Memory == nil || s.Memory.Backend == nil {
		return ErrUnavailable
	}
	return nil
}

// ReviewFlowMemory serializes decisions and uses the revision shown in Console.
func (s *Service) ReviewFlowMemory(ctx context.Context, p iam.Principal, cmd FlowMemoryDecision) (FlowMemoryItem, error) {
	if cmd.MemoryID == "" || cmd.ExpectedRevision == 0 || cmd.Decision != flowMemoryApproved && cmd.Decision != flowMemoryRejected {
		return FlowMemoryItem{}, ErrInvalid
	}
	if err := s.canManageFlowMemory(ctx, p, cmd.WorkspaceID, cmd.DefinitionID); err != nil {
		return FlowMemoryItem{}, err
	}
	scope := flowMemoryScope(cmd.WorkspaceID, cmd.DefinitionID)
	var item FlowMemoryItem
	err := s.Memory.Lock(ctx, "flow-memory:"+scope.Workspace+":"+scope.Agent, func() (err error) {
		item, err = s.Memory.review(ctx, scope, p.SubjectID, cmd)
		return err
	})
	return item, err
}

func (m *FlowMemory) review(ctx context.Context, scope store.Scope, user string, cmd FlowMemoryDecision) (FlowMemoryItem, error) {
	doc, err := m.Backend.GetByID(ctx, scope, cmd.MemoryID)
	if errors.Is(err, store.ErrNotFound) || errors.Is(err, store.ErrForbidden) {
		return FlowMemoryItem{}, ErrNotFound
	}
	if err != nil {
		return FlowMemoryItem{}, err
	}
	item := flowMemoryItem(doc)
	if doc.Metadata["stage"] == "pending" {
		return item, ErrConflict
	}
	if item.Status == cmd.Decision && item.ReviewedBy == user {
		return item, nil
	}
	if err := validateFlowMemoryDecision(item, cmd); err != nil {
		return item, err
	}
	meta := maps.Clone(doc.Metadata)
	if meta == nil {
		meta = map[string]any{}
	}
	meta["review_state"] = cmd.Decision
	meta["reviewed_by"] = user
	doc.Metadata = meta
	doc.ReviewState = store.ReviewState(cmd.Decision)
	saved, err := m.Backend.Upsert(ctx, store.UpsertCommand{
		Scope:            scope,
		ExpectedRevision: doc.Revision,
		Actor:            store.Actor{ID: user, Role: "reviewer"},
		Event:            "FLOW_REVIEW_" + cmd.Decision,
		Document:         doc,
	})
	if errors.Is(err, store.ErrConflict) {
		return item, ErrConflict
	}
	return flowMemoryItem(saved), err
}

func validateFlowMemoryDecision(item FlowMemoryItem, cmd FlowMemoryDecision) error {
	if item.Revision != cmd.ExpectedRevision {
		return ErrConflict
	}
	if cmd.Decision == flowMemoryApproved {
		if item.Status != flowMemoryCandidate {
			return ErrConflict
		}
		if !validFlowMemoryText(item.Content) {
			return ErrInvalid
		}
	} else if item.Status != flowMemoryCandidate && item.Status != flowMemoryApproved {
		return ErrConflict
	}
	return nil
}

func (m *FlowMemory) freeze(ctx context.Context, def automation.Definition) (*automation.FlowMemorySnapshot, error) {
	if m == nil || m.Store.Pool == nil {
		return nil, nil
	}
	on, err := m.Store.flowMemoryEnabled(ctx, def.WorkspaceID, def.ID)
	if err != nil {
		return nil, err
	}
	if !on {
		return nil, nil
	}
	if m.Backend == nil {
		return nil, ErrFlowMemoryUnavailable
	}
	snapshot := &automation.FlowMemorySnapshot{Entries: []automation.FlowMemoryEntry{}}
	scope := flowMemoryScope(def.WorkspaceID, def.ID)
	var docs []store.Document
	cursor := ""
	for {
		page, err := m.Backend.ListPage(ctx, scope, store.ListQuery{
			Cursor:  cursor,
			Size:    store.DefaultListPageSize,
			Filters: map[string]any{"review_state": flowMemoryApproved},
		})
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrFlowMemoryUnavailable, err)
		}
		docs = append(docs, page.Items...)
		if page.NextCursor == "" {
			break
		}
		cursor = page.NextCursor
	}
	nodes := make(map[string]bool, len(def.Graph.WorkNodes))
	for _, node := range def.Graph.WorkNodes {
		nodes[node.ID] = true
	}
	for _, doc := range docs {
		item := flowMemoryItem(doc)
		if item.Status == flowMemoryApproved && nodes[item.NodeID] && validFlowMemoryText(item.Content) {
			snapshot.Entries = append(snapshot.Entries, item.FlowMemoryEntry)
		}
	}
	sort.SliceStable(snapshot.Entries, func(i, j int) bool { return snapshot.Entries[i].Revision > snapshot.Entries[j].Revision })
	snapshot.Entries = snapshot.Entries[:min(len(snapshot.Entries), flowMemoryRecallSize)]
	return snapshot, nil
}

func validFlowMemoryText(text string) bool {
	return len(text) <= 2048 && personalmemory.ValidateMemoryContent("Automation", text) == nil
}

func attachFlowMemory(nodes []automation.NodeMaterialization, snapshot *automation.FlowMemorySnapshot) []automation.NodeMaterialization {
	if snapshot == nil || len(snapshot.Entries) == 0 {
		return nodes
	}
	positions := make(map[string]int, len(nodes))
	for i := range nodes {
		positions[nodes[i].NodeID] = i
	}
	for _, entry := range snapshot.Entries {
		i, ok := positions[entry.NodeID]
		if !ok {
			i = len(nodes)
			positions[entry.NodeID] = i
			nodes = append(nodes, automation.NodeMaterialization{NodeID: entry.NodeID})
		}
		nodes[i].Memory = append(nodes[i].Memory, entry)
	}
	return nodes
}
