package connectorbroker

import (
	"context"
	"errors"
	"testing"
	"time"
)

type fakeAccess struct{ err error }

func (f fakeAccess) AuthorizeConnectorTask(context.Context, string, string, string) error {
	return f.err
}

type fakeTaskAccess struct{ err error }

func (f fakeTaskAccess) AuthorizeConnectorRead(context.Context, string, string, string) error {
	return f.err
}

type fakeDocuments struct {
	grant Grant
	doc   ExternalDocument
	reads int
}

func (f *fakeDocuments) ResolveTaskGrant(_ context.Context, request ResolveGrantRequest) (Grant, error) {
	grant := f.grant
	grant.OrganizationID, grant.WorkspaceID, grant.OwnerUserID = request.OrganizationID, request.WorkspaceID, request.UserID
	return grant, nil
}
func (f *fakeDocuments) ValidateTaskGrant(context.Context, Grant) error { return nil }
func (f *fakeDocuments) FetchTaskDocument(context.Context, FetchDocumentRequest) (ExternalDocument, error) {
	f.reads++
	return f.doc, nil
}

func TestDelegationFreezesFirstReadAndHidesProviderCredential(t *testing.T) {
	now := time.Date(2026, 8, 13, 10, 0, 0, 0, time.UTC)
	documents := &fakeDocuments{
		grant: Grant{ConnectionID: "connection-1", Provider: "lark", Revision: 7},
		doc:   ExternalDocument{Provider: "lark", ExternalDocumentID: "doc-1", CanonicalURL: "https://example.larkoffice.com/docx/doc-1", ExternalRevision: "v3", Title: "PRD", Markdown: "# frozen"},
	}
	broker, err := New(Config{Repository: NewMemoryRepository(), Documents: documents, Access: fakeAccess{}, TokenKey: []byte("0123456789abcdef0123456789abcdef"), Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	delegation, err := broker.Delegate(t.Context(), DelegateRequest{TaskID: "task-1", UserID: "user-1", OrganizationID: "org-1", WorkspaceID: "workspace-1", Sources: []Source{{Provider: "lark", URL: "https://example.larkoffice.com/docx/doc-1"}}})
	if err != nil {
		t.Fatal(err)
	}
	first, err := broker.Read(t.Context(), delegation.Token, delegation.Sources[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	documents.doc.Markdown = "# changed upstream"
	second, err := broker.Read(t.Context(), delegation.Token, delegation.Sources[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if documents.reads != 1 || first.Markdown != "# frozen" || second.SHA256 != first.SHA256 || first.GrantRevision != 7 || first.ActorID != "user-1" {
		t.Fatalf("frozen reads = %#v / %#v, provider reads=%d", first, second, documents.reads)
	}
	if delegation.Token == "" || delegation.Token == "provider-secret" {
		t.Fatalf("delegation token = %q", delegation.Token)
	}
	broker.now = func() time.Time { return now.Add(90 * time.Minute) }
	if _, err = broker.Read(t.Context(), delegation.Token, delegation.Sources[0].ID); err != nil {
		t.Fatalf("expected 2h default TTL to stay valid at 90m, got %v", err)
	}
}

func TestDelegationFailsClosedForSourceTaskAndMembership(t *testing.T) {
	now := time.Date(2026, 8, 13, 10, 0, 0, 0, time.UTC)
	documents := &fakeDocuments{grant: Grant{ConnectionID: "connection-1", Provider: "slack", Revision: 1}, doc: ExternalDocument{Provider: "slack", ExternalDocumentID: "file-1", CanonicalURL: "https://files.slack.com/files-pri/T1-F1/prd.md", ExternalRevision: "1", Title: "PRD", Markdown: "body"}}
	repository := NewMemoryRepository()
	broker, err := New(Config{Repository: repository, Documents: documents, Access: fakeAccess{}, TokenKey: []byte("0123456789abcdef0123456789abcdef"), TokenTTL: time.Minute, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	delegation, err := broker.Delegate(t.Context(), DelegateRequest{TaskID: "task-1", UserID: "user-1", OrganizationID: "org-1", WorkspaceID: "workspace-1", Sources: []Source{{Provider: "slack", URL: "https://files.slack.com/files-pri/T1-F1/prd.md"}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = broker.Read(t.Context(), delegation.Token, "unknown"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("unknown source error = %v", err)
	}
	broker.access = fakeAccess{err: errors.New("membership removed")}
	if _, err = broker.Read(t.Context(), delegation.Token, delegation.Sources[0].ID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("membership error = %v", err)
	}
	broker.access = fakeAccess{}
	broker.now = func() time.Time { return now.Add(2 * time.Minute) }
	if _, err = broker.Read(t.Context(), delegation.Token, delegation.Sources[0].ID); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("expired error = %v", err)
	}
}

func TestDelegationFailsClosedAfterTaskEnds(t *testing.T) {
	now := time.Date(2026, 8, 13, 10, 0, 0, 0, time.UTC)
	documents := &fakeDocuments{grant: Grant{ConnectionID: "connection-1", Provider: "lark", Revision: 1}, doc: ExternalDocument{Provider: "lark", ExternalDocumentID: "doc-1", CanonicalURL: "https://example.larkoffice.com/docx/doc-1", Title: "PRD", Markdown: "body"}}
	broker, _ := New(Config{Repository: NewMemoryRepository(), Documents: documents, Access: fakeAccess{}, TaskAccess: fakeTaskAccess{err: errors.New("task ended")}, TokenKey: []byte("0123456789abcdef0123456789abcdef"), Now: func() time.Time { return now }})
	delegation, err := broker.Delegate(t.Context(), DelegateRequest{TaskID: "task-1", UserID: "user-1", OrganizationID: "org-1", WorkspaceID: "workspace-1", Sources: []Source{{Provider: "lark", URL: "https://example.larkoffice.com/docx/doc-1"}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = broker.Read(t.Context(), delegation.Token, delegation.Sources[0].ID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("ended task error = %v", err)
	}
}
