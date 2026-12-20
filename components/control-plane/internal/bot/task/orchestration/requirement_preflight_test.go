package remotetask

import (
	"context"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/requirement"
)

func TestResolveRequirementSnapshotFreezesLegacyInlineMarkdownForBackendTDD(t *testing.T) {
	store, err := requirement.NewFilesystemStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	manager := &Manager{resolveRequirements: NewRequirementSnapshotResolver(store, nil)}
	request := CreateRequest{FlowID: "backend-tdd", FlowVersion: "2.0.0", Documents: []TaskDocument{{Kind: "prd", Title: "PRD", Source: "inline", Version: "v1", Content: "# Requirement\n\nPersist idempotency."}}}
	if err := manager.resolveRequirementSnapshot(t.Context(), &request, "task-prd"); err != nil {
		t.Fatal(err)
	}
	if request.RequirementSnapshot == nil || len(request.RequirementSnapshot.Documents) != 1 || request.RequirementSnapshot.Documents[0].Role != string(requirement.RolePrimary) {
		t.Fatalf("snapshot = %#v", request.RequirementSnapshot)
	}
}

func TestResolveRequirementSnapshotFailsClosedWithoutConfiguredResolver(t *testing.T) {
	manager := &Manager{}
	request := CreateRequest{FlowID: "backend-tdd", FlowVersion: "2.0.0", Documents: []TaskDocument{{Kind: "prd", Title: "PRD", Source: "inline", Version: "v1", Content: "# Requirement"}}}
	err := manager.resolveRequirementSnapshot(t.Context(), &request, "task-prd")
	if err == nil || !strings.Contains(err.Error(), "requirement snapshot resolver") {
		t.Fatalf("resolveRequirementSnapshot() error = %v", err)
	}
}

func TestResolveRequirementSnapshotPreservesBackendTDD1xHistory(t *testing.T) {
	called := false
	manager := &Manager{resolveRequirements: func(context.Context, CreateRequest, string) (requirement.Snapshot, error) {
		called = true
		return requirement.Snapshot{}, nil
	}}
	request := CreateRequest{FlowID: "backend-tdd", FlowVersion: "1.3.0", Documents: []TaskDocument{{Kind: "prd", Title: "Historical PRD", Source: "inline", Version: "v1", Content: "# Historical requirement"}}}
	if err := manager.resolveRequirementSnapshot(t.Context(), &request, "task-history"); err != nil {
		t.Fatal(err)
	}
	if called || request.RequirementSnapshot != nil {
		t.Fatalf("backend-tdd 1.x unexpectedly required a snapshot: called=%t snapshot=%#v", called, request.RequirementSnapshot)
	}
}
