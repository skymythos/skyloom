package e2bpool

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type fakeRow struct {
	scanFn func(dest ...any) error
}

func (f fakeRow) Scan(dest ...any) error { return f.scanFn(dest...) }

type fakePGQuerier struct {
	execSQL  []string
	execErr  error
	rowFn    func(sql string, args []any) pgx.Row
	releases map[string]TemplateRelease
}

func (f *fakePGQuerier) Exec(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	f.execSQL = append(f.execSQL, sql)
	if f.execErr != nil {
		return pgconn.CommandTag{}, f.execErr
	}
	if strings.Contains(sql, "INSERT INTO cluster_template_releases") && len(args) == 7 {
		rel := TemplateRelease{
			ClusterID:          args[0].(string),
			LogicalTemplateKey: args[1].(string),
			E2BTemplateID:      args[2].(string),
			ImageDigest:        args[3].(string),
			State:              TemplateState(args[4].(string)),
			LastError:          args[5].(string),
			UpdatedAt:          args[6].(time.Time),
		}
		f.releases[releaseMapKey(rel.ClusterID, rel.LogicalTemplateKey, rel.ImageDigest)] = rel
	}
	return pgconn.NewCommandTag("OK"), nil
}

func (f *fakePGQuerier) QueryRow(_ context.Context, sql string, args ...any) pgx.Row {
	if f.rowFn != nil {
		return f.rowFn(sql, args)
	}
	return fakeRow{scanFn: func(dest ...any) error { return pgx.ErrNoRows }}
}

func TestPostgresTemplateRepositoryLifecycle(t *testing.T) {
	t.Parallel()

	repo := NewPostgresTemplateRepository(nil)
	fq := &fakePGQuerier{releases: make(map[string]TemplateRelease)}
	fq.rowFn = func(sql string, args []any) pgx.Row {
		if strings.Contains(sql, "AND image_digest = $3") {
			rel, ok := fq.releases[releaseMapKey(args[0].(string), args[1].(string), args[2].(string))]
			if !ok {
				return fakeRow{scanFn: func(...any) error { return pgx.ErrNoRows }}
			}
			return rowForRelease(rel)
		}
		for _, rel := range fq.releases {
			if rel.ClusterID == args[0].(string) && rel.LogicalTemplateKey == args[1].(string) && rel.State == TemplateReady {
				return rowForRelease(rel)
			}
		}
		return fakeRow{scanFn: func(...any) error { return pgx.ErrNoRows }}
	}
	repo.query = fq

	if err := repo.Migrate(t.Context()); err != nil || len(fq.execSQL) != 3 || !strings.Contains(fq.execSQL[0], "cluster_template_releases") || !strings.Contains(fq.execSQL[1], "e2b_sandbox_tokens") || !strings.Contains(fq.execSQL[2], "e2b_sandbox_tokens_updated_idx") {
		t.Fatalf("Migrate = %v sqls=%v", err, fq.execSQL)
	}

	now := time.Unix(1700000000, 0).UTC()
	want := TemplateRelease{
		ClusterID:          "c1",
		LogicalTemplateKey: "runtime",
		E2BTemplateID:      "tpl-1",
		ImageDigest:        "sha256:123",
		State:              TemplateReady,
		UpdatedAt:          now,
	}
	if err := repo.UpsertRelease(t.Context(), want); err != nil {
		t.Fatalf("UpsertRelease: %v", err)
	}

	got, ok, err := repo.GetRelease(t.Context(), "c1", "runtime", "sha256:123")
	if err != nil || !ok || got.E2BTemplateID != "tpl-1" {
		t.Fatalf("GetRelease = %#v ok=%v err=%v", got, ok, err)
	}
	ready, ok, err := repo.FindReadyByKey(t.Context(), "c1", "runtime")
	if err != nil || !ok || ready.ImageDigest != "sha256:123" {
		t.Fatalf("FindReadyByKey = %#v ok=%v err=%v", ready, ok, err)
	}
	if _, ok, err := repo.GetRelease(t.Context(), "missing", "runtime", "sha256:123"); err != nil || ok {
		t.Fatalf("expected missing row without error, got ok=%v err=%v", ok, err)
	}

	scanErr := errors.New("scan failure")
	fq.rowFn = func(string, []any) pgx.Row {
		return fakeRow{scanFn: func(...any) error { return scanErr }}
	}
	if _, _, err := repo.GetRelease(t.Context(), "c1", "runtime", "sha256:123"); !errors.Is(err, scanErr) {
		t.Fatalf("expected scanErr, got %v", err)
	}
}

func rowForRelease(rel TemplateRelease) fakeRow {
	return fakeRow{scanFn: func(dest ...any) error {
		*(dest[0].(*string)) = rel.ClusterID
		*(dest[1].(*string)) = rel.LogicalTemplateKey
		*(dest[2].(*string)) = rel.E2BTemplateID
		*(dest[3].(*string)) = rel.ImageDigest
		*(dest[4].(*string)) = string(rel.State)
		*(dest[5].(*string)) = rel.LastError
		*(dest[6].(*time.Time)) = rel.UpdatedAt
		return nil
	}}
}
