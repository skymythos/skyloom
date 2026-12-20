// Package developmentmetrics 采样开发机容器的 CPU、内存与工作区磁盘用量，提供内存环形快照与可选 OTel 导出。
package developmentmetrics

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	contract "github.com/SkyMythos-ai/fusion-harness/libraries/platform/developmentmetrics"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safeio"
	"go.opentelemetry.io/contrib/exporters/autoexport"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
)

const (
	instrumentationName = "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/developmentmetrics"
	defaultInterval     = 5 * time.Second
	initialDeltaDelay   = 250 * time.Millisecond
	storageCacheTTL     = 30 * time.Second
	maxHistoryPoints    = 720
	maxWalkEntries      = 50000
	gibBytes            = int64(1 << 30)
)

type Config struct {
	Enabled           bool
	ExportOTel        bool
	UserID            string
	EnvironmentID     string
	CPUMillis         int
	StorageGiB        int
	WorkspacePath     string
	ExtraStoragePaths []string
	Interval          time.Duration
}

// Runtime 管理容器资源后台采样、内存环形历史缓冲及可选 OTel 指标导出。
type Runtime struct {
	cancel   context.CancelFunc
	done     chan struct{}
	provider *sdkmetric.MeterProvider

	mu               sync.RWMutex
	sampledAt        time.Time
	storageUsedBytes int64
	points           []contract.RuntimePoint
}

type sample struct {
	at           time.Time
	cpuSeconds   float64
	memoryBytes  int64
	storageBytes int64
}

type sampler struct {
	workspacePath     string
	extraPaths        []string
	storageQuotaBytes int64
	lastWalkAt        time.Time
	lastWalkBytes     int64
}

type otelInstruments struct {
	provider   *sdkmetric.MeterProvider
	cpu        metric.Float64Gauge
	memory     metric.Int64Gauge
	storage    metric.Int64Gauge
	attributes metric.MeasurementOption
}

// Start 启动资源采样循环；当 ExportOTel 为 true 时同步注册 OTel 指标导出器。
func Start(ctx context.Context, config Config) (*Runtime, error) {
	if !config.Enabled {
		return &Runtime{}, nil
	}
	source := newSampler(config)
	return startWithSampler(ctx, config, source.read)
}

func startWithSampler(ctx context.Context, config Config, readSample func(time.Time) (sample, error)) (*Runtime, error) {
	if err := validateConfig(&config); err != nil {
		return nil, err
	}
	var otelOut *otelInstruments
	if config.ExportOTel {
		var err error
		otelOut, err = newOTelInstruments(ctx, config)
		if err != nil {
			return nil, err
		}
	}
	runCtx, cancel := context.WithCancel(ctx)
	runtime := &Runtime{cancel: cancel, done: make(chan struct{})}
	if otelOut != nil {
		runtime.provider = otelOut.provider
	}
	go safego.Run("developmentmetrics.run_loop", func() { runtime.runLoop(runCtx, config, otelOut, readSample) })
	return runtime, nil
}

func validateConfig(config *Config) error {
	if strings.TrimSpace(config.UserID) == "" || strings.TrimSpace(config.EnvironmentID) == "" {
		return errors.New("development metric identity is required")
	}
	if config.Interval <= 0 {
		config.Interval = defaultInterval
	}
	if config.WorkspacePath == "" {
		config.WorkspacePath = "/workspace"
	}
	return nil
}

func newSampler(config Config) *sampler {
	workspacePath := config.WorkspacePath
	if workspacePath == "" {
		workspacePath = "/workspace"
	}
	var quota int64
	if config.StorageGiB > 0 {
		quota = int64(config.StorageGiB) * gibBytes
	}
	return &sampler{
		workspacePath:     workspacePath,
		extraPaths:        append([]string(nil), config.ExtraStoragePaths...),
		storageQuotaBytes: quota,
	}
}

func newOTelInstruments(ctx context.Context, config Config) (*otelInstruments, error) {
	metricReader, err := autoexport.NewMetricReader(ctx)
	if err != nil {
		return nil, err
	}
	res, err := resource.New(ctx, resource.WithFromEnv(), resource.WithTelemetrySDK(), resource.WithProcess(), resource.WithAttributes(
		attribute.String("service.name", "fusion-development-environment"),
	))
	if err != nil && !errors.Is(err, resource.ErrPartialResource) {
		_ = metricReader.Shutdown(ctx)
		return nil, err
	}
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithResource(res), sdkmetric.WithReader(metricReader))
	instruments, err := buildOTelGauges(provider, config)
	if err != nil {
		_ = provider.Shutdown(ctx)
		return nil, err
	}
	return instruments, nil
}

