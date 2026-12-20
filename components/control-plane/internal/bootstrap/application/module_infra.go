package application

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/edition"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/integrations"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/requirement"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	observability "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
)

// startupConfig 是装配在准备运行目录之前读取的运行模式和可观测性配置。
type startupConfig struct {
	embeddingRequired         bool
	captureObservationContent bool
	otelRuntime               *observability.OTelRuntime
	observabilityBackend      observability.Backend
	enabledRequirementSources []string
}

// loadConfig 校验运行模式，启动 OpenTelemetry，并读取可观测性后端和可选需求来源。
func loadConfig(opts *Options, life *lifecycle) (startupConfig, error) {
	if err := validateWorkMode(opts.WorkMode); err != nil {
		return startupConfig{}, failStartup(2, "configure work mode", err)
	}
	if err := validateExecutionMode(opts.DriverMode); err != nil {
		return startupConfig{}, failStartup(2, "configure execution mode", err)
	}
	cfg := startupConfig{}
	var err error
	if cfg.embeddingRequired, err = embeddingRequirement(os.LookupEnv); err != nil {
		return startupConfig{}, failStartup(1, "configure LightRAG deployment", err)
	}
	cfg.captureObservationContent = edition.CaptureObservationContent()
	if cfg.otelRuntime, err = startOpenTelemetry(life, cfg.captureObservationContent); err != nil {
		return startupConfig{}, err
	}
	if cfg.observabilityBackend, err = observability.NewBackend(observability.BackendConfigFromEnvironment(os.LookupEnv)); err != nil {
		return startupConfig{}, failStartup(2, "configure observability backend", err)
	}
	if cfg.enabledRequirementSources, err = parseOptionalRequirementSources(os.Getenv("FUSION_OPTIONAL_REQUIREMENT_SOURCES")); err != nil {
		return startupConfig{}, failStartup(1, "configure optional requirement sources", err)
	}
	return cfg, nil
}

// embeddingRequirement 将显式部署声明转为初始化要求；旧环境缺省时保守要求。
func embeddingRequirement(lookup func(string) (string, bool)) (bool, error) {
	value, present := lookup("FUSION_LIGHTRAG_ENABLED")
	if !present {
		return true, nil
	}
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "true":
		return true, nil
	case "false":
		return false, nil
	default:
		return false, errors.New("FUSION_LIGHTRAG_ENABLED must be true or false")
	}
}

// startOpenTelemetry 创建 OpenTelemetry 运行时，并最先登记它的关闭函数，使它在全部关闭函数之后执行。
func startOpenTelemetry(life *lifecycle, captureContent bool) (*observability.OTelRuntime, error) {
	otelRuntime, err := observability.NewOTelRuntime(life.Context(), observability.OTelConfig{Enabled: observability.OTelEnabledFromEnvironment(os.LookupEnv), ServiceName: "fusion-control-plane", CaptureContent: captureContent})
	if err != nil {
		return nil, failStartup(2, "configure OpenTelemetry", err)
	}
	life.OnStop(func() {
		shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(life.Context()), 10*time.Second)
		defer cancel()
		if shutdownErr := otelRuntime.Shutdown(shutdownCtx); shutdownErr != nil {
			slog.Error("shutdown OpenTelemetry", "error", shutdownErr)
		}
	})
	return otelRuntime, nil
}

