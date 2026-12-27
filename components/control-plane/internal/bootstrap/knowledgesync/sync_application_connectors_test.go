package knowledgesync

import (
	"errors"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	documentsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync"
)

func TestKnowledgeSyncApplicationCatalogFiltersConnectorKindsAndPermission(t *testing.T) {
	t.Parallel()
	f := newKnowledgeSyncApplicationFixture(t)
	catalog, err := f.service.Catalog(t.Context(), f.owner, knowledgeSyncApplicationWorkspace)
	if err != nil || !catalog.CanManage || catalog.CanManageCapabilities || len(catalog.Sources) != 7 {
		t.Fatalf("catalog=%+v err=%v", catalog, err)
	}
	for _, source := range catalog.Sources {
		if source.SourceType == "gitlab" {
			t.Fatalf("unexpected source=%+v", source)
		}
		if (source.SourceType == "feishu" || source.SourceType == "lark" || source.SourceType == "github_wiki" || source.SourceType == "api") && !source.Available {
			t.Fatalf("expected available source=%+v", source)
		}
		if (source.SourceType == "slack" || source.SourceType == "dingtalk" || source.SourceType == "wecom") && source.Available {
			t.Fatalf("expected unconfigured source unavailable=%+v", source)
		}
	}
	if _, err = f.service.SetCapability(t.Context(), f.owner, knowledgeSyncCapabilityRequest{WorkspaceID: knowledgeSyncApplicationWorkspace, ConnectorID: "enterprise-feishu", ExpectedRevision: 1}); !errors.Is(err, documentsync.ErrAuthorization) {
		t.Fatalf("workspace admin changed global capability: %v", err)
	}
	f.connectors.enabled["feishu"] = false
	catalog, err = f.service.Catalog(t.Context(), f.owner, knowledgeSyncApplicationWorkspace)
	if err != nil {
		t.Fatal(err)
	}
	for _, source := range catalog.Sources {
		if source.ConnectorID == "enterprise-feishu" && (source.Enabled || source.Available || source.BlockedReason == "") {
			t.Fatalf("disabled source=%+v", source)
		}
		if source.SourceType == "api" && !source.Available {
			t.Fatalf("API blocked by Connector state: %+v", source)
		}
	}
	if _, err = f.service.Save(t.Context(), f.owner, f.pullRequest("feishu")); !errors.Is(err, errKnowledgeSyncSourceUnavailable) {
		t.Fatalf("disabled source save err=%v", err)
	}
}

func TestKnowledgeSyncApplicationCapabilityCASAndAPIIsolation(t *testing.T) {
	t.Parallel()
	f := newKnowledgeSyncApplicationFixture(t)
	pull := f.save(t, f.pullRequest("feishu"))
	api := f.save(t, f.apiRequest())
	request := knowledgeSyncCapabilityRequest{WorkspaceID: knowledgeSyncApplicationWorkspace, ConnectorID: "enterprise-feishu", DocumentSyncEnabled: false, ExpectedRevision: 1}
	capability, err := f.service.SetCapability(t.Context(), f.platform, request)
	if err != nil || capability.DocumentSyncEnabled || capability.Revision != 2 {
		t.Fatalf("disabled capability=%+v err=%v", capability, err)
	}
	root, err := f.repository.GetRoot(t.Context(), pull.ID)
	if err != nil || !root.Paused {
		t.Fatalf("root=%+v err=%v", root, err)
	}
	f.importDocument(t, knowledgeSyncImportRequest{WorkspaceID: knowledgeSyncApplicationWorkspace, TaskID: api.ID, ExternalDocumentID: "api-isolated", Title: "API", Content: "API is independent"}, documentsync.ItemImported)
	request.DocumentSyncEnabled = true
	if _, err = f.service.SetCapability(t.Context(), f.platform, request); !errors.Is(err, documentsync.ErrRevision) {
		t.Fatalf("stale capability CAS err=%v", err)
	}
	request.ExpectedRevision = 2
	capability, err = f.service.SetCapability(t.Context(), f.platform, request)
	if err != nil || !capability.DocumentSyncEnabled || capability.Revision != 3 {
		t.Fatalf("enabled capability=%+v err=%v", capability, err)
	}
	if _, err = f.service.SyncRoot(t.Context(), pull.ID); err == nil {
		t.Fatal("global permission reenable silently resumed a paused task")
	}
	target := f.target(t, pull.ID)
	resumed, err := f.service.Control(t.Context(), f.owner, knowledgeSyncControlRequest{WorkspaceID: target.WorkspaceID, TaskID: target.TaskID, ExpectedRevision: target.ExpectedRevision, Action: "resume"})
	if err != nil || resumed.Paused {
		t.Fatalf("resume=%+v err=%v", resumed, err)
	}
	run, err := f.service.Run(t.Context(), f.owner, f.target(t, pull.ID))
	if err != nil || run.Status != documentsync.RunSucceeded || len(run.Items) != 3 {
		t.Fatalf("run=%+v err=%v", run, err)
	}
	request.ConnectorID = "api"
	if _, err = f.service.SetCapability(t.Context(), f.platform, request); !errors.Is(err, documentsync.ErrInvalid) {
		t.Fatalf("API gained a Connector capability toggle: %v", err)
	}
	if err = f.identityRepository.UpsertOrganizationMembership(t.Context(), iam.OrganizationMembership{OrganizationID: iam.DefaultOrganizationID, UserID: f.platform.SubjectID, Role: iam.PlatformRoleOperations}); err != nil {
		t.Fatal(err)
	}
	request.ConnectorID = "enterprise-feishu"
	request.ExpectedRevision = 3
	if _, err = f.service.SetCapability(t.Context(), f.platform, request); !errors.Is(err, documentsync.ErrAuthorization) {
		t.Fatalf("demoted platform admin used stale role: %v", err)
	}
}

