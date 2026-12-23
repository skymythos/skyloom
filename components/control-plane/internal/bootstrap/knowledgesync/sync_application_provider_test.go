package knowledgesync

import (
	"errors"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	documentsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync"
)

func TestKnowledgeSyncApplicationOrderedProviderSelections(t *testing.T) {
	t.Parallel()
	for _, source := range []string{"feishu", "lark", "github_wiki"} {
		t.Run(source, func(t *testing.T) {
			f := newKnowledgeSyncApplicationFixture(t)
			input := f.pullRequest(source)
			input.Selection = documentsync.Selection{Include: []string{"ignored-compatibility-value"}, Rules: []documentsync.SelectionRule{{ID: "wiki:root", Include: true}, {ID: "wiki:private", Include: false}, {ID: "docx:public", Include: true}}}
			if source == "github_wiki" {
				input.Selection.Rules = []documentsync.SelectionRule{{ID: "wiki:*", Include: true}, {ID: "private/", Include: false}, {ID: "private/Public.md", Include: true}}
			}
			task := f.save(t, input)
			run, err := f.service.Run(t.Context(), f.owner, f.target(t, task.ID))
			if err != nil || run.Status != documentsync.RunSucceeded || len(run.Items) != 2 {
				t.Fatalf("run=%+v err=%v", run, err)
			}
			for _, item := range run.Items {
				if item.ExternalDocumentID == "secret" || item.ExternalDocumentID == "private/Secret.md" {
					t.Fatalf("excluded document imported: %+v", item)
				}
			}
			documents := f.documents(t)
			if len(documents) != 2 {
				t.Fatalf("documents=%+v", documents)
			}
			for _, document := range documents {
				if string(document.SourceKind) != source {
					t.Fatalf("source lost in target=%+v", document)
				}
			}
			if source == "github_wiki" && f.wiki.reads != 1 {
				t.Fatalf("one run read %d Wiki snapshots", f.wiki.reads)
			}
			if source != "github_wiki" && (len(f.tree.listed) != 3 || f.tree.listed[0] != "wiki:root" || f.tree.listed[1] != "wiki:private" || f.tree.listed[2] != "docx:public") {
				t.Fatalf("rule execution order=%v", f.tree.listed)
			}
		})
	}
}

func TestKnowledgeSyncApplicationRejectsForeignOrRevokedAuthorizationAtSave(t *testing.T) {
	t.Parallel()
	f := newKnowledgeSyncApplicationFixture(t)
	input := f.pullRequest("feishu")
	input.AuthorizationID = "someone-elses-authorization"
	if _, err := f.service.Save(t.Context(), f.owner, input); !errors.Is(err, documentsync.ErrAuthorization) {
		t.Fatalf("foreign authorization err=%v", err)
	}
	connection := f.connectors.connections["feishu"]
	connection.Status = "revoked"
	f.connectors.connections["feishu"] = connection
	input.AuthorizationID = "auth-feishu"
	if _, err := f.service.Save(t.Context(), f.owner, input); !errors.Is(err, documentsync.ErrAuthorization) {
		t.Fatalf("revoked authorization err=%v", err)
	}
	if len(f.documents(t)) != 0 {
		t.Fatal("invalid Save wrote knowledge")
	}
}

func TestKnowledgeSyncApplicationRechecksCurrentAuthorizationBeforeLarkWrite(t *testing.T) {
	t.Parallel()
	for _, change := range []string{"authorization-generation", "authorization-revoked", "connector-generation", "global-capability", "owner-demoted"} {
		t.Run(change, func(t *testing.T) {
			f := newKnowledgeSyncApplicationFixture(t)
			input := f.pullRequest("lark")
			input.Selection.Include = []string{"docx:public"}
			task := f.save(t, input)
			f.tree.beforeFetch = func() {
				switch change {
				case "authorization-generation":
					connection := f.connectors.connections["lark"]
					connection.Revision++
					f.connectors.connections["lark"] = connection
				case "authorization-revoked":
					connection := f.connectors.connections["lark"]
					connection.Status = "revoked"
					f.connectors.connections["lark"] = connection
				case "connector-generation":
					f.connectors.configRevisions["lark"]++
				case "global-capability":
					if _, err := f.repository.SaveCapability(t.Context(), documentsync.Capability{ConnectorID: "enterprise:" + iam.DefaultOrganizationID + ":lark", DocumentSyncEnabled: false}, 1); err != nil {
						t.Fatal(err)
					}
				case "owner-demoted":
					if err := f.identityRepository.UpsertMembership(t.Context(), iam.Membership{UserID: f.owner.SubjectID, WorkspaceID: knowledgeSyncApplicationWorkspace, OrganizationID: iam.DefaultOrganizationID, Role: iam.WorkspaceMember}); err != nil {
						t.Fatal(err)
					}
				}
			}
			run, err := f.service.Run(t.Context(), f.owner, f.target(t, task.ID))
			assertKnowledgeSyncApplicationWriteBlocked(t, f, run, err)
		})
	}
}

func TestKnowledgeSyncApplicationRechecksWikiSnapshotCredentialAndGeneration(t *testing.T) {
	t.Parallel()
	for _, change := range []string{"credential-generation", "credential-revoked", "connector-generation", "exposure-generation", "global-capability"} {
		t.Run(change, func(t *testing.T) {
			f := newKnowledgeSyncApplicationFixture(t)
			task := f.save(t, f.pullRequest("github_wiki"))
			f.wiki.afterRead = func() {
				switch change {
				case "credential-generation":
					f.connectors.credentialRevision++
				case "credential-revoked":
					f.connectors.credentialConfigured = false
				case "connector-generation":
					f.connectors.configRevisions["github"]++
				case "exposure-generation":
					definition := f.connectors.definitions["git-github"]
					definition.Revision++
					f.connectors.definitions[definition.ID] = definition
				case "global-capability":
					if _, err := f.repository.SaveCapability(t.Context(), documentsync.Capability{ConnectorID: "git-github", DocumentSyncEnabled: false}, 1); err != nil {
						t.Fatal(err)
					}
				}
			}
			run, err := f.service.Run(t.Context(), f.owner, f.target(t, task.ID))
			assertKnowledgeSyncApplicationWriteBlocked(t, f, run, err)
		})
	}
}

func assertKnowledgeSyncApplicationWriteBlocked(t *testing.T, f *knowledgeSyncApplicationFixture, run documentsync.SyncRun, err error) {
	t.Helper()
	if err == nil && run.Status == documentsync.RunSucceeded {
		t.Fatalf("changed authorization reported success: %+v", run)
	}
	if len(f.documents(t)) != 0 || f.backend.stores != 0 || f.backend.publishes != 0 {
		t.Fatalf("revoked source wrote knowledge: stores=%d publishes=%d run=%+v err=%v", f.backend.stores, f.backend.publishes, run, err)
	}
}
