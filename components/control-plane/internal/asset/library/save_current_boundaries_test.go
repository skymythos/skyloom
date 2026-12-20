package assetlibrary_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	assetlibrarytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/assetlibrarytest"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

func TestCurrentSaveRejectsVisibilityAndWorkspaceReassignmentAtomically(t *testing.T) {
	for _, test := range []struct {
		name, workspace string
		scope           assetlibrary.Scope
		want            error
	}{
		{"retired visibility", "", "self", assetlibrary.ErrInvalid},
		{"move source workspace", "other-workspace", assetlibrary.ScopePublic, assetlibrary.ErrForbidden},
	} {
		t.Run(test.name, func(t *testing.T) {
			service, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
			owner := principal("author", "workspace-a", identity.WorkspaceMember)
			content := []byte(`{"mcpServers":{"tools":{"url":"https://mcp.example.test"}}}`)
			created, err := service.Create(t.Context(), owner, assetlibrary.CreateRequest{SaveCurrent: true, Kind: assetlibrary.KindMCP, Name: "guarded", DisplayName: "Guarded", WorkspaceID: "workspace-a", Content: content})
			if err != nil {
				t.Fatal(err)
			}
			_, err = service.SaveDraft(t.Context(), owner, assetlibrary.SaveDraftRequest{SaveCurrent: true, AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, TargetScope: test.scope, WorkspaceID: test.workspace, Content: content, ExpectedRevision: created.Revision})
			if !errors.Is(err, test.want) {
				t.Fatalf("save = %v, want %v", err, test.want)
			}
			stored, err := assetlibrary.GetRepository(service).Get(t.Context(), created.ID)
			if err != nil || !reflect.DeepEqual(stored, created) {
				t.Fatalf("rejected save mutated stored asset: %#v, %v", stored, err)
			}
		})
	}
}

func TestPostgresCurrentDeletionPreservesSnapshotsAndReleasesName(t *testing.T) {
	service, owner, _ := savedPostgresFixture(t)
	content := []byte(`{"mcpServers":{"tools":{"url":"https://first.example.test"}}}`)
	created, err := service.Create(t.Context(), owner, assetlibrary.CreateRequest{SaveCurrent: true, Kind: assetlibrary.KindMCP, Name: "history", DisplayName: "Saved Tools", WorkspaceID: "saved-workspace", Content: content})
	if err != nil {
		t.Fatal(err)
	}
	updated := []byte(`{"mcpServers":{"tools":{"url":"https://second.example.test"}}}`)
	saved, err := service.SaveDraft(t.Context(), owner, assetlibrary.SaveDraftRequest{SaveCurrent: true, AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, Content: updated, ExpectedRevision: created.Revision})
	if err != nil {
		t.Fatal(err)
	}
	ref := automation.CapabilityRef{Kind: automation.CapabilityMCP, AssetID: saved.ID, Version: "current"}
	resolved, err := service.ResolveCapability(t.Context(), owner, "saved-workspace", ref)
	if err != nil || resolved.MCP.URL != "https://second.example.test" {
		t.Fatalf("current did not follow latest save: %#v, %v", resolved, err)
	}
	before, err := assetlibrary.GetRepository(service).Get(t.Context(), saved.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err = service.DeleteDraft(t.Context(), owner, assetlibrary.LifecycleRequest{DeleteSaved: true, AssetID: saved.ID, Scope: assetlibrary.ScopeWorkspace, ExpectedRevision: saved.Revision}); err != nil {
		t.Fatal(err)
	}
	stored, err := assetlibrary.GetRepository(service).Get(t.Context(), saved.ID)
	if err != nil || stored.Status != assetlibrary.StatusDeleted || !reflect.DeepEqual(stored.Releases, before.Releases) {
		t.Fatalf("deletion lost immutable history: %#v, %v", stored, err)
	}
	for _, version := range []string{"current", created.LatestVersion, saved.LatestVersion} {
		ref.Version = version
		if _, err = service.ResolveCapability(t.Context(), owner, "saved-workspace", ref); !errors.Is(err, assetlibrary.ErrNotFound) {
			t.Fatalf("deleted snapshot %s is discoverable: %v", version, err)
		}
	}
	replacement, err := service.Create(t.Context(), owner, assetlibrary.CreateRequest{SaveCurrent: true, Kind: assetlibrary.KindMCP, Name: "history", DisplayName: "Saved Tools", WorkspaceID: "saved-workspace", Content: content})
	if err != nil || replacement.ID == saved.ID {
		t.Fatalf("deleted alias was not released: %#v, %v", replacement, err)
	}
}

func TestPostgresSavedSnapshotConflictRollsBackAggregate(t *testing.T) {
	service, owner, _ := savedPostgresFixture(t)
	created, err := service.Create(t.Context(), owner, assetlibrary.CreateRequest{SaveCurrent: true, Kind: assetlibrary.KindMCP, Name: "immutable", DisplayName: "Saved Tools", WorkspaceID: "saved-workspace", Content: []byte(`{"mcpServers":{"tools":{"url":"https://mcp.example.test"}}}`)})
	if err != nil {
		t.Fatal(err)
	}
	before, err := assetlibrary.GetRepository(service).Get(t.Context(), created.ID)
	if err != nil {
		t.Fatal(err)
	}
	conflicting := before.Clone()
	conflicting.Revision++
	conflicting.DisplayName = "must roll back"
	conflicting.Releases[0].Digest = strings.Repeat("0", 64)
	if _, err = assetlibrary.GetRepository(service).Save(t.Context(), conflicting, before.Revision, "asset.saved"); !errors.Is(err, assetlibrary.ErrVersionExists) {
		t.Fatalf("immutable snapshot conflict = %v", err)
	}
	after, err := assetlibrary.GetRepository(service).Get(t.Context(), created.ID)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("snapshot conflict partially committed aggregate: %#v, %v", after, err)
	}
}

