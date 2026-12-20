package application

import (
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/edition"
)

func requireStartupFailure(t *testing.T, err error, code int, message string) {
	t.Helper()
	failure, ok := errors.AsType[*startupFailure](err)
	if !ok {
		t.Fatalf("error = %v, want startup failure %q", err, message)
	}
	if failure.code != code || failure.message != message {
		t.Fatalf("failure = (%d, %q), want (%d, %q)", failure.code, failure.message, code, message)
	}
}

func validConfigOptions() Options {
	return Options{WorkMode: "all", DriverMode: "kubernetes"}
}

func clearConfigEnvironment(t *testing.T) {
	t.Helper()
	t.Setenv("OTEL_SDK_DISABLED", "true")
	t.Setenv("FUSION_OBSERVABILITY_CAPTURE_CONTENT", "")
	t.Setenv("FUSION_OBSERVABILITY_BACKEND", "")
	t.Setenv("FUSION_OPTIONAL_REQUIREMENT_SOURCES", "")
}

func TestLoadConfigRejectsUnsupportedModes(t *testing.T) {
	clearConfigEnvironment(t)
	cases := []struct {
		name    string
		mutate  func(*Options)
		message string
	}{
		{name: "work mode", mutate: func(opts *Options) { opts.WorkMode = "desktop" }, message: "configure work mode"},
		{name: "execution mode", mutate: func(opts *Options) { opts.DriverMode = "local" }, message: "configure execution mode"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			opts := validConfigOptions()
			tc.mutate(&opts)
			life := newLifecycle()
			defer life.Close()
			_, err := loadConfig(&opts, life)
			requireStartupFailure(t, err, 2, tc.message)
			if len(life.stops) != 0 {
				t.Fatalf("stops = %d, want none before OpenTelemetry starts", len(life.stops))
			}
		})
	}
}

func TestLoadConfigReadsModeAndObservationSettings(t *testing.T) {
	clearConfigEnvironment(t)
	t.Setenv("FUSION_OBSERVABILITY_CAPTURE_CONTENT", " TRUE ")
	t.Setenv("FUSION_OPTIONAL_REQUIREMENT_SOURCES", "lark, Slack,lark")
	opts := validConfigOptions()
	life := newLifecycle()
	cfg, err := loadConfig(&opts, life)
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.captureObservationContent != edition.CaptureObservationContent() {
		t.Fatalf("cfg = %+v, want captureObservationContent=%v", cfg, edition.CaptureObservationContent())
	}
	if cfg.otelRuntime == nil || cfg.observabilityBackend != nil {
		t.Fatalf("otel = %v backend = %v, want runtime and no backend", cfg.otelRuntime, cfg.observabilityBackend)
	}
	if !slices.Equal(cfg.enabledRequirementSources, []string{"lark", "slack"}) {
		t.Fatalf("sources = %v", cfg.enabledRequirementSources)
	}
	if len(life.stops) != 1 {
		t.Fatalf("stops = %d, want the OpenTelemetry shutdown only", len(life.stops))
	}
	life.Close()
}

func TestLoadConfigReportsObservationFailures(t *testing.T) {
	cases := []struct {
		name    string
		env     string
		value   string
		code    int
		message string
	}{
		{name: "backend", env: "FUSION_OBSERVABILITY_BACKEND", value: "unknown", code: 2, message: "configure observability backend"},
		{name: "requirement sources", env: "FUSION_OPTIONAL_REQUIREMENT_SOURCES", value: "jira", code: 1, message: "configure optional requirement sources"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clearConfigEnvironment(t)
			t.Setenv(tc.env, tc.value)
			opts := validConfigOptions()
			life := newLifecycle()
			defer life.Close()
			_, err := loadConfig(&opts, life)
			requireStartupFailure(t, err, tc.code, tc.message)
		})
	}
}

func TestOpenRequirementSnapshotsDefaultsToRuntimeDirectory(t *testing.T) {
	t.Setenv("FUSION_REQUIREMENT_S3_ENDPOINT", "")
	runtimeDir := t.TempDir()
	opts := Options{}
	store, err := openRequirementSnapshotsContext(t.Context(), &opts, runtimeDir)
	if err != nil || store == nil {
		t.Fatalf("store = %v err = %v", store, err)
	}
	want := filepath.Join(runtimeDir, "requirement-snapshots")
	if opts.RequirementSnapshotRoot != want {
		t.Fatalf("root = %q, want %q", opts.RequirementSnapshotRoot, want)
	}
	if info, statErr := os.Stat(want); statErr != nil || !info.IsDir() {
		t.Fatalf("snapshot root not created: %v", statErr)
	}
}

func TestOpenRequirementSnapshotsKeepsExplicitRoot(t *testing.T) {
	t.Setenv("FUSION_REQUIREMENT_S3_ENDPOINT", "")
	opts := Options{RequirementSnapshotRoot: "relative/snapshots"}
	_, err := openRequirementSnapshotsContext(t.Context(), &opts, t.TempDir())
	requireStartupFailure(t, err, 1, "configure Requirement Snapshot filesystem store")
	if opts.RequirementSnapshotRoot != "relative/snapshots" {
		t.Fatalf("root = %q, want the explicit value", opts.RequirementSnapshotRoot)
	}
}

