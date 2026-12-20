// Package requirement freezes Task requirement sources into a content-addressed
// snapshot before any Sandbox is provisioned.
package requirement

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
)

const (
	maxDocuments    = 12
	maxDocumentSize = 256 << 10
	maxSnapshotSize = 1 << 20
)

type Role string

const (
	RolePrimary      Role = "primary"
	RoleSupplemental Role = "supplemental"
)

type SourceIntent struct {
	ID, Kind, Title, Source, URI, Version, Content string
	Role                                           Role
}

type Request struct {
	TaskID  string
	Sources []SourceIntent
}

type Ref struct {
	SnapshotID string `json:"snapshotId" yaml:"snapshotId"`
	SHA256     string `json:"sha256" yaml:"sha256"`
}

type Document struct {
	ID, Role, Kind, Title, Source, URI, Version, MediaType, Path, SHA256 string
	Size                                                                 int64
}

type Snapshot struct {
	Ref       Ref        `json:"ref"`
	Documents []Document `json:"documents"`
}

type Materialized struct {
	Snapshot
	Files map[string][]byte
}

type ResolvedSource struct {
	Content   []byte
	MediaType string
	Version   string
}

type ExternalResolver interface {
	Resolve(context.Context, SourceIntent) (ResolvedSource, error)
}

type Store interface {
	Put(context.Context, Snapshot, map[string][]byte) error
	Load(context.Context, Ref) (Materialized, error)
}

type Resolver struct {
	store    Store
	external ExternalResolver
}

func NewResolver(store Store, external ExternalResolver) *Resolver {
	return &Resolver{store: store, external: external}
}

func (resolver *Resolver) Freeze(ctx context.Context, request Request) (Snapshot, error) {
	if resolver == nil || resolver.store == nil || strings.TrimSpace(request.TaskID) == "" {
		return Snapshot{}, errors.New("requirement snapshot store and task ID are required")
	}
	if len(request.Sources) == 0 || len(request.Sources) > maxDocuments {
		return Snapshot{}, fmt.Errorf("requirement sources must contain 1 to %d entries", maxDocuments)
	}
	primary := 0
	documents := make([]Document, 0, len(request.Sources))
	files := make(map[string][]byte, len(request.Sources))
	var total int
	for index, intent := range request.Sources {
		intent = normalizedIntent(intent)
		if err := validateIntent(intent); err != nil {
			return Snapshot{}, fmt.Errorf("invalid requirement source %d: %w", index, err)
		}
		if intent.Role == RolePrimary {
			primary++
		}
		content, mediaType, version, err := resolver.content(ctx, intent)
		if err != nil {
			return Snapshot{}, fmt.Errorf("resolve requirement source %q: %w", intent.ID, err)
		}
		content = []byte(strings.TrimSpace(string(content)))
		if len(content) == 0 || len(content) > maxDocumentSize {
			return Snapshot{}, fmt.Errorf("requirement source %q content is empty or exceeds %d bytes", intent.ID, maxDocumentSize)
		}
		total += len(content)
		if total > maxSnapshotSize {
			return Snapshot{}, fmt.Errorf("requirement snapshot exceeds %d bytes", maxSnapshotSize)
		}
		if version != "" {
			intent.Version = version
		}
		if mediaType == "" {
			mediaType = "text/markdown"
		}
		if mediaType != "text/markdown" && mediaType != "text/plain" {
			return Snapshot{}, fmt.Errorf("requirement source %q has unsupported media type %q", intent.ID, mediaType)
		}
		path := fmt.Sprintf("%02d-%s.md", index+1, safeFileName(intent.ID))
		digest := digest(content)
		documents = append(documents, Document{ID: intent.ID, Role: string(intent.Role), Kind: intent.Kind, Title: intent.Title, Source: intent.Source, URI: intent.URI, Version: intent.Version, MediaType: mediaType, Path: path, SHA256: digest, Size: int64(len(content))})
		files[path] = append([]byte(nil), content...)
	}
	if primary != 1 {
		return Snapshot{}, errors.New("requirement sources must contain exactly one primary source")
	}
	sort.Slice(documents, func(i, j int) bool { return documents[i].Path < documents[j].Path })
	digest, err := snapshotDigest(documents)
	if err != nil {
		return Snapshot{}, err
	}
	snapshot := Snapshot{Ref: Ref{SnapshotID: request.TaskID + "-requirements-" + strings.TrimPrefix(digest, "sha256:")[:12], SHA256: digest}, Documents: documents}
	if err := resolver.store.Put(ctx, snapshot, files); err != nil {
		return Snapshot{}, fmt.Errorf("store requirement snapshot: %w", err)
	}
	return snapshot, nil
}

