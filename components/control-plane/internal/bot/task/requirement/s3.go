package requirement

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	requirementsnapshot "github.com/SkyMythos-ai/fusion-harness/libraries/execution/requirementsnapshot"
)

// S3Config is process configuration only. Its credentials never cross into a
// Task record or Manifest.
type S3Config = requirementsnapshot.S3Config

// S3Store stores document bytes and their catalog independently by SHA-256.
// The catalog deliberately omits the task-scoped SnapshotID, so the catalog
// itself remains content-addressed and can be safely shared by equal inputs.
type S3Store struct{ objects *requirementsnapshot.S3Store }

type s3Catalog struct {
	SHA256    string     `json:"sha256"`
	Documents []Document `json:"documents"`
}

func NewS3Store(_ context.Context, config S3Config) (*S3Store, error) {
	objects, err := requirementsnapshot.NewS3Store(config)
	if err != nil {
		return nil, err
	}
	return &S3Store{objects: objects}, nil
}

func (store *S3Store) Put(ctx context.Context, snapshot Snapshot, files map[string][]byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if store == nil || store.objects == nil || !safeSnapshotID(snapshot.Ref.SnapshotID) || !validSHA256(snapshot.Ref.SHA256) {
		return errors.New("invalid requirement S3 snapshot")
	}
	if err := validateSnapshot(snapshot, files); err != nil {
		return err
	}
	for _, document := range snapshot.Documents {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := store.objects.PutImmutable(ctx, store.documentKey(document.SHA256), files[document.Path]); err != nil {
			return fmt.Errorf("store requirement document %q: %w", document.ID, err)
		}
	}
	catalog, err := json.Marshal(s3Catalog{SHA256: snapshot.Ref.SHA256, Documents: snapshot.Documents})
	if err != nil {
		return fmt.Errorf("encode requirement catalog: %w", err)
	}
	if len(catalog) > maxSnapshotSize {
		return errors.New("requirement S3 catalog exceeds size limit")
	}
	if err := store.objects.PutImmutable(ctx, store.catalogKey(snapshot.Ref.SHA256), catalog); err != nil {
		return fmt.Errorf("store requirement catalog: %w", err)
	}
	return nil
}

func (store *S3Store) Load(ctx context.Context, ref Ref) (Materialized, error) {
	if err := ctx.Err(); err != nil {
		return Materialized{}, err
	}
	if store == nil || store.objects == nil || !safeSnapshotID(ref.SnapshotID) || !validSHA256(ref.SHA256) {
		return Materialized{}, errors.New("invalid requirement S3 snapshot ref")
	}
	content, err := store.objects.Get(ctx, store.catalogKey(ref.SHA256), maxSnapshotSize)
	if err != nil {
		return Materialized{}, fmt.Errorf("load requirement catalog: %w", err)
	}
	var catalog s3Catalog
	if err := json.Unmarshal(content, &catalog); err != nil || catalog.SHA256 != ref.SHA256 {
		return Materialized{}, errors.New("invalid requirement S3 catalog")
	}
	snapshot := Snapshot{Ref: ref, Documents: catalog.Documents}
	files := make(map[string][]byte, len(snapshot.Documents))
	for _, document := range snapshot.Documents {
		content, err := store.objects.Get(ctx, store.documentKey(document.SHA256), maxDocumentSize)
		if err != nil || digest(content) != document.SHA256 || int64(len(content)) != document.Size {
			return Materialized{}, fmt.Errorf("requirement document %q integrity mismatch", document.ID)
		}
		files[document.Path] = content
	}
	if err := validateSnapshot(snapshot, files); err != nil {
		return Materialized{}, err
	}
	return Materialized{Snapshot: snapshot, Files: files}, nil
}

func (store *S3Store) documentKey(digest string) string {
	return "documents/sha256/" + strings.TrimPrefix(digest, "sha256:")
}

func (store *S3Store) catalogKey(digest string) string {
	return "catalog/sha256/" + strings.TrimPrefix(digest, "sha256:") + ".json"
}

var _ Store = (*S3Store)(nil)
