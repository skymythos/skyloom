package stageregistry

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestReviewWorkNodeVisibilityRoundTripKeepsIdentityAndSnapshot(t *testing.T) {
	for _, test := range []struct {
		name string
		new  func(*testing.T) Service
	}{
		{"memory", func(*testing.T) Service { return NewMemory() }},
		{"postgres", func(t *testing.T) Service { return newReviewWorkNodePostgresRepository(t) }},
	} {
		t.Run(test.name, func(t *testing.T) {
			registry := test.new(t)
			checkReviewWorkNodeVisibilityRoundTrip(t, registry)
			if repository, ok := registry.(*PostgresRepository); ok {
				assertReviewWorkNodeReleaseCount(t, repository)
			}
		})
	}
}

func checkReviewWorkNodeVisibilityRoundTrip(t *testing.T, registry Service) {
	t.Helper()
	request := SaveDraftRequest{WorkspaceID: "review-origin", Name: "visibility-node", SaveCurrent: true, Spec: Spec{Title: "Review", Prompt: "Review", Model: "coding", UnitGate: "test", Timeout: "1m", AgentRuntime: executionmanifest.AgentRuntime{Name: "codex"}}}
	var original []Release
	var latest string
	for _, scope := range []Scope{ScopeWorkspace, ScopePublic, ScopeWorkspace, ScopeWorkspace} {
		request.Scope = scope
		saved, err := registry.SaveDraft(t.Context(), request)
		if err != nil {
			t.Fatal(err)
		}
		request.ExpectedRevision = saved.Draft.Revision
		local, err := registry.List(t.Context(), request.WorkspaceID)
		if err != nil {
			t.Fatal(err)
		}
		stored, err := SelectDefinition(local, request.WorkspaceID, request.Name, request.WorkspaceID)
		if err != nil || stored.WorkspaceID != request.WorkspaceID || stored.Name != request.Name || stored.Scope != scope || stored.Draft == nil || stored.Draft.Revision != request.ExpectedRevision {
			t.Fatalf("visibility change replaced resource identity: %#v %v", stored, err)
		}
		if latest == "" {
			original, latest = stored.Releases, stored.Tags["latest"]
		}
		if latest == "" || len(stored.Releases) != 1 || !reflect.DeepEqual(stored.Releases, original) || stored.Tags["latest"] != latest {
			t.Fatalf("same content created another snapshot: %#v", stored)
		}
		if !reflect.DeepEqual(saved.Releases, stored.Releases) {
			t.Errorf("saved snapshot changed after reload: saved=%#v reloaded=%#v", saved.Releases, stored.Releases)
		}
		assertReviewWorkNodeSnapshotDigest(t, stored.Releases[0])
		checkReviewWorkNodeConsumerVisibility(t, registry, request, latest)
	}
}

func checkReviewWorkNodeConsumerVisibility(t *testing.T, registry Service, request SaveDraftRequest, latest string) {
	t.Helper()
	definitions, err := registry.List(t.Context(), "review-consumer")
	if err != nil {
		t.Fatal(err)
	}
	matches := 0
	for _, definition := range definitions {
		if definition.Name == request.Name {
			matches++
		}
	}
	selected, err := SelectDefinition(definitions, "review-consumer", request.Name, request.WorkspaceID)
	if request.Scope == ScopeWorkspace {
		if matches != 0 || !errors.Is(err, ErrNotFound) {
			t.Fatalf("private resource remained visible: matches=%d %#v %v", matches, selected, err)
		}
		return
	}
	if err != nil || matches != 1 || selected.WorkspaceID != request.WorkspaceID || selected.Name != request.Name || selected.Scope != ScopePublic || selected.Draft != nil || selected.Tags["latest"] != latest {
		t.Fatalf("public projection changed identity/snapshot or exposed draft: matches=%d %#v %v", matches, selected, err)
	}
}

func newReviewWorkNodePostgresRepository(t *testing.T) *PostgresRepository {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repository, err := NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	return repository
}

func assertReviewWorkNodeReleaseCount(t *testing.T, repository *PostgresRepository) {
	t.Helper()
	var releases, definitions int
	if err := repository.pool.QueryRow(t.Context(), `SELECT count(*) FROM workflow_stage_releases WHERE workspace_id=$1 AND name=$2`, "review-origin", "visibility-node").Scan(&releases); err != nil {
		t.Fatal(err)
	}
	if err := repository.pool.QueryRow(t.Context(), `SELECT count(*) FROM workflow_stage_definitions WHERE workspace_id=$1 AND name=$2`, "review-origin", "visibility-node").Scan(&definitions); err != nil {
		t.Fatal(err)
	}
	if releases != 1 || definitions != 1 {
		t.Fatalf("visibility round trip duplicated identity/snapshot: definitions=%d releases=%d", definitions, releases)
	}
	var release Release
	var content []byte
	if err := repository.pool.QueryRow(t.Context(), `SELECT version,spec,digest FROM workflow_stage_releases WHERE workspace_id=$1 AND name=$2`, "review-origin", "visibility-node").Scan(&release.Version, &content, &release.Digest); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(content, &release.Spec); err != nil {
		t.Fatal(err)
	}
	assertReviewWorkNodeSnapshotDigest(t, release)
}

func assertReviewWorkNodeSnapshotDigest(t *testing.T, release Release) {
	t.Helper()
	content, err := json.Marshal(release.Spec)
	if err != nil {
		t.Fatal(err)
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(content))
	if release.Digest != digest || release.Version != "0.0.0-save.h"+digest {
		t.Fatalf("immutable identity differs from serialized content: version=%s digest=%s contentHash=%s", release.Version, release.Digest, digest)
	}
}
