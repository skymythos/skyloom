package sandboxsettings

import (
	"encoding/json"
	"testing"
	"time"
)

type catalogRow struct {
	configuration []byte
	revision      uint64
	updatedBy     string
	updatedAt     time.Time
}

type workspaceOverrideRow struct {
	workspaceID   string
	configuration []byte
	overridden    bool
	revision      uint64
	updatedBy     string
	updatedAt     time.Time
}

func (row workspaceOverrideRow) Scan(destinations ...any) error {
	*(destinations[0].(*string)) = row.workspaceID
	*(destinations[1].(*[]byte)) = row.configuration
	*(destinations[2].(*bool)) = row.overridden
	*(destinations[3].(*uint64)) = row.revision
	*(destinations[4].(*string)) = row.updatedBy
	*(destinations[5].(*time.Time)) = row.updatedAt
	return nil
}

func (row catalogRow) Scan(destinations ...any) error {
	*(destinations[0].(*[]byte)) = row.configuration
	*(destinations[1].(*uint64)) = row.revision
	*(destinations[2].(*string)) = row.updatedBy
	*(destinations[3].(*time.Time)) = row.updatedAt
	return nil
}

func TestScanCatalogKeepsAuthoritativeRowRevision(t *testing.T) {
	configuration, err := json.Marshal(DefaultCatalog("registry.example/workflow:v1", "registry.example/development:v1"))
	if err != nil {
		t.Fatal(err)
	}
	updatedAt := time.Date(2026, time.August, 23, 12, 0, 0, 0, time.UTC)
	value, err := scanCatalog(catalogRow{configuration: configuration, revision: 7, updatedBy: "database-admin", updatedAt: updatedAt})
	if err != nil {
		t.Fatal(err)
	}
	if value.Revision != 7 || value.UpdatedBy != "database-admin" || !value.UpdatedAt.Equal(updatedAt) {
		t.Fatalf("catalog row metadata was overwritten by configuration JSON: revision=%d updatedBy=%q updatedAt=%s", value.Revision, value.UpdatedBy, value.UpdatedAt)
	}
}

func TestScanWorkspaceOverrideStoresOnlyTaskBoundRuntimeTypes(t *testing.T) {
	catalog := DefaultCatalog("registry.example/workflow:v1", "registry.example/development:v1")
	configuration, err := json.Marshal(WorkspaceCatalogSpec{Workflow: catalog.Workflow, Serverless: catalog.Serverless})
	if err != nil {
		t.Fatal(err)
	}
	updatedAt := time.Date(2026, time.September, 8, 12, 0, 0, 0, time.UTC)
	value, err := scanWorkspaceOverride(workspaceOverrideRow{workspaceID: "workspace-a", configuration: configuration, overridden: true, revision: 4, updatedBy: "workspace-admin", updatedAt: updatedAt})
	if err != nil || !value.Overridden || value.Revision != 4 || value.CatalogSpec.Workflow.Image != catalog.Workflow.Image || value.CatalogSpec.Serverless.Image != catalog.Serverless.Image {
		t.Fatalf("workspace override = %#v, %v", value, err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(configuration, &raw); err != nil {
		t.Fatal(err)
	}
	if _, exists := raw["development"]; exists {
		t.Fatalf("workspace override persisted development: %s", configuration)
	}
}
