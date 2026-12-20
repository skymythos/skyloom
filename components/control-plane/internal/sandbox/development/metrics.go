package developmentenvironment

import (
	"context"
	"errors"
	"math"
	"net/http"
	"strings"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	contract "github.com/SkyMythos-ai/fusion-harness/libraries/platform/developmentmetrics"
)

const (
	gibBytes          = int64(1 << 30)
	mibBytes          = int64(1 << 20)
	maxReturnedPoints = 180
)

type cachedStorageSample struct {
	usedBytes int64
	sampledAt time.Time
}

// EnvironmentMetricPoint 表示单个对齐配额后的历史采样点。
type EnvironmentMetricPoint struct {
	Timestamp                time.Time `json:"timestamp"`
	CPUUsedMillis            int64     `json:"cpuUsedMillis"`
	CPUUtilizationPercent    float64   `json:"cpuUtilizationPercent"`
	MemoryUsedBytes          int64     `json:"memoryUsedBytes"`
	MemoryUtilizationPercent float64   `json:"memoryUtilizationPercent"`
}

// EnvironmentMetrics 表示本人个人云电脑的 CPU、内存与云盘实时用量及历史轨迹。
type EnvironmentMetrics struct {
	EnvironmentID             string                   `json:"environmentId"`
	State                     string                   `json:"state"`
	Window                    string                   `json:"window"`
	SampledAt                 *time.Time               `json:"sampledAt,omitempty"`
	CPULimitMillis            int64                    `json:"cpuLimitMillis"`
	CPUUsedMillis             int64                    `json:"cpuUsedMillis"`
	CPUUtilizationPercent     float64                  `json:"cpuUtilizationPercent"`
	MemoryLimitBytes          int64                    `json:"memoryLimitBytes"`
	MemoryUsedBytes           int64                    `json:"memoryUsedBytes"`
	MemoryUtilizationPercent  float64                  `json:"memoryUtilizationPercent"`
	StorageLimitBytes         int64                    `json:"storageLimitBytes"`
	StorageUsedBytes          int64                    `json:"storageUsedBytes"`
	StorageUtilizationPercent float64                  `json:"storageUtilizationPercent"`
	Points                    []EnvironmentMetricPoint `json:"points"`
}

// Metrics 查询当前本人、指定 ID 的个人云电脑实时资源与历史轨迹；停止态不唤醒实例并保留上次磁盘占用快照。
func (service *Service) Metrics(ctx context.Context, principal identity.Principal, id, window string) (EnvironmentMetrics, error) {
	cleanID := strings.TrimSpace(id)
	if cleanID == "" || !contract.ValidWindow(window) {
		return EnvironmentMetrics{}, ErrInvalid
	}
	record, err := service.owned(ctx, principal, cleanID)
	if err != nil {
		return EnvironmentMetrics{}, err
	}
	metrics := baseEnvironmentMetrics(record, contract.NormalizeWindow(window))
	service.applyCachedStorage(&metrics, record.ID)
	if record.DeletedAt != nil || stoppedRuntime(record) {
		metrics.State = contract.StateStopped
		return metrics, nil
	}
	base, generation, err := service.ConversationWorkspaceEndpoint(ctx, principal)
	if err != nil {
		metrics.State = endpointFailureMetricsState(record, err)
		return metrics, nil
	}
	var snap contract.RuntimeSnapshot
	err = service.requestOwnedRuntimeJSON(ctx, principal, base, generation, http.MethodGet, contract.InternalPath, nil, &snap)
	if err != nil {
		metrics.State = runtimeMetricsErrorState(record, err)
		return metrics, nil
	}
	return service.populateRunningMetrics(metrics, record.ID, snap), nil
}

func baseEnvironmentMetrics(record PersonalEnvironment, window string) EnvironmentMetrics {
	cpuLimit := max(record.CPULimitMillis, record.CPUMillis)
	memLimitMiB := max(record.MemoryLimitMiB, record.MemoryMiB)
	storageLimit := max(int64(record.WorkspaceSizeGiB), 0) * gibBytes
	return EnvironmentMetrics{
		EnvironmentID:     record.ID,
		State:             contract.StateRunning,
		Window:            window,
		CPULimitMillis:    int64(max(cpuLimit, 0)),
		MemoryLimitBytes:  int64(max(memLimitMiB, 0)) * mibBytes,
		StorageLimitBytes: storageLimit,
		Points:            []EnvironmentMetricPoint{},
	}
}

func endpointFailureMetricsState(record PersonalEnvironment, err error) string {
	if errors.Is(err, ErrLifecycle) && record.DesiredState == DesiredRunning {
		return contract.StateStarting
	}
	return contract.StateUnavailable
}

