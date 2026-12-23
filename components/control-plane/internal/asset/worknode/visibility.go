package stageregistry

import (
	"context"
	"errors"
)

// ErrAmbiguous 表示同名公开节点有多个来源，必须明确来源后才能解析。
var ErrAmbiguous = errors.New("multiple public worknode definitions have the same name")

// SelectDefinition 仅从可见定义选择来源；本地同名优先，公开同名歧义失败关闭。
func SelectDefinition(definitions []Definition, workspaceID, name, sourceWorkspaceID string) (Definition, error) {
	bySource := matchingSources(definitions, workspaceID, name)
	if sourceWorkspaceID != "" {
		if found, ok := bySource[sourceWorkspaceID]; ok {
			return found, nil
		}
		return Definition{}, ErrNotFound
	}
	if local, ok := bySource[workspaceID]; ok {
		return local, nil
	}
	if local, ok := bySource[""]; ok {
		return local, nil
	}
	if len(bySource) > 1 {
		return Definition{}, ErrAmbiguous
	}
	for _, unique := range bySource {
		return unique, nil
	}
	return Definition{}, ErrNotFound
}

func matchingSources(definitions []Definition, workspaceID, name string) map[string]Definition {
	bySource := map[string]Definition{}
	for _, definition := range definitions {
		if definition.Name == name && (definition.WorkspaceID == workspaceID || definition.WorkspaceID == "" || definition.Scope == ScopePublic) {
			bySource[definition.WorkspaceID] = definition
		}
	}
	return bySource
}

func (r *PostgresRepository) loadVisible(ctx context.Context, workspaceID string, keys []Definition) ([]Definition, error) {
	result := make([]Definition, 0, len(keys))
	for _, key := range keys {
		definition, err := r.loadDefinition(ctx, r.pool, key.WorkspaceID, key.Name)
		if err != nil {
			return nil, err
		}
		visible, ok := visibleDefinition(definition, workspaceID)
		if ok {
			result = append(result, visible)
		}
	}
	return result, nil
}

func visibleDefinition(definition Definition, workspaceID string) (Definition, bool) {
	if definition.WorkspaceID != workspaceID {
		if definition.Scope != ScopePublic {
			return Definition{}, false
		}
		definition.Draft = nil
	}
	return definition, true
}
