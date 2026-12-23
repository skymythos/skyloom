package observabilityrun_test

import (
	"errors"
	"math"
	"testing"
	"time"

	observabilityrun "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/observability/run"
	observabilityruntest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/observabilityruntest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// 源字段是跨信任边界的数据；任一校验失败都不能创建可查询 Run。
func TestSourceSnapshotRejectsMalformedFactsWithoutWriting(t *testing.T) {
	cases := []struct {
		name   string
		change func(*api.ObservabilitySnapshot)
	}{
		{"schema", func(v *api.ObservabilitySnapshot) { v.SchemaVersion = 2 }},
		{"epoch", func(v *api.ObservabilitySnapshot) { v.SourceEpoch = "" }},
		{"revision", func(v *api.ObservabilitySnapshot) { v.Revision = 0 }},
		{"run id", func(v *api.ObservabilitySnapshot) { v.RunID = "run-unrelated" }},
		{"created time", func(v *api.ObservabilitySnapshot) { v.CreatedAt = time.Time{} }},
		{"started before creation", func(v *api.ObservabilitySnapshot) { v.StartedAt = v.CreatedAt.Add(-time.Second) }},
		{"terminal without end", func(v *api.ObservabilitySnapshot) { v.Status = "succeeded" }},
		{"end before start", func(v *api.ObservabilitySnapshot) {
			end := v.StartedAt.Add(-time.Millisecond)
			v.EndedAt = &end
			v.Status = "failed"
		}},
		{"negative tokens", func(v *api.ObservabilitySnapshot) { v.InputTokens = -1 }},
		{"nonfinite cost", func(v *api.ObservabilitySnapshot) { v.EstimatedCostUSD = math.NaN() }},
		{"unknown status", func(v *api.ObservabilitySnapshot) { v.Status = "finished" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := observabilityruntest.NewMemoryRepository()
			service := observabilityrun.NewService(repo, time.Now)
			snapshot := snapshotFixture()
			tc.change(&snapshot)
			if _, err := service.ApplySourceSnapshot(t.Context(), "owner", snapshot); !errors.Is(err, observabilityrun.ErrInvalidSource) {
				t.Fatalf("invalid snapshot accepted: %v", err)
			}
			if _, err := repo.Get(t.Context(), snapshot.RunID); !errors.Is(err, observabilityrun.ErrRunNotFound) {
				t.Fatalf("invalid snapshot wrote a Run: %v", err)
			}
		})
	}
}