func runtimeMetricsErrorState(record PersonalEnvironment, err error) string {
	if errors.Is(err, ErrArtifactInstallationUnsupported) {
		return contract.StateUnsupported
	}
	if record.ObservedState == StatusCreating || record.ObservedState == StatusStarting {
		return contract.StateStarting
	}
	return contract.StateUnavailable
}

func (service *Service) populateRunningMetrics(metrics EnvironmentMetrics, envID string, snap contract.RuntimeSnapshot) EnvironmentMetrics {
	if snap.StorageUsedBytes >= 0 && !snap.SampledAt.IsZero() {
		service.saveCachedStorage(envID, snap.StorageUsedBytes, snap.SampledAt)
		metrics.StorageUsedBytes = snap.StorageUsedBytes
		metrics.StorageUtilizationPercent = utilizationPercent(snap.StorageUsedBytes, metrics.StorageLimitBytes)
		sampled := snap.SampledAt.UTC()
		metrics.SampledAt = &sampled
	}
	cutoff := service.metricsWindowCutoff(metrics.Window, snap.SampledAt)
	filtered := filterSnapshotPoints(snap.Points, cutoff, metrics.CPULimitMillis, metrics.MemoryLimitBytes)
	metrics.Points = downsampleMetricPoints(filtered, maxReturnedPoints)
	if len(metrics.Points) > 0 {
		latest := metrics.Points[len(metrics.Points)-1]
		metrics.CPUUsedMillis = latest.CPUUsedMillis
		metrics.CPUUtilizationPercent = latest.CPUUtilizationPercent
		metrics.MemoryUsedBytes = latest.MemoryUsedBytes
		metrics.MemoryUtilizationPercent = latest.MemoryUtilizationPercent
	}
	return metrics
}

func (service *Service) metricsWindowCutoff(window string, sampledAt time.Time) time.Time {
	now := service.now().UTC()
	if sampledAt.After(now) {
		now = sampledAt.UTC()
	}
	return now.Add(-contract.WindowDuration(window))
}

func filterSnapshotPoints(points []contract.RuntimePoint, cutoff time.Time, cpuLimitMillis, memLimitBytes int64) []EnvironmentMetricPoint {
	out := make([]EnvironmentMetricPoint, 0, len(points))
	for _, pt := range points {
		if pt.Timestamp.Before(cutoff) {
			continue
		}
		cpuUsed := max(pt.CPUUsedMillis, 0)
		memUsed := max(pt.MemoryUsedBytes, 0)
		out = append(out, EnvironmentMetricPoint{
			Timestamp:                pt.Timestamp.UTC(),
			CPUUsedMillis:            cpuUsed,
			CPUUtilizationPercent:    utilizationPercent(cpuUsed, cpuLimitMillis),
			MemoryUsedBytes:          memUsed,
			MemoryUtilizationPercent: utilizationPercent(memUsed, memLimitBytes),
		})
	}
	return out
}

func downsampleMetricPoints(points []EnvironmentMetricPoint, limit int) []EnvironmentMetricPoint {
	if limit <= 0 || len(points) <= limit {
		return points
	}
	step := float64(len(points)-1) / float64(limit-1)
	out := make([]EnvironmentMetricPoint, 0, limit)
	for i := 0; i < limit-1; i++ {
		idx := int(math.Round(float64(i) * step))
		out = append(out, points[idx])
	}
	out = append(out, points[len(points)-1])
	return out
}

func utilizationPercent(used, limit int64) float64 {
	if used <= 0 || limit <= 0 {
		return 0
	}
	pct := (float64(used) / float64(limit)) * 100
	if pct > 100 {
		pct = 100
	}
	return math.Round(pct*10) / 10
}

func (service *Service) applyCachedStorage(metrics *EnvironmentMetrics, id string) {
	service.storageCacheMu.RLock()
	cached, ok := service.storageCache[id]
	service.storageCacheMu.RUnlock()
	if !ok {
		return
	}
	metrics.StorageUsedBytes = cached.usedBytes
	metrics.StorageUtilizationPercent = utilizationPercent(cached.usedBytes, metrics.StorageLimitBytes)
	sampled := cached.sampledAt.UTC()
	metrics.SampledAt = &sampled
}

func (service *Service) saveCachedStorage(id string, usedBytes int64, sampledAt time.Time) {
	service.storageCacheMu.Lock()
	if service.storageCache == nil {
		service.storageCache = make(map[string]cachedStorageSample)
	}
	service.storageCache[id] = cachedStorageSample{usedBytes: usedBytes, sampledAt: sampledAt}
	service.storageCacheMu.Unlock()
}

func (service *Service) clearCachedStorage(id string) {
	service.storageCacheMu.Lock()
	delete(service.storageCache, id)
	service.storageCacheMu.Unlock()
}
