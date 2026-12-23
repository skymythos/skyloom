package nativereport

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
)

func TestWorkProjectionKeepsReportVersionAndDeliverySeparate(t *testing.T) {
	f := newReportFixture(t)
	w, err := f.store.GetWork(t.Context(), f.scope.RootID)
	if err != nil || w.Report != nil || w.State != "active" {
		t.Fatal(w, err)
	}
	v, err := f.service.Publish(t.Context(), f.scope, f.input)
	if err != nil {
		t.Fatal(err)
	}
	w, err = f.store.GetWork(t.Context(), f.scope.RootID)
	if err != nil || w.Report == nil || w.Report.ID != v.ID || w.Report.DeliveryState != "pending" || w.Title != f.input.Title {
		t.Fatal(w, err)
	}
	if _, err = f.store.GetWork(t.Context(), "missing-work"); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatal(err)
	}
}
