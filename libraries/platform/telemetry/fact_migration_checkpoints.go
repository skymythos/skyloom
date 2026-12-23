package observability

import (
	"context"
	"strings"
	"time"
)

// CheckFactMigrations 只有目标指纹、正式归属和全部预期事实都匹配时才允许跳过。
// 目标清空或TTL删除任意事实后，即使指纹仍在，也必须重新迁移。
func (s *GreptimeFacts) CheckFactMigrations(ctx context.Context, sources []FactMigration) (map[FactMigrationID]bool, error) {
	if err := validateFactMigrations(sources); err != nil {
		return nil, err
	}
	current := map[FactMigrationID]bool{}
	if len(sources) == 0 {
		return current, nil
	}
	matched, err := s.matchFactMigrationMarkers(ctx, sources)
	if err != nil {
		return nil, err
	}
	if err = s.verifyMigrationFlows(ctx, matched, current); err != nil {
		return nil, err
	}
	if err = s.verifyMigrationFacts(ctx, matched, current); err != nil {
		return nil, err
	}
	return current, nil
}

func migrationScopePredicate(source FactMigration, timestamp string) string {
	return "workspace_id=" + sqlLiteral(source.ID.WorkspaceID) + " AND execution_id=" + sqlLiteral(source.ID.ExecutionID) + " AND " + timestamp + "=" + sqlLiteral(source.CreatedAt.UTC().Format(time.RFC3339Nano))
}

func (s *GreptimeFacts) matchFactMigrationMarkers(ctx context.Context, sources []FactMigration) ([]FactMigration, error) {
	predicates := make([]string, 0, len(sources))
	byID := map[FactMigrationID]FactMigration{}
	for _, source := range sources {
		predicates = append(predicates, "("+migrationScopePredicate(source, "created_at")+")")
		byID[source.ID] = source
	}
	rows, err := s.sql(ctx, `SELECT workspace_id,execution_id,fingerprint FROM fusion_fact_migrations_v1 WHERE `+strings.Join(predicates, " OR "))
	if err != nil {
		return nil, err
	}
	matched := []FactMigration{}
	for _, row := range rows {
		id := FactMigrationID{row["workspace_id"], row["execution_id"]}
		if source, ok := byID[id]; ok && row["fingerprint"] == source.Fingerprint {
			matched = append(matched, source)
		}
	}
	return matched, nil
}

func (s *GreptimeFacts) verifyMigrationFlows(ctx context.Context, sources []FactMigration, current map[FactMigrationID]bool) error {
	predicates := []string{}
	for _, source := range sources {
		current[source.ID] = !source.RequireFlow
		if source.RequireFlow {
			predicates = append(predicates, "("+migrationScopePredicate(source, "created_at")+" AND definition_id="+sqlLiteral(source.DefinitionID)+")")
		}
	}
	if len(predicates) == 0 {
		return nil
	}
	rows, err := s.sql(ctx, `SELECT workspace_id,execution_id FROM fusion_flow_executions_v1 WHERE `+strings.Join(predicates, " OR "))
	if err != nil {
		return err
	}
	for _, row := range rows {
		id := FactMigrationID{row["workspace_id"], row["execution_id"]}
		if _, ok := current[id]; ok {
			current[id] = true
		}
	}
	return nil
}

// ConfirmFactMigrations 批量发布完整成功的源快照；失败与未知回执仍可原样重传。
func (s *GreptimeFacts) ConfirmFactMigrations(ctx context.Context, sources []FactMigration) error {
	if err := validateFactMigrations(sources); err != nil {
		return err
	}
	if len(sources) == 0 {
		return nil
	}
	values := make([]string, 0, len(sources))
	for _, source := range sources {
		values = append(values, "("+sqlLiteral(source.CreatedAt.UTC().Format(time.RFC3339Nano))+","+sqlLiteral(source.ID.WorkspaceID)+","+sqlLiteral(source.ID.ExecutionID)+","+sqlLiteral(source.Fingerprint)+")")
	}
	_, err := s.sql(ctx, `INSERT INTO fusion_fact_migrations_v1 (created_at,workspace_id,execution_id,fingerprint) VALUES `+strings.Join(values, ","))
	return err
}