func TestPostgresCurrentSnapshotInsertFailureRollsBackCreateAndSave(t *testing.T) {
	for _, create := range []bool{true, false} {
		t.Run(map[bool]string{true: "create", false: "save"}[create], func(t *testing.T) {
			service, owner, pool := savedPostgresFixture(t)
			request := assetlibrary.CreateRequest{SaveCurrent: true, Kind: assetlibrary.KindMCP, Name: "atomic", DisplayName: "Saved Tools", WorkspaceID: "saved-workspace", Content: []byte(`{"mcpServers":{"tools":{"url":"https://mcp.example.test"}}}`)}
			blockedVersion := "0.0.0-save.1"
			var before assetlibrary.Asset
			var err error
			if !create {
				value, createErr := service.Create(t.Context(), owner, request)
				if createErr != nil {
					t.Fatal(createErr)
				}
				before, err = assetlibrary.GetRepository(service).Get(t.Context(), value.ID)
				if err != nil {
					t.Fatal(err)
				}
				blockedVersion = "0.0.0-save.2"
			}
			// 独立测试数据库拒绝一笔新快照，验证资产、草稿、别名与事件一起回滚。
			if _, err = pool.Exec(t.Context(), `ALTER TABLE marketplace_asset_releases ADD CONSTRAINT reject_snapshot CHECK (version <> '`+blockedVersion+`')`); err != nil {
				t.Fatal(err)
			}
			if create {
				_, err = service.Create(t.Context(), owner, request)
			} else {
				_, err = service.SaveDraft(t.Context(), owner, assetlibrary.SaveDraftRequest{SaveCurrent: true, AssetID: before.ID, Scope: assetlibrary.ScopeWorkspace, TargetScope: assetlibrary.ScopePublic, Content: request.Content, ExpectedRevision: before.Revision})
			}
			if err == nil {
				t.Fatal("snapshot persistence failure was ignored")
			}
			if !create {
				after, loadErr := assetlibrary.GetRepository(service).Get(t.Context(), before.ID)
				if loadErr != nil || !reflect.DeepEqual(before, after) {
					t.Fatalf("failed snapshot changed aggregate: %#v, %v", after, loadErr)
				}
			}
			var assets, drafts, releases, aliases, events int
			err = pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM marketplace_assets),(SELECT count(*) FROM marketplace_asset_drafts),(SELECT count(*) FROM marketplace_asset_releases),(SELECT count(*) FROM marketplace_asset_aliases),(SELECT count(*) FROM marketplace_asset_events)`).Scan(&assets, &drafts, &releases, &aliases, &events)
			want := 0
			if !create {
				want = 1
			}
			if err != nil || assets != want || drafts != want || releases != want || aliases != want || events != want {
				t.Fatalf("partial persistence: assets=%d drafts=%d releases=%d aliases=%d events=%d, want %d: %v", assets, drafts, releases, aliases, events, want, err)
			}
		})
	}
}