func TestKnowledgeSyncApplicationConnectorGenerationRequiresExplicitResume(t *testing.T) {
	t.Parallel()
	for _, change := range []string{"enabled", "exposed"} {
		t.Run(change, func(t *testing.T) {
			f := newKnowledgeSyncApplicationFixture(t)
			task := f.save(t, f.pullRequest("feishu"))
			if change == "enabled" {
				f.connectors.enabled["feishu"] = false
				f.connectors.configRevisions["feishu"]++
			} else {
				definition := f.connectors.definitions["enterprise-feishu"]
				definition.Exposed = false
				definition.Revision++
				f.connectors.definitions[definition.ID] = definition
			}
			if _, err := f.service.SyncRoot(t.Context(), task.ID); !errors.Is(err, errKnowledgeSyncSourceUnavailable) {
				t.Fatalf("disabled execution err=%v", err)
			}
			if change == "enabled" {
				f.connectors.enabled["feishu"] = true
				f.connectors.configRevisions["feishu"]++
			} else {
				definition := f.connectors.definitions["enterprise-feishu"]
				definition.Exposed = true
				definition.Revision++
				f.connectors.definitions[definition.ID] = definition
			}
			projected, err := f.service.Get(t.Context(), f.owner, knowledgeSyncApplicationWorkspace, task.ID)
			if err != nil || !projected.Paused || projected.Phase != "paused" {
				t.Fatalf("reopened=%+v err=%v", projected, err)
			}
			if _, err = f.service.SyncRoot(t.Context(), task.ID); err == nil {
				t.Fatal("Connector reopen bypassed generation confirmation")
			}
			target := f.target(t, task.ID)
			if _, err = f.service.Control(t.Context(), f.owner, knowledgeSyncControlRequest{WorkspaceID: target.WorkspaceID, TaskID: target.TaskID, ExpectedRevision: target.ExpectedRevision, Action: "resume"}); err != nil {
				t.Fatal(err)
			}
			root, err := f.repository.GetRoot(t.Context(), task.ID)
			if err != nil || root.Task.ConnectorRevision != f.connectors.configRevisions["feishu"] || root.Task.ExposureRevision != f.connectors.definitions["enterprise-feishu"].Revision {
				t.Fatalf("confirmed root=%+v err=%v", root, err)
			}
			run, err := f.service.Run(t.Context(), f.owner, f.target(t, task.ID))
			if err != nil || run.Status != documentsync.RunSucceeded {
				t.Fatalf("resumed run=%+v err=%v", run, err)
			}
		})
	}
}