func (resolver *Resolver) content(ctx context.Context, intent SourceIntent) ([]byte, string, string, error) {
	if intent.Content != "" {
		return []byte(intent.Content), "text/markdown", intent.Version, nil
	}
	if resolver.external == nil {
		return nil, "", "", errors.New("external requirement resolver is unavailable")
	}
	value, err := resolver.external.Resolve(ctx, intent)
	return value.Content, value.MediaType, value.Version, err
}

func normalizedIntent(value SourceIntent) SourceIntent {
	value.ID, value.Kind, value.Title, value.Source = strings.TrimSpace(value.ID), strings.ToLower(strings.TrimSpace(value.Kind)), strings.TrimSpace(value.Title), strings.TrimSpace(value.Source)
	value.URI, value.Version, value.Content = strings.TrimSpace(value.URI), strings.TrimSpace(value.Version), strings.TrimSpace(value.Content)
	value.Role = Role(strings.ToLower(strings.TrimSpace(string(value.Role))))
	return value
}

func validateIntent(value SourceIntent) error {
	if value.ID == "" || value.Title == "" || value.Source == "" || value.Version == "" || (value.Role != RolePrimary && value.Role != RoleSupplemental) {
		return errors.New("id, role, title, source, and version are required")
	}
	if value.Kind != "prd" && value.Kind != "td" && value.Kind != "attachment" && value.Kind != "work-item" {
		return fmt.Errorf("unsupported kind %q", value.Kind)
	}
	if (value.Content == "") == (value.URI == "") {
		return errors.New("exactly one of content or URI is required")
	}
	return nil
}

func digest(content []byte) string {
	sum := sha256.Sum256(content)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func snapshotDigest(documents []Document) (string, error) {
	canonical, err := json.Marshal(documents)
	if err != nil {
		return "", fmt.Errorf("encode requirement snapshot: %w", err)
	}
	return digest(canonical), nil
}

func safeFileName(value string) string {
	value = strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			return r
		}
		return '-'
	}, value)
	return strings.Trim(value, "-.")
}

type FilesystemStore struct{ root string }

func NewFilesystemStore(root string) (*FilesystemStore, error) {
	if strings.TrimSpace(root) == "" || !filepath.IsAbs(root) {
		return nil, errors.New("absolute requirement snapshot root is required")
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, err
	}
	if err := requireDirectory(root); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(root, "snapshots"), 0o700); err != nil {
		return nil, err
	}
	if err := requireDirectory(filepath.Join(root, "snapshots")); err != nil {
		return nil, err
	}
	return &FilesystemStore{root: root}, nil
}

func (store *FilesystemStore) Put(ctx context.Context, snapshot Snapshot, files map[string][]byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if store == nil || !safeSnapshotID(snapshot.Ref.SnapshotID) || !validSHA256(snapshot.Ref.SHA256) {
		return errors.New("invalid requirement snapshot")
	}
	if err := validateSnapshot(snapshot, files); err != nil {
		return err
	}
	snapshotsRoot := filepath.Join(store.root, "snapshots")
	if err := requireDirectory(snapshotsRoot); err != nil {
		return err
	}
	destination := filepath.Join(snapshotsRoot, snapshot.Ref.SnapshotID)
	if exists, err := store.verifyExisting(ctx, snapshot, files); exists || err != nil {
		return err
	}
	temporary, err := os.MkdirTemp(snapshotsRoot, ".snapshot-")
	if err != nil {
		return err
	}
	committed := false
	defer func() {
		if !committed {
			_ = os.RemoveAll(temporary)
		}
	}()
	for _, document := range snapshot.Documents {
		if err := ctx.Err(); err != nil {
			return err
		}
		content, exists := files[document.Path]
		if !exists { // validateSnapshot already checked this; keep the write path fail-closed.
			return fmt.Errorf("document %q is unavailable", document.ID)
		}
		if err := writeExclusive(filepath.Join(temporary, document.Path), content, 0o600); err != nil {
			return err
		}
	}
	metadata, err := json.Marshal(snapshot)
	if err != nil {
		return err
	}
	if err := writeExclusive(filepath.Join(temporary, "index.json"), metadata, 0o600); err != nil {
		return err
	}
	if exists, err := store.verifyExisting(ctx, snapshot, files); exists || err != nil {
		return err
	}
	if err := os.Rename(temporary, destination); err != nil {
		if exists, verifyErr := store.verifyExisting(ctx, snapshot, files); exists || verifyErr != nil {
			return verifyErr
		}
		return err
	}
	committed = true
	return nil
}