func buildOTelGauges(provider *sdkmetric.MeterProvider, config Config) (*otelInstruments, error) {
	meter := provider.Meter(instrumentationName)
	cpu, err := meter.Float64Gauge("fusion.development.cpu.utilization", metric.WithUnit("1"), metric.WithDescription("Development environment CPU utilization against its own allocation"))
	if err != nil {
		return nil, err
	}
	memory, err := meter.Int64Gauge("fusion.development.memory.usage", metric.WithUnit("By"), metric.WithDescription("Development environment cgroup memory usage"))
	if err != nil {
		return nil, err
	}
	storage, err := meter.Int64Gauge("fusion.development.storage.usage", metric.WithUnit("By"), metric.WithDescription("Development environment workspace filesystem usage"))
	if err != nil {
		return nil, err
	}
	attrs := metric.WithAttributes(
		attribute.String("fusion.user.id", strings.TrimSpace(config.UserID)),
		attribute.String("fusion.development.environment.id", strings.TrimSpace(config.EnvironmentID)),
		attribute.String("fusion.workload.kind", "development_machine"),
		attribute.String("fusion.workload.id", strings.TrimSpace(config.EnvironmentID)),
	)
	return &otelInstruments{provider: provider, cpu: cpu, memory: memory, storage: storage, attributes: attrs}, nil
}

func (runtime *Runtime) runLoop(ctx context.Context, config Config, otelOut *otelInstruments, readSample func(time.Time) (sample, error)) {
	defer close(runtime.done)
	effectiveCPUMillis := effectiveCPULimitMillis(config.CPUMillis)
	cores := float64(effectiveCPUMillis) / 1000
	var previous *sample

	record := func() {
		previous = runtime.collectOnce(ctx, effectiveCPUMillis, cores, previous, otelOut, readSample)
	}
	record()
	runtime.waitAndCollectInitialDelta(ctx, config.Interval, record)

	ticker := time.NewTicker(config.Interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			record()
		}
	}
}

func effectiveCPULimitMillis(configuredMillis int) int {
	if cgroupMillis := readCgroupCPUMillis(); cgroupMillis > 0 {
		return cgroupMillis
	}
	if configuredMillis > 0 {
		return configuredMillis
	}
	return 1000
}

func (runtime *Runtime) waitAndCollectInitialDelta(ctx context.Context, interval time.Duration, record func()) {
	delay := min(initialDeltaDelay, interval)
	if delay <= 0 {
		return
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
		record()
	}
}

func (runtime *Runtime) collectOnce(
	ctx context.Context,
	effectiveCPUMillis int,
	cores float64,
	previous *sample,
	otelOut *otelInstruments,
	readSample func(time.Time) (sample, error),
) *sample {
	current, err := readSample(time.Now().UTC())
	if err != nil {
		slog.Warn("sample development environment resources", "error", err)
		return previous
	}
	var cpuUtil float64
	hasCPU := previous != nil
	if hasCPU {
		cpuUtil = cpuUtilization(*previous, current, cores)
	}
	runtime.recordSample(current, hasCPU, cpuUtil, effectiveCPUMillis)
	if otelOut != nil {
		otelOut.memory.Record(ctx, current.memoryBytes, otelOut.attributes)
		otelOut.storage.Record(ctx, current.storageBytes, otelOut.attributes)
		if hasCPU {
			otelOut.cpu.Record(ctx, cpuUtil, otelOut.attributes)
		}
	}
	return &current
}

func (runtime *Runtime) recordSample(current sample, hasCPU bool, cpuUtil float64, effectiveCPUMillis int) {
	runtime.mu.Lock()
	defer runtime.mu.Unlock()
	runtime.sampledAt = current.at
	runtime.storageUsedBytes = current.storageBytes
	if !hasCPU {
		return
	}
	cpuUsedMillis := int64(math.Round(cpuUtil * float64(effectiveCPUMillis)))
	point := contract.RuntimePoint{
		Timestamp:       current.at,
		CPUUsedMillis:   cpuUsedMillis,
		MemoryUsedBytes: current.memoryBytes,
	}
	if len(runtime.points) >= maxHistoryPoints {
		copy(runtime.points, runtime.points[1:])
		runtime.points[len(runtime.points)-1] = point
		return
	}
	runtime.points = append(runtime.points, point)
}

