package source

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	sourcev1 "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/source/v1"
)

type initPaths struct{ provider, markerDirectory, volume string }

// RunInit 只用于固定的首个init容器；来源不足时发布不可用结果并允许普通Agent启动。
func RunInit(ctx context.Context) error {
	paths := initPaths{provider: filepath.Join(sourcev1.ProviderMount, sourcev1.ProviderDataKey), markerDirectory: sourcev1.MarkerMount, volume: sourcev1.InitVolumeRoot}
	consumption := sourcev1.Consumption{SchemaVersion: sourcev1.SchemaVersion, Nonce: os.Getenv(sourcev1.NonceEnv), PodUID: os.Getenv(sourcev1.PodUIDEnv)}
	marker := initializeSource(ctx, paths, consumption, 2*time.Minute)
	if err := writeDocument(paths.markerDirectory, sourcev1.MarkerName, marker); err != nil {
		// 缺失marker同样不能授编辑；不使已有的普通Agent运行能力依赖这个可选入口。
		slog.Warn("workspace source marker unavailable", "reason", "source_storage_failed")
	}
	return ctx.Err()
}

func initializeSource(parent context.Context, paths initPaths, consumption sourcev1.Consumption, timeout time.Duration) sourcev1.Marker {
	marker := sourcev1.Marker{SchemaVersion: sourcev1.SchemaVersion, Status: "unavailable", Nonce: consumption.Nonce, PodUID: consumption.PodUID}
	if reason := consumeVolume(paths.volume, consumption); reason != "" {
		marker.Reason = reason
		return marker
	}
	if !validNonce(consumption.Nonce) || consumption.PodUID == "" {
		marker.Reason = "source_mismatch"
		return marker
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	result, raw, reason := awaitProvider(ctx, paths.provider, consumption)
	if reason != "" {
		marker.Reason = reason
		return marker
	}
	if result.Status != "ready" {
		marker.Reason = result.Reason
		return marker
	}
	marker.Status, marker.ProviderDigest = "ready", digest(raw)
	return marker
}

func consumeVolume(name string, consumption sourcev1.Consumption) string {
	root, err := os.OpenRoot(name)
	if err != nil {
		return "source_storage_failed"
	}
	defer func() { _ = root.Close() }()
	if _, err = root.Lstat(sourcev1.VolumeConsumedName); err == nil {
		return "source_already_consumed"
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return "source_storage_failed"
	}
	if err = emptyNewVolume(root); err != nil {
		return "source_unsupported"
	}
	if err = root.Mkdir(sourcev1.VolumeConsumedName, 0o700); err != nil {
		return "source_already_consumed"
	}
	if err = writeDocument(filepath.Join(name, sourcev1.VolumeConsumedName), "consumption.json", consumption); err != nil {
		return "source_storage_failed"
	}
	directory, err := root.Open(".")
	if err != nil {
		return "source_storage_failed"
	}
	if err = errors.Join(directory.Sync(), directory.Close()); err != nil {
		return "source_storage_failed"
	}
	return ""
}

func emptyNewVolume(root *os.Root) error {
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.Name() != "lost+found" || !entry.IsDir() {
			return ErrUnproven
		}
		children, readErr := fs.ReadDir(root.FS(), entry.Name())
		if readErr != nil || len(children) != 0 {
			return ErrUnproven
		}
	}
	return nil
}

func awaitProvider(ctx context.Context, name string, consumption sourcev1.Consumption) (sourcev1.Result, []byte, string) {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		var result sourcev1.Result
		raw, err := readDocument(name, &result)
		if err == nil {
			return result, raw, validateInitResult(result, consumption)
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return result, nil, "source_mismatch"
		}
		select {
		case <-ctx.Done():
			return result, nil, "source_timeout"
		case <-ticker.C:
		}
	}
}

func validateInitResult(result sourcev1.Result, consumption sourcev1.Consumption) string {
	if result.SchemaVersion != sourcev1.SchemaVersion || result.Binding.Nonce != consumption.Nonce || result.Binding.PodUID != consumption.PodUID {
		return "source_mismatch"
	}
	if result.Status == "unavailable" {
		if result.Reason == "source_unsupported" || result.Reason == "source_mismatch" {
			return result.Reason
		}
		return "source_mismatch"
	}
	expected := expectedIdentity{nonce: consumption.Nonce, pod: consumption.PodUID, owner: result.Binding.OwnerID, environment: result.Binding.EnvironmentID, generation: result.Binding.ConsumerGeneration, kind: result.Binding.SourceKind}
	if !validReadySource(result, expected) {
		return "source_mismatch"
	}
	return ""
}