// verifyExisting makes Put crash-safe and retry-safe without weakening the
// immutable snapshot boundary. An existing destination is reusable only when
// its verified metadata and every document byte match the requested snapshot.
func (store *FilesystemStore) verifyExisting(ctx context.Context, snapshot Snapshot, files map[string][]byte) (bool, error) {
	destination := filepath.Join(store.root, "snapshots", snapshot.Ref.SnapshotID)
	if _, err := os.Lstat(destination); os.IsNotExist(err) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	loaded, err := store.Load(ctx, snapshot.Ref)
	if err != nil {
		return true, fmt.Errorf("requirement snapshot already exists but cannot be verified: %w", err)
	}
	if !slices.Equal(loaded.Documents, snapshot.Documents) || len(loaded.Files) != len(files) {
		return true, errors.New("requirement snapshot already exists with different content")
	}
	for path, content := range files {
		if !bytes.Equal(loaded.Files[path], content) {
			return true, errors.New("requirement snapshot already exists with different content")
		}
	}
	return true, nil
}

func (store *FilesystemStore) Load(ctx context.Context, ref Ref) (Materialized, error) {
	if err := ctx.Err(); err != nil {
		return Materialized{}, err
	}
	if store == nil || !safeSnapshotID(ref.SnapshotID) || !validSHA256(ref.SHA256) {
		return Materialized{}, errors.New("invalid requirement snapshot ref")
	}
	destination := filepath.Join(store.root, "snapshots", ref.SnapshotID)
	if err := requireDirectory(destination); err != nil {
		return Materialized{}, err
	}
	metadata, err := readRegularFile(filepath.Join(destination, "index.json"))
	if err != nil {
		return Materialized{}, err
	}
	var snapshot Snapshot
	if err := json.Unmarshal(metadata, &snapshot); err != nil || snapshot.Ref != ref {
		return Materialized{}, errors.New("invalid requirement snapshot metadata")
	}
	value, err := snapshotDigest(snapshot.Documents)
	if err != nil || value != ref.SHA256 {
		return Materialized{}, errors.New("requirement snapshot digest mismatch")
	}
	files := make(map[string][]byte, len(snapshot.Documents))
	for _, document := range snapshot.Documents {
		if filepath.Base(document.Path) != document.Path {
			return Materialized{}, errors.New("requirement document path is unsafe")
		}
		content, readErr := readRegularFile(filepath.Join(destination, document.Path))
		if readErr != nil || digest(content) != document.SHA256 || int64(len(content)) != document.Size {
			return Materialized{}, errors.New("requirement document integrity mismatch")
		}
		files[document.Path] = content
	}
	if err := validateSnapshot(snapshot, files); err != nil {
		return Materialized{}, err
	}
	return Materialized{Snapshot: snapshot, Files: files}, nil
}

func validateSnapshot(snapshot Snapshot, files map[string][]byte) error {
	if len(snapshot.Documents) == 0 || len(snapshot.Documents) > maxDocuments {
		return errors.New("requirement snapshot documents are invalid")
	}
	primary, total := 0, int64(0)
	paths := make(map[string]struct{}, len(snapshot.Documents))
	for _, document := range snapshot.Documents {
		if document.Role == string(RolePrimary) {
			primary++
		}
		if document.Role != string(RolePrimary) && document.Role != string(RoleSupplemental) || !safeDocumentPath(document.Path) || !validSHA256(document.SHA256) || document.Size <= 0 || document.Size > maxDocumentSize {
			return errors.New("requirement snapshot document is invalid")
		}
		if _, exists := paths[document.Path]; exists {
			return errors.New("duplicate requirement snapshot document path")
		}
		paths[document.Path] = struct{}{}
		content, exists := files[document.Path]
		if !exists || digest(content) != document.SHA256 || int64(len(content)) != document.Size {
			return fmt.Errorf("document %q integrity mismatch", document.ID)
		}
		total += document.Size
		if total > maxSnapshotSize {
			return errors.New("requirement snapshot exceeds size limit")
		}
	}
	if primary != 1 {
		return errors.New("requirement snapshot must contain exactly one primary document")
	}
	value, err := snapshotDigest(snapshot.Documents)
	if err != nil || value != snapshot.Ref.SHA256 {
		return errors.New("requirement snapshot digest mismatch")
	}
	return nil
}

func validSHA256(value string) bool {
	if !strings.HasPrefix(value, "sha256:") || len(value) != len("sha256:")+sha256.Size*2 {
		return false
	}
	_, err := hex.DecodeString(strings.TrimPrefix(value, "sha256:"))
	return err == nil
}

func safeSnapshotID(value string) bool {
	return value != "" && filepath.Base(value) == value && value != "." && !filepath.IsAbs(value)
}

func safeDocumentPath(value string) bool {
	return filepath.Base(value) == value && value != "." && strings.HasSuffix(value, ".md") && !filepath.IsAbs(value)
}

func requireDirectory(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return errors.New("requirement snapshot path is not a regular directory")
	}
	return nil
}

func readRegularFile(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return nil, errors.New("requirement snapshot file is not regular")
	}
	return os.ReadFile(path)
}

func writeExclusive(path string, content []byte, mode os.FileMode) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	if _, err := file.Write(content); err != nil {
		_ = file.Close()
		return err
	}
	return file.Close()
}
