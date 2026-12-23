package schema

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"testing"

	flowregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow"
	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

type reviewFlowPostgresRepository struct {
	*flowregistry.PostgresRepository
	pool *pgxpool.Pool
}

func TestReviewPostgresIncompleteFlowPreservesCurrentSnapshot(t *testing.T) {
	repository := newReviewFlowPostgresRepository(t)
	request := flowregistry.SaveDraftRequest{WorkspaceID: "review-origin", Name: "editing-flow", SaveCurrent: true, Spec: flowregistry.Spec{Title: "Unfinished"}}
	initial, err := repository.SaveDraft(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	stored, err := repository.Get(t.Context(), request.WorkspaceID, request.Name)
	if err != nil || stored.Draft == nil || stored.Draft.Revision != 1 || stored.Draft.Spec.Title != "Unfinished" || len(stored.Releases) != 0 || len(stored.Tags) != 0 || stored.TagRevision != 0 {
		t.Fatalf("incomplete creation was not editing-only: %#v %v", stored, err)
	}
	if _, err = repository.GetPublished(t.Context(), request.WorkspaceID, request.Name); !errors.Is(err, flowregistry.ErrNotFound) {
		t.Fatalf("incomplete creation became resolvable: %v", err)
	}
	assertReviewFlowReleaseCount(t, repository, request.WorkspaceID, request.Name, 0)
	request.ExpectedRevision, request.Spec = initial.Draft.Revision, reviewFlowSpec()
	current, err := repository.SaveDraft(t.Context(), request)
	if err != nil || len(current.Releases) != 1 || current.Tags["latest"] == "" {
		t.Fatalf("complete save did not establish a current snapshot: %#v %v", current, err)
	}
	request.ExpectedRevision, request.Spec = current.Draft.Revision, flowregistry.Spec{Title: "Unfinished next edit"}
	edited, err := repository.SaveDraft(t.Context(), request)
	if err != nil || edited.Draft == nil || edited.Draft.Revision != 3 {
		t.Fatalf("incomplete update was not saved: %#v %v", edited, err)
	}
	stored, err = repository.Get(t.Context(), request.WorkspaceID, request.Name)
	if err != nil || stored.Draft == nil || stored.Draft.Spec.Title != request.Spec.Title || len(stored.Draft.Spec.WorkNodes) != 0 {
		t.Fatalf("incomplete update was lost on reload: %#v %v", stored, err)
	}
	if !reflect.DeepEqual(stored.Releases, current.Releases) || !reflect.DeepEqual(stored.Tags, current.Tags) || stored.TagRevision != current.TagRevision {
		t.Fatalf("incomplete update replaced the current snapshot: %#v; before %#v", stored, current)
	}
	published, err := repository.GetPublished(t.Context(), request.WorkspaceID, request.Name)
	if err != nil || !reflect.DeepEqual(published.Releases, current.Releases) || !reflect.DeepEqual(published.Tags, current.Tags) || published.TagRevision != current.TagRevision {
		t.Fatalf("incomplete update changed published resolution: %#v %v", published, err)
	}
	assertReviewFlowReleaseCount(t, repository, request.WorkspaceID, request.Name, 1)
}

func TestReviewFlowVisibilityRoundTripKeepsIdentityAndSnapshot(t *testing.T) {
	for _, test := range []struct {
		name string
		new  func(*testing.T) flowregistry.Service
	}{
		{"memory", func(*testing.T) flowregistry.Service { return flowregistry.NewMemory() }},
		{"postgres", func(t *testing.T) flowregistry.Service { return newReviewFlowPostgresRepository(t) }},
	} {
		t.Run(test.name, func(t *testing.T) {
			registry := test.new(t)
			checkReviewFlowVisibilityRoundTrip(t, registry)
			if repository, ok := registry.(*reviewFlowPostgresRepository); ok {
				assertReviewFlowReleaseCount(t, repository, "review-origin", "visibility-flow", 1)
			}
		})
	}
}

func checkReviewFlowVisibilityRoundTrip(t *testing.T, registry flowregistry.Service) {
	t.Helper()
	request := flowregistry.SaveDraftRequest{WorkspaceID: "review-origin", Name: "visibility-flow", SaveCurrent: true, Spec: reviewFlowSpec()}
	var original []flowregistry.Release
	var latest string
	for _, scope := range []flowregistry.Scope{flowregistry.ScopeWorkspace, flowregistry.ScopePublic, flowregistry.ScopeWorkspace, flowregistry.ScopeWorkspace} {
		request.Scope = scope
		saved, err := registry.SaveDraft(t.Context(), request)
		if err != nil {
			t.Fatal(err)
		}
		request.ExpectedRevision = saved.Draft.Revision
		if latest == "" {
			original, latest = saved.Releases, saved.Tags["latest"]
		}
		stored, err := registry.Get(t.Context(), request.WorkspaceID, request.Name)
		if err != nil || stored.WorkspaceID != request.WorkspaceID || stored.Name != request.Name || stored.Scope != scope || stored.Draft == nil || stored.Draft.Revision != request.ExpectedRevision {
			t.Fatalf("visibility change replaced resource identity: %#v %v", stored, err)
		}
		if latest == "" || len(stored.Releases) != 1 || !reflect.DeepEqual(stored.Releases, original) || stored.Tags["latest"] != latest {
			t.Fatalf("same content created another snapshot: %#v", stored)
		}
		if !reflect.DeepEqual(saved.Releases, stored.Releases) {
			t.Errorf("saved snapshot changed after reload: saved=%#v reloaded=%#v", saved.Releases, stored.Releases)
		}
		assertReviewFlowSnapshotDigest(t, stored.Releases[0])
		visible, err := registry.List(t.Context(), "review-consumer")
		if err != nil {
			t.Fatal(err)
		}
		want := 0
		if scope == flowregistry.ScopePublic {
			want = 1
		}
		if len(visible) != want {
			t.Fatalf("scope %s exposed %d resources, want %d", scope, len(visible), want)
		}
		if want == 1 && (visible[0].WorkspaceID != request.WorkspaceID || visible[0].Name != request.Name || visible[0].Draft != nil || visible[0].Tags["latest"] != latest) {
			t.Fatalf("public projection changed source or exposed draft: %#v", visible[0])
		}
		resolved, err := registry.GetPublished(t.Context(), "review-consumer", request.Name)
		if want == 0 && !errors.Is(err, flowregistry.ErrNotFound) {
			t.Fatalf("private resource remained resolvable: %#v %v", resolved, err)
		}
		if want == 1 && (err != nil || resolved.WorkspaceID != request.WorkspaceID || resolved.Tags["latest"] != latest) {
			t.Fatalf("public resource did not resolve from original source: %#v %v", resolved, err)
		}
	}
}

func newReviewFlowPostgresRepository(t *testing.T) *reviewFlowPostgresRepository {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err = Migrate(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	repository, err := flowregistry.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	return &reviewFlowPostgresRepository{PostgresRepository: repository, pool: pool}
}

func reviewFlowSpec() flowregistry.Spec {
	return flowregistry.Spec{Title: "Payment retry", WorkNodes: []flowspec.WorkNode{{ID: "implement", Title: "Implement", Kind: flowspec.WorkNodeGenerated, Prompt: "Implement retry", Model: "coding", Outputs: []string{"patch"}}}}
}

func assertReviewFlowReleaseCount(t *testing.T, repository *reviewFlowPostgresRepository, workspaceID, name string, want int) {
	t.Helper()
	var releases, definitions int
	if err := repository.pool.QueryRow(t.Context(), `SELECT count(*) FROM workflow_flow_releases WHERE workspace_id=$1 AND name=$2`, workspaceID, name).Scan(&releases); err != nil {
		t.Fatal(err)
	}
	if err := repository.pool.QueryRow(t.Context(), `SELECT count(*) FROM workflow_flow_definitions WHERE workspace_id=$1 AND name=$2`, workspaceID, name).Scan(&definitions); err != nil {
		t.Fatal(err)
	}
	if releases != want || definitions != 1 {
		t.Fatalf("stored identity/snapshot count changed: definitions=%d releases=%d, want 1/%d", definitions, releases, want)
	}
	if want == 0 {
		return
	}
	var release flowregistry.Release
	var content []byte
	if err := repository.pool.QueryRow(t.Context(), `SELECT version,spec,digest FROM workflow_flow_releases WHERE workspace_id=$1 AND name=$2`, workspaceID, name).Scan(&release.Version, &content, &release.Digest); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(content, &release.Spec); err != nil {
		t.Fatal(err)
	}
	assertReviewFlowSnapshotDigest(t, release)
}

func assertReviewFlowSnapshotDigest(t *testing.T, release flowregistry.Release) {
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
