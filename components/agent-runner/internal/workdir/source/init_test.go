package source

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	sourcev1 "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/source/v1"
)

func TestInitializeSourceConsumesOnlyAnEmptyNewVolume(t *testing.T) {
	for _, name := range []string{"empty", "empty lost+found"} {
		t.Run(name, func(t *testing.T) {
			paths, consumption, raw := initFixture(t)
			if name == "empty lost+found" {
				if err := os.Mkdir(filepath.Join(paths.volume, "lost+found"), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(paths.provider, raw, 0o600); err != nil {
				t.Fatal(err)
			}
			marker := initializeSource(context.Background(), paths, consumption, time.Second)
			if marker.Status != "ready" || marker.Reason != "" || marker.ProviderDigest != digest(raw) {
				t.Fatalf("marker = %#v", marker)
			}
			var stored sourcev1.Consumption
			if _, err := readDocument(filepath.Join(paths.volume, sourcev1.VolumeConsumedName, "consumption.json"), &stored); err != nil || stored != consumption {
				t.Fatalf("consumption=%#v err=%v", stored, err)
			}
		})
	}
}

func TestInitializeSourceRejectsExistingOrPartiallyConsumedVolumeWithoutCleaning(t *testing.T) {
	tests := []struct {
		name   string
		setup  func(string) string
		keep   string
		reason string
	}{
		{"existing workspace", func(root string) string {
			path := filepath.Join(root, "workspace")
			mustWriteTestFile(t, path, "keep")
			return path
		}, "keep", "source_unsupported"},
		{"nonempty lost+found", func(root string) string {
			dir := filepath.Join(root, "lost+found")
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, "keep")
			mustWriteTestFile(t, path, "keep")
			return path
		}, "keep", "source_unsupported"},
		{"half-consumed directory", func(root string) string {
			dir := filepath.Join(root, sourcev1.VolumeConsumedName)
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, "partial")
			mustWriteTestFile(t, path, "partial")
			return path
		}, "partial", "source_already_consumed"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			paths, consumption, raw := initFixture(t)
			preserve := test.setup(paths.volume)
			if err := os.WriteFile(paths.provider, raw, 0o600); err != nil {
				t.Fatal(err)
			}
			marker := initializeSource(context.Background(), paths, consumption, time.Second)
			if marker.Status != "unavailable" || marker.Reason != test.reason {
				t.Fatalf("marker=%#v", marker)
			}
			data, err := os.ReadFile(preserve)
			if err != nil || string(data) != test.keep {
				t.Fatalf("preserved data=%q err=%v", data, err)
			}
		})
	}
}

func TestInitializeSourceNeverConsumesVolumeTwice(t *testing.T) {
	paths, first, raw := initFixture(t)
	if err := os.WriteFile(paths.provider, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	ready := initializeSource(context.Background(), paths, first, time.Second)
	if ready.Status != "ready" {
		t.Fatalf("first marker=%#v", ready)
	}
	for _, pod := range []string{first.PodUID, "pod-replacement"} {
		retry := first
		retry.PodUID = pod
		marker := initializeSource(context.Background(), paths, retry, time.Second)
		if marker.Status != "unavailable" || marker.Reason != "source_already_consumed" {
			t.Fatalf("retry marker=%#v", marker)
		}
	}
}

func TestInitializeSourceFailuresPublishUnavailableAndKeepConsumption(t *testing.T) {
	tests := []struct{ name, document, want string }{
		{"missing provider", "", "source_timeout"},
		{"unknown field", `{"schemaVersion":"fusion.workspace-source/v1","status":"ready","unknown":true}`, "source_mismatch"},
		{"unknown schema", `{"schemaVersion":"other/v9","status":"ready"}`, "source_mismatch"},
		{"trailing JSON", `{}` + ` {}`, "source_mismatch"},
		{"binding mismatch", `{"schemaVersion":"fusion.workspace-source/v1","status":"ready","binding":{"nonce":"bad","podUid":"pod-a"}}`, "source_mismatch"},
		{"provider unavailable", `{"schemaVersion":"fusion.workspace-source/v1","status":"unavailable","reason":"source_unsupported","binding":{"nonce":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","podUid":"pod-a"}}`, "source_unsupported"},
		{"unknown unavailable reason", `{"schemaVersion":"fusion.workspace-source/v1","status":"unavailable","reason":"unknown","binding":{"nonce":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","podUid":"pod-a"}}`, "source_mismatch"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			paths, consumption, _ := initFixture(t)
			if test.document != "" {
				if err := os.WriteFile(paths.provider, []byte(test.document), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			marker := initializeSource(context.Background(), paths, consumption, 5*time.Millisecond)
			if marker.Status != "unavailable" || marker.Reason != test.want || marker.ProviderDigest != "" {
				t.Fatalf("marker=%#v", marker)
			}
			var stored sourcev1.Consumption
			if _, err := readDocument(filepath.Join(paths.volume, sourcev1.VolumeConsumedName, "consumption.json"), &stored); err != nil || stored != consumption {
				t.Fatalf("consumption=%#v err=%v", stored, err)
			}
		})
	}
}

func initFixture(t *testing.T) (initPaths, sourcev1.Consumption, []byte) {
	t.Helper()
	root := t.TempDir()
	paths := initPaths{provider: filepath.Join(root, "provider", sourcev1.ProviderDataKey), markerDirectory: filepath.Join(root, "marker"), volume: filepath.Join(root, "volume")}
	for _, dir := range []string{filepath.Dir(paths.provider), paths.markerDirectory, paths.volume} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	consumption := sourcev1.Consumption{SchemaVersion: sourcev1.SchemaVersion, Nonce: testNonce, PodUID: "pod-a"}
	raw, err := json.Marshal(sourceReadyResult(consumption.Nonce, consumption.PodUID, "owner-a", "env-a", 1))
	if err != nil {
		t.Fatal(err)
	}
	return paths, consumption, raw
}

func mustWriteTestFile(t *testing.T, path, value string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(value), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestInitializeSourceRejectsInvalidRuntimeIdentityAfterConsuming(t *testing.T) {
	paths, consumption, raw := initFixture(t)
	consumption.Nonce = "invalid"
	if err := os.WriteFile(paths.provider, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	marker := initializeSource(context.Background(), paths, consumption, time.Second)
	if marker.Status != "unavailable" || marker.Reason != "source_mismatch" {
		t.Fatalf("marker=%#v", marker)
	}
	if _, err := os.Stat(filepath.Join(paths.volume, sourcev1.VolumeConsumedName)); err != nil {
		t.Fatalf("first-use fact was not retained: %v", err)
	}
}

func TestInitializeSourceReportsMissingVolumeAsUnavailable(t *testing.T) {
	paths, consumption, _ := initFixture(t)
	if err := os.Remove(paths.volume); err != nil {
		t.Fatal(err)
	}
	marker := initializeSource(context.Background(), paths, consumption, time.Second)
	if marker.Status != "unavailable" || marker.Reason != "source_storage_failed" {
		t.Fatalf("marker=%#v", marker)
	}
}
