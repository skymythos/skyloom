package requirement

import (
	"context"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/testkit/s3fixture"
)

func TestS3StoreWritesContentAddressedCatalogAndDocuments(t *testing.T) {
	fixture := s3fixture.New(t, "requirements")
	store, err := NewS3Store(context.Background(), S3Config{Endpoint: fixture.URL, Bucket: "requirements", Prefix: "tenant-a/requirements", AccessKeyID: "test-access", SecretAccessKey: "test-secret", UsePathStyle: true})
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := NewResolver(store, nil).Freeze(t.Context(), Request{TaskID: "task-s3", Sources: []SourceIntent{{ID: "prd", Role: RolePrimary, Kind: "prd", Title: "PRD", Source: "inline", Version: "v1", Content: "# Frozen requirement"}}})
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := store.Load(t.Context(), snapshot.Ref)
	if err != nil || string(loaded.Files["01-prd.md"]) != "# Frozen requirement" {
		t.Fatalf("Load() = %#v, %v", loaded, err)
	}
	if !fixture.Has("tenant-a/requirements/"+store.catalogKey(snapshot.Ref.SHA256)) || !fixture.Has("tenant-a/requirements/"+store.documentKey(snapshot.Documents[0].SHA256)) || fixture.StagingObjects() != 0 {
		t.Fatalf("S3 content-addressed objects were not committed")
	}
	if !fixture.StaticCredentialsObserved("test-access") || !fixture.PathStyleObserved("tenant-a/requirements") {
		t.Fatal("S3 fixture did not observe signed path-style requests")
	}
	fixture.Put("tenant-a/requirements/"+store.documentKey(snapshot.Documents[0].SHA256), []byte("tampered"))
	if _, err := store.Load(t.Context(), snapshot.Ref); err == nil || !strings.Contains(err.Error(), "integrity") {
		t.Fatalf("tampered S3 document was accepted: %v", err)
	}
	fixture.Put("tenant-a/requirements/"+store.documentKey(snapshot.Documents[0].SHA256), []byte("# Frozen requirement"))
	fixture.Put("tenant-a/requirements/"+store.catalogKey(snapshot.Ref.SHA256), []byte(`{"sha256":"sha256:bad","documents":[]}`))
	if _, err := store.Load(t.Context(), snapshot.Ref); err == nil || !strings.Contains(err.Error(), "catalog") {
		t.Fatalf("tampered S3 catalog was accepted: %v", err)
	}
}

func TestS3StoreRejectsIncompleteStaticConfiguration(t *testing.T) {
	if _, err := NewS3Store(t.Context(), S3Config{Endpoint: "http://127.0.0.1:9000", Bucket: "requirements", AccessKeyID: "access"}); err == nil {
		t.Fatal("incomplete S3 static configuration was accepted")
	}
}
