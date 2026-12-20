package employee

import (
	"errors"
	"strconv"
	"sync"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPostgresSaveConfigurationSerializesConcurrentEdits(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err = pool.Exec(t.Context(), SchemaSQL); err != nil {
		t.Fatal(err)
	}
	store := NewPostgresStore(pool)
	service := New(Config{Store: store})
	principal := iam.Principal{SubjectID: "owner"}
	request := SaveRequest{DisplayName: "Reviewer", Configuration: Configuration{Instructions: "Review work"}}
	original, err := service.Save(t.Context(), principal, "create", request)
	if err != nil {
		t.Fatal(err)
	}
	request.EmployeeID, request.ExpectedRevision = original.EmployeeID, original.Revision
	var group sync.WaitGroup
	results := make(chan error, 2)
	for i := range 2 {
		group.Go(func() {
			_, err := service.Save(t.Context(), principal, "edit-"+strconv.Itoa(i), request)
			results <- err
		})
	}
	group.Wait()
	close(results)
	successes, conflicts := 0, 0
	for err := range results {
		switch {
		case err == nil:
			successes++
		case errors.Is(err, ErrRevisionConflict):
			conflicts++
		default:
			t.Fatal(err)
		}
	}
	current, err := store.Get(t.Context(), principal.SubjectID, original.EmployeeID)
	if err != nil || successes != 1 || conflicts != 1 || current.Revision != 2 || current.Configuration.Instructions != "Review work" {
		t.Fatalf("lost concurrent edit: %+v %v successes=%d conflicts=%d", current, err, successes, conflicts)
	}
	if _, err := service.Save(t.Context(), iam.Principal{SubjectID: "other"}, "foreign-edit", request); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign edit: %v", err)
	}
}
