package assetlibrary_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	assetlibrarytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/assetlibrarytest"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

func TestResourceReviewCurrentAgentValidationFailureDoesNotPersist(t *testing.T) {
	for _, operation := range []string{"create", "save"} {
		t.Run(operation, func(t *testing.T) {
			service, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
			owner := principal("author", "workspace-a", identity.WorkspaceMember)
			var validationError error
			if err := service.SetAgentCapabilityValidator(managedCapabilityValidatorFunc(func(context.Context, identity.Principal, string, []assetlibrary.ManagedCapabilityReference) error {
				return validationError
			})); err != nil {
				t.Fatal(err)
			}
			request := assetlibrary.CreateRequest{SaveCurrent: true, Kind: assetlibrary.KindAgent, Name: "managed-reviewer", DisplayName: "Reviewer", WorkspaceID: "workspace-a", Content: managedRoleContent()}
			var before assetlibrary.Asset
			if operation == "save" {
				var err error
				before, err = service.Create(t.Context(), owner, request)
				if err != nil {
					t.Fatal(err)
				}
			}
			validationError = assetlibrary.ErrInvalid
			var err error
			if operation == "create" {
				_, err = service.Create(t.Context(), owner, request)
			} else {
				_, err = service.SaveDraft(t.Context(), owner, assetlibrary.SaveDraftRequest{SaveCurrent: true, AssetID: before.ID, Scope: assetlibrary.ScopeWorkspace, TargetScope: assetlibrary.ScopePublic, Content: request.Content, ExpectedRevision: before.Revision})
			}
			if !errors.Is(err, validationError) {
				t.Fatalf("current %s did not return validation failure: %v", operation, err)
			}
			stored, err := assetlibrary.GetRepository(service).List(t.Context(), assetlibrary.ListFilter{Scope: assetlibrary.ScopeWorkspace, WorkspaceID: "workspace-a"})
			if err != nil {
				t.Fatal(err)
			}
			if operation == "create" {
				if len(stored) != 0 {
					t.Fatalf("invalid create persisted: %#v", stored)
				}
			} else if len(stored) != 1 || !reflect.DeepEqual(stored[0], before) {
				t.Fatalf("invalid save changed visibility, draft or snapshot: %#v", stored)
			}
		})
	}
}

func TestResourceReviewIncompleteWorkNodeSaveNeverActivates(t *testing.T) {
	for _, test := range []struct {
		name    string
		content []byte
	}{
		{"partial artifact", []byte(`{"apiVersion":"fusion.io/v1alpha1","kind":"WorkNode","metadata":{"name":"review"},"spec":{"title":"Review"}}`)},
		{"different name", workNodeArtifact("other", "1.0.0", "Review the change.")},
	} {
		t.Run(test.name, func(t *testing.T) {
			service, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
			owner := principal("author", "workspace-a", identity.WorkspaceMember)
			created, err := service.Create(t.Context(), owner, assetlibrary.CreateRequest{SaveCurrent: true, Kind: assetlibrary.KindWorkNode, Name: "review", DisplayName: "Review", WorkspaceID: "workspace-a", Content: workNodeArtifact("review", "1.0.0", "Review the change.")})
			if err != nil {
				t.Fatal(err)
			}
			saved, err := service.SaveDraft(t.Context(), owner, assetlibrary.SaveDraftRequest{SaveCurrent: true, AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, Content: test.content, ExpectedRevision: created.Revision})
			if err != nil || saved.LatestVersion != "" || saved.Revision != created.Revision+1 || !reflect.DeepEqual(saved.Releases, created.Releases) {
				t.Fatalf("incomplete WorkNode claimed usability or lost history: %#v, %v", saved, err)
			}
			stored, err := assetlibrary.GetRepository(service).Get(t.Context(), created.ID)
			if err != nil || !reflect.DeepEqual(stored, saved) || !reflect.DeepEqual(stored.Draft.Content, saved.Draft.Content) {
				t.Fatalf("incomplete edits were not saved: %#v, %v", stored, err)
			}
		})
	}
}

func TestResourceReviewCurrentSavePreservesCollidingLegacyVersion(t *testing.T) {
	service, owner, _ := savedPostgresFixture(t)
	firstContent := []byte(`{"mcpServers":{"tools":{"url":"https://first.example.test"}}}`)
	created, err := service.Create(t.Context(), owner, assetlibrary.CreateRequest{Kind: assetlibrary.KindMCP, Scope: assetlibrary.ScopeWorkspace, Name: "legacy-collision", DisplayName: "Legacy", WorkspaceID: "saved-workspace", Content: firstContent})
	if err != nil {
		t.Fatal(err)
	}
	legacy, err := service.Publish(t.Context(), owner, assetlibrary.PublishRequest{AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, Version: "0.0.0-save.3", Notes: "Historical user version", ExpectedRevision: created.Revision})
	if err != nil || legacy.Revision != 2 {
		t.Fatalf("legacy version fixture = %#v, %v", legacy, err)
	}
	secondContent := []byte(`{"mcpServers":{"tools":{"url":"https://second.example.test"}}}`)
	saved, err := service.SaveDraft(t.Context(), owner, assetlibrary.SaveDraftRequest{SaveCurrent: true, AssetID: legacy.ID, Scope: assetlibrary.ScopeWorkspace, Content: secondContent, ExpectedRevision: legacy.Revision})
	if err != nil || saved.LatestVersion != "0.0.0-save.3.0" || len(saved.Releases) != 2 {
		t.Fatalf("save overwrote or collided with user version: %#v, %v", saved, err)
	}
	for _, test := range []struct{ version, url string }{{"0.0.0-save.3", "https://first.example.test"}, {"current", "https://second.example.test"}} {
		resolved, resolveErr := service.ResolveCapability(t.Context(), owner, "saved-workspace", automation.CapabilityRef{Kind: automation.CapabilityMCP, AssetID: saved.ID, Version: test.version})
		if resolveErr != nil || resolved.MCP.URL != test.url {
			t.Fatalf("version %s lost frozen source: %#v, %v", test.version, resolved, resolveErr)
		}
	}
}
