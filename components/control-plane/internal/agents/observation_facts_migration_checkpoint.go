package agentsservice

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	observability "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
)

type factMigrationCursor struct{ id, workspace string }
type factMigrationRun struct {
	run         automation.Run
	fingerprint string
}

// 指纹版本覆盖转换算法；源Run、Worker投影或整个journal记录变化均使旧检查点失效。
// journalDigest只用于变化探测，完整canonical值仍由目标逐列证明，不是安全校验摘要。
func factMigrationFingerprint(raw, worker []byte, journalDigest string) (string, error) {
	value, err := json.Marshal(struct {
		Version     int
		Run, Worker json.RawMessage
		Journal     string
	}{1, raw, worker, journalDigest})
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(value)
	return "automation-facts/1:" + hex.EncodeToString(digest[:]), nil
}

func prepareFactMigrationCheckpoints(ctx context.Context, store observability.FactStore) (observability.FactMigrationStore, error) {
	checkpoint, ok := store.(observability.FactMigrationStore)
	if !ok {
		return nil, nil
	}
	return checkpoint, checkpoint.EnsureFactMigrations(ctx)
}

func migrateFactBatch(ctx context.Context, store observability.FactStore, checkpoint observability.FactMigrationStore, batch []factMigrationRun) error {
	if checkpoint == nil {
		for _, source := range batch {
			if err := writeRunFacts(ctx, store, source.run); err != nil {
				return err
			}
		}
		return nil
	}
	sources := migrationBatchSources(store, batch)
	current, err := checkpoint.CheckFactMigrations(ctx, sources)
	if err != nil {
		return err
	}
	completed := []observability.FactMigration{}
	for index, source := range batch {
		if current[sources[index].ID] {
			continue
		}
		if err := writeRunFacts(ctx, store, source.run); err != nil {
			return err
		}
		completed = append(completed, sources[index])
	}
	return checkpoint.ConfirmFactMigrations(ctx, completed)
}

func migrationBatchSources(store observability.FactStore, batch []factMigrationRun) []observability.FactMigration {
	_, supportsFlows := store.(flowFactStore)
	sources := make([]observability.FactMigration, 0, len(batch))
	for _, source := range batch {
		run := source.run
		sources = append(sources, observability.FactMigration{
			ID:          observability.FactMigrationID{WorkspaceID: run.WorkspaceID, ExecutionID: run.ID},
			Fingerprint: source.fingerprint, CreatedAt: run.CreatedAt, DefinitionID: run.DefinitionID,
			RequireFlow: supportsFlows && !run.Trial, Facts: automationFacts(run),
		})
	}
	return sources
}