// openRequirementSnapshots 配置了 S3 端点时使用 S3，否则使用运行目录下的文件存储。
// opts.RequirementSnapshotRoot 为空且未配置 S3 时，会被改写为运行目录下的默认路径。
func openRequirementSnapshotsContext(ctx context.Context, opts *Options, resolvedRuntimeDir string) (requirement.Store, error) {
	var requirementSnapshots requirement.Store
	var err error
	if endpoint := strings.TrimSpace(os.Getenv("FUSION_REQUIREMENT_S3_ENDPOINT")); endpoint != "" {
		requirementSnapshots, err = requirement.NewS3Store(ctx, requirement.S3Config{Endpoint: endpoint, Bucket: os.Getenv("FUSION_REQUIREMENT_S3_BUCKET"), Prefix: os.Getenv("FUSION_REQUIREMENT_S3_PREFIX"), Region: os.Getenv("FUSION_REQUIREMENT_S3_REGION"), AccessKeyID: os.Getenv("FUSION_REQUIREMENT_S3_ACCESS_KEY"), SecretAccessKey: os.Getenv("FUSION_REQUIREMENT_S3_SECRET_KEY"), SessionToken: os.Getenv("FUSION_REQUIREMENT_S3_SESSION_TOKEN"), UsePathStyle: integrations.ResolveS3UsePathStyle(os.Getenv("FUSION_REQUIREMENT_S3_USE_PATH_STYLE"), endpoint)})
		if err != nil {
			return nil, failStartup(1, "configure Requirement Snapshot S3 store", err)
		}
		return requirementSnapshots, nil
	}
	if strings.TrimSpace(opts.RequirementSnapshotRoot) == "" {
		opts.RequirementSnapshotRoot = filepath.Join(resolvedRuntimeDir, "requirement-snapshots")
	}
	requirementSnapshots, err = requirement.NewFilesystemStore(opts.RequirementSnapshotRoot)
	if err != nil {
		return nil, failStartup(1, "configure Requirement Snapshot filesystem store", err)
	}
	return requirementSnapshots, nil
}

// loadPlatformKey 读取平台加密密钥文件与可选的多版本密钥环，并创建支持无缝轮换的凭据密钥提供者。
func loadPlatformKey() ([]byte, *llmgateway.AESKeyProvider, error) {
	keyPath := strings.TrimSpace(os.Getenv("FUSION_ENCRYPTION_KEY_FILE"))
	if keyPath == "" {
		return nil, nil, failStartup(1, "configure platform encryption key", nil, "error", "FUSION_ENCRYPTION_KEY_FILE is required")
	}
	platformKey, err := llmgateway.LoadEncryptionKey(keyPath)
	if err != nil {
		return nil, nil, failStartup(1, "open platform encryption key", err)
	}
	activeVersion := "local-v1"
	keyring := map[string][]byte{"local-v1": platformKey}
	if ringPath := strings.TrimSpace(os.Getenv("FUSION_ENCRYPTION_KEYRING_FILE")); ringPath != "" {
		ver, extraKeys, ringErr := loadPlatformKeyringFile(ringPath)
		if ringErr != nil {
			return nil, nil, failStartup(1, "open platform encryption keyring", ringErr)
		}
		maps.Copy(keyring, extraKeys)
		activeVersion = ver
	}
	keyProvider, keyErr := llmgateway.NewMultiVersionAESKeyProvider(activeVersion, keyring)
	if keyErr != nil {
		return nil, nil, failStartup(1, "configure credential key provider", keyErr)
	}
	return platformKey, keyProvider, nil
}

func loadPlatformKeyringFile(path string) (string, map[string][]byte, error) {
	// #nosec G304,G703 -- 密钥环文件路径来自受信任的部署环境变量 FUSION_ENCRYPTION_KEYRING_FILE。
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", nil, err
	}
	var doc struct {
		ActiveVersion string            `json:"active_version"`
		Keys          map[string]string `json:"keys"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return "", nil, fmt.Errorf("decode keyring json: %w", err)
	}
	active := strings.TrimSpace(doc.ActiveVersion)
	if active == "" || len(doc.Keys) == 0 {
		return "", nil, errors.New("keyring requires active_version and keys")
	}
	out := make(map[string][]byte, len(doc.Keys))
	for ver, encoded := range doc.Keys {
		decoded, decErr := base64.StdEncoding.DecodeString(strings.TrimSpace(encoded))
		if decErr != nil {
			return "", nil, fmt.Errorf("decode keyring version %q: %w", ver, decErr)
		}
		out[strings.TrimSpace(ver)] = decoded
	}
	return active, out, nil
}