func TestOpenRequirementSnapshotsUsesS3WhenConfigured(t *testing.T) {
	t.Setenv("FUSION_REQUIREMENT_S3_ENDPOINT", "http://127.0.0.1:9000")
	t.Setenv("FUSION_REQUIREMENT_S3_BUCKET", "requirements")
	t.Setenv("FUSION_REQUIREMENT_S3_ACCESS_KEY", "access")
	t.Setenv("FUSION_REQUIREMENT_S3_SECRET_KEY", "secret")
	opts := Options{}
	store, err := openRequirementSnapshotsContext(t.Context(), &opts, t.TempDir())
	if err != nil || store == nil {
		t.Fatalf("store = %v err = %v", store, err)
	}
	if opts.RequirementSnapshotRoot != "" {
		t.Fatalf("root = %q, want unchanged for S3", opts.RequirementSnapshotRoot)
	}
	t.Setenv("FUSION_REQUIREMENT_S3_BUCKET", "")
	_, err = openRequirementSnapshotsContext(t.Context(), &opts, t.TempDir())
	requireStartupFailure(t, err, 1, "configure Requirement Snapshot S3 store")
}

func TestLoadPlatformKey(t *testing.T) {
	t.Setenv("FUSION_ENCRYPTION_KEY_FILE", " ")
	_, _, err := loadPlatformKey()
	requireStartupFailure(t, err, 1, "configure platform encryption key")
	if failure, _ := errors.AsType[*startupFailure](err); failure.err != nil || !slices.Equal(failure.attrs, []any{"error", "FUSION_ENCRYPTION_KEY_FILE is required"}) {
		t.Fatalf("failure = %+v, want the original string error attribute", failure)
	}

	t.Setenv("FUSION_ENCRYPTION_KEY_FILE", filepath.Join(t.TempDir(), "missing.key"))
	_, _, err = loadPlatformKey()
	requireStartupFailure(t, err, 1, "open platform encryption key")

	keyPath := filepath.Join(t.TempDir(), "platform.key")
	if err = os.WriteFile(keyPath, []byte("0123456789abcdef0123456789abcdef"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FUSION_ENCRYPTION_KEY_FILE", keyPath)
	platformKey, keyProvider, err := loadPlatformKey()
	if err != nil || len(platformKey) != 32 || keyProvider == nil {
		t.Fatalf("key = %d bytes provider = %v err = %v", len(platformKey), keyProvider, err)
	}

	ringPath := filepath.Join(t.TempDir(), "keyring.json")
	v2Key := base64.StdEncoding.EncodeToString([]byte("fedcba9876543210fedcba9876543210"))
	ringJSON := `{"active_version":"local-v2","keys":{"local-v2":"` + v2Key + `"}}`
	if err = os.WriteFile(ringPath, []byte(ringJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FUSION_ENCRYPTION_KEYRING_FILE", ringPath)
	_, rotatedProvider, err := loadPlatformKey()
	if err != nil || rotatedProvider == nil || rotatedProvider.Version() != "local-v2" {
		t.Fatalf("rotatedProvider = %v err = %v", rotatedProvider, err)
	}
	ctV1, err := keyProvider.Wrap(t.Context(), []byte("legacy-secret"), []byte("aad"))
	if err != nil {
		t.Fatalf("Wrap v1: %v", err)
	}
	plainV1, err := rotatedProvider.Unwrap(t.Context(), "local-v1", ctV1, []byte("aad"))
	if err != nil || string(plainV1) != "legacy-secret" {
		t.Fatalf("Unwrap historical v1 with rotated keyring = (%q, %v)", plainV1, err)
	}
}

func TestEmbeddingRequirementConfiguration(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, value            string
		present, want, invalid bool
	}{
		{name: "legacy default", want: true},
		{name: "enabled", value: "true", present: true, want: true},
		{name: "disabled", value: "false", present: true},
		{name: "invalid", value: "sensitive-invalid-value", present: true, invalid: true},
		{name: "empty", value: "", present: true, invalid: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := embeddingRequirement(func(string) (string, bool) { return tc.value, tc.present })
			if (err != nil) != tc.invalid || !tc.invalid && got != tc.want {
				t.Fatalf("got=%v err=%v", got, err)
			}
			if err != nil && strings.Contains(err.Error(), tc.value) && tc.value != "" {
				t.Fatal("error leaked configuration value")
			}
		})
	}
}

func TestLoadConfigRejectsInvalidLightRAGDeclaration(t *testing.T) {
	clearConfigEnvironment(t)
	t.Setenv("FUSION_LIGHTRAG_ENABLED", "private-invalid-value")
	opts := validConfigOptions()
	life := newLifecycle()
	defer life.Close()
	_, err := loadConfig(&opts, life)
	requireStartupFailure(t, err, 1, "configure LightRAG deployment")
	if strings.Contains(err.Error(), "private-invalid-value") {
		t.Fatal("startup error leaked configuration value")
	}
	if len(life.stops) != 0 {
		t.Fatal("invalid declaration must fail before starting services")
	}
}
