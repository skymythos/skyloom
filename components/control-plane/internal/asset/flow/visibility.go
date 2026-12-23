package flowregistry

import (
	"context"
	"errors"
)

// ErrAmbiguous 表示同名公开资源存在多个来源，调用方必须明确来源而非随机选择。
var ErrAmbiguous = errors.New("multiple public flow definitions have the same name")

// SelectDefinition 从可见列表选择来源；未指定来源时，本地优先，其次唯一公开资源。
func SelectDefinition(definitions []Definition, workspaceID, name, sourceWorkspaceID string) (Definition, error) {
	var public []Definition
	for _, definition := range definitions {
		if definition.Name != name {
			continue
		}
		if sourceWorkspaceID != "" {
			if definition.WorkspaceID == sourceWorkspaceID {
				return definition, nil
			}
			continue
		}
		if definition.WorkspaceID == workspaceID || definition.WorkspaceID == "" {
			return definition, nil
		}
		if definition.Scope == ScopePublic {
			public = append(public, definition)
		}
	}
	if len(public) > 1 {
		return Definition{}, ErrAmbiguous
	}
	if len(public) == 1 {
		return public[0], nil
	}
	return Definition{}, ErrNotFound
}

func visibleDefinition(definition Definition, workspaceID string) (Definition, bool) {
	if definition.WorkspaceID == workspaceID {
		return definition, true
	}
	if definition.Scope != ScopePublic {
		return Definition{}, false
	}
	definition.Draft = nil
	return definition, true
}

func (r *PostgresRepository) getVisible(ctx context.Context, workspaceID, name string, published bool) (Definition, error) {
	if r == nil || r.pool == nil || workspaceID == "" || name == "" {
		return Definition{}, ErrInvalid
	}
	selected, err := r.visibleSource(ctx, workspaceID, name)
	if err != nil {
		return Definition{}, err
	}
	load := r.loadDefinition
	if published {
		load = r.loadPublishedDefinition
	}
	definition, err := load(ctx, r.pool, selected.WorkspaceID, name)
	if err != nil {
		return Definition{}, err
	}
	visible, ok := visibleDefinition(definition, workspaceID)
	if !ok {
		return Definition{}, ErrNotFound
	}
	return visible, nil
}

func (r *PostgresRepository) visibleSource(ctx context.Context, workspaceID, name string) (Definition, error) {
	rows, err := r.pool.Query(ctx, `SELECT workspace_id FROM workflow_flow_definitions WHERE name=$2 AND (workspace_id=$1 OR scope='public') ORDER BY (workspace_id=$1) DESC,workspace_id`, workspaceID, name)
	if err != nil {
		return Definition{}, err
	}
	defer rows.Close()
	candidates := []Definition{}
	for rows.Next() {
		var source string
		if err = rows.Scan(&source); err != nil {
			return Definition{}, err
		}
		candidates = append(candidates, Definition{WorkspaceID: source, Name: name, Scope: ScopePublic})
	}
	if err = rows.Err(); err != nil {
		return Definition{}, err
	}
	rows.Close()
	return SelectDefinition(candidates, workspaceID, name, "")
}