// Snapshot 返回当前内存中缓存的工作区磁盘用量及最近采样历史点位（不唤醒已休眠服务或触发活动计数）。
func (runtime *Runtime) Snapshot() contract.RuntimeSnapshot {
	if runtime == nil {
		return contract.RuntimeSnapshot{Points: []contract.RuntimePoint{}}
	}
	runtime.mu.RLock()
	defer runtime.mu.RUnlock()
	points := make([]contract.RuntimePoint, len(runtime.points))
	copy(points, runtime.points)
	return contract.RuntimeSnapshot{
		SampledAt:        runtime.sampledAt,
		StorageUsedBytes: runtime.storageUsedBytes,
		Points:           points,
	}
}

// Shutdown 停止采样协程并在超时前刷新导出器。
func (runtime *Runtime) Shutdown(ctx context.Context) error {
	if runtime == nil || runtime.cancel == nil {
		return nil
	}
	runtime.cancel()
	select {
	case <-runtime.done:
	case <-ctx.Done():
		return ctx.Err()
	}
	if runtime.provider == nil {
		return nil
	}
	return runtime.provider.Shutdown(ctx)
}

func (source *sampler) read(at time.Time) (sample, error) {
	cpuSeconds, err := readCPUSeconds()
	if err != nil {
		return sample{}, err
	}
	memoryBytes, err := readCgroupMemoryBytes()
	if err != nil {
		return sample{}, err
	}
	storageBytes, err := source.readStorageBytes(at)
	if err != nil {
		return sample{}, err
	}
	return sample{at: at, cpuSeconds: cpuSeconds, memoryBytes: memoryBytes, storageBytes: storageBytes}, nil
}

func readCgroupMemoryBytes() (int64, error) {
	memoryBytes, err := readIntFile("/sys/fs/cgroup/memory.current")
	if err != nil {
		memoryBytes, err = readIntFile("/sys/fs/cgroup/memory/memory.usage_in_bytes")
	}
	if err != nil {
		return 0, fmt.Errorf("read cgroup memory: %w", err)
	}
	return memoryBytes, nil
}

func readCPUSeconds() (float64, error) {
	file, err := os.Open("/sys/fs/cgroup/cpu.stat")
	if err == nil {
		defer file.Close()
		scanner := safeio.NewLineScanner(file, safeio.DefaultMaxLineBytes)
		for scanner.Scan() {
			fields := strings.Fields(scanner.Text())
			if len(fields) == 2 && fields[0] == "usage_usec" {
				value, parseErr := strconv.ParseFloat(fields[1], 64)
				return value / 1e6, parseErr
			}
		}
		if scanErr := scanner.Err(); scanErr != nil {
			return 0, scanErr
		}
	}
	value, fallbackErr := readIntFile("/sys/fs/cgroup/cpuacct/cpuacct.usage")
	if fallbackErr != nil {
		return 0, fmt.Errorf("read cgroup cpu: %w", errors.Join(err, fallbackErr))
	}
	return float64(value) / 1e9, nil
}

func readIntFile(path string) (int64, error) {
	payload, err := os.ReadFile(path) // #nosec G304 -- 仅读取固定 cgroup 系统文件路径
	if err != nil {
		return 0, err
	}
	return strconv.ParseInt(strings.TrimSpace(string(payload)), 10, 64)
}

func readCgroupCPUMillis() int {
	payload, err := os.ReadFile("/sys/fs/cgroup/cpu.max")
	if err != nil {
		return 0
	}
	return parseCgroupCPUMax(string(payload))
}

func parseCgroupCPUMax(content string) int {
	fields := strings.Fields(content)
	if len(fields) < 2 || fields[0] == "max" {
		return 0
	}
	quota, err := strconv.ParseInt(fields[0], 10, 64)
	if err != nil || quota <= 0 {
		return 0
	}
	period, err := strconv.ParseInt(fields[1], 10, 64)
	if err != nil || period <= 0 {
		return 0
	}
	return int(math.Round(float64(quota) * 1000 / float64(period)))
}

func cpuUtilization(previous, current sample, cores float64) float64 {
	elapsed := current.at.Sub(previous.at).Seconds()
	if elapsed <= 0 || cores <= 0 {
		return 0
	}
	value := (current.cpuSeconds - previous.cpuSeconds) / elapsed / cores
	return math.Max(0, math.Min(1, value))
}
