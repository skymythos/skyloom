package agentsservice

import (
	"testing"
	"time"

	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

// readModelEpoch 是读模型测试的固定时间起点。
var readModelEpoch = time.Date(2026, 10, 9, 8, 0, 0, 0, time.UTC)

// saveFlowRevisions 保存一个流程，并把版本 1 到 published 依次发布。published 为 0 时只保存草稿。
func saveFlowRevisions(t *testing.T, store PostgresStore, id, name string, published uint64) automation.Definition {
	t.Helper()
	def := definition()
	def.ID, def.Name = id, name
	def.UpdatedAt = readModelEpoch.Add(123456789 * time.Nanosecond)
	for revision := uint64(1); revision <= max(published, 1); revision++ {
		def.Revision = revision
		if _, err := store.SaveDefinition(t.Context(), def, revision-1); err != nil {
			t.Fatal(err)
		}
		if revision > published {
			break
		}
		frozen, err := automation.Freeze(def, nil)
		if err != nil {
			t.Fatal(err)
		}
		frozen.PublishedAt = readModelEpoch.Add(time.Duration(revision) * time.Minute)
		if _, err = store.Publish(t.Context(), frozen); err != nil {
			t.Fatal(err)
		}
	}
	return def
}
