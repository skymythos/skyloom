package operation

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
)

func TestPersonalRunnerRoutesCannotBeInvokedAsPlatformOperations(t *testing.T) {
	data, err := os.ReadFile("catalog.gen.json")
	if err != nil {
		t.Fatal(err)
	}
	var catalog struct {
		Operations []struct {
			Path               string `json:"path"`
			Executable         bool   `json:"executable"`
			ProtocolLimitation string `json:"protocolLimitation"`
		} `json:"operations"`
	}
	if err := json.Unmarshal(data, &catalog); err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, operation := range catalog.Operations {
		if !strings.HasPrefix(operation.Path, "/api/v1/skybot/personal-runner/") {
			continue
		}
		count++
		if operation.Executable || operation.ProtocolLimitation != "personal_runner_user_or_device_only" {
			t.Errorf("personal Runner route is executable: %s", operation.Path)
		}
	}
	if count != 13 {
		t.Fatalf("expected 13 personal Runner operations, got %d", count)
	}
}

func TestPersonalModelKeyRoutesAreBrowserOnly(t *testing.T) {
	catalog, err := NewCatalog()
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"skybotPersonalModelKeyStatus", "skybotPersonalModelKeySet", "skybotPersonalModelKeyDelete"} {
		definition, _, _, err := catalog.Prepare(id, nil, nil)
		if !errors.Is(err, ErrInvalidOperation) || definition.Executable || definition.ProtocolLimitation != "personal_model_keys_browser_only" {
			t.Errorf("operation %s is not marked browser-only: %+v", id, definition)
		}
	}
}

func TestLocalConnectorRoutesCannotBeInvokedAsPlatformOperations(t *testing.T) {
	catalog, err := NewCatalog()
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{
		"skybotLocalConnectorStatus",
		"skybotLocalConnectorPair",
		"skybotLocalConnectorUnpair",
		"skybotLocalConnectorPickDirectory",
		"skybotLocalConnectorBrowseDirectories",
		"skybotLocalConnectorSaveWorkspaces",
		"skybotLocalConnectorDeviceExchange",
		"skybotLocalConnectorStageDeviceImport",
		"skybotLocalConnectorGetImportStaging",
		"skybotLocalConnectorClearImportStaging",
		"skybotLocalConnectorListFiles",
		"skybotLocalConnectorReadFile",
		"skybotLocalConnectorMutateFile",
		"skybotLocalConnectorGitChanges",
		"skybotLocalConnectorGitDiff",
		"skybotLocalConnectorListJobs",
		"skybotLocalConnectorOpenIDE",
		"skybotLocalConnectorOpenBrowserURL",
		"skybotLocalConnectorConfigureBrowser",
	} {
		definition, _, _, err := catalog.Prepare(id, nil, nil)
		if !errors.Is(err, ErrInvalidOperation) || definition.Executable || definition.ProtocolLimitation != "local_connector_user_or_device_only" {
			t.Errorf("operation %s is not isolated to user/device: %+v", id, definition)
		}
	}
}
