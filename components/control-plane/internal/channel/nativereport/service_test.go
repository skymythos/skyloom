package nativereport

import (
	"context"
	"errors"
	"sync"
	"testing"
)

func TestReportPublishesFixedVersionAndReplaysWithoutNativeCreation(t *testing.T) {
	f := newReportFixture(t)
	v, err := f.service.Publish(t.Context(), f.scope, f.input)
	if err != nil || v.Number != 1 || v.State != "queued" {
		t.Fatalf("report=%+v err=%v", v, err)
	}
	again, err := f.service.Publish(t.Context(), f.scope, f.input)
	if err != nil || again.ID != v.ID || f.native.creates != 1 {
		t.Fatalf("replay=%+v err=%v creates=%d", again, err, f.native.creates)
	}
	stored, err := f.store.Get(t.Context(), v.ID)
	if err != nil || stored.DeliveryState != "pending" {
		t.Fatalf("upload claimed shared: %+v %v", stored, err)
	}
	claim, err := f.groups.ClaimDelivery(t.Context(), f.principal, f.scope.GroupID, v.DeliverySeq, f.scope.TopicID)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.groups.SaveDeliveryCheckpoint(t.Context(), f.scope.GroupID, v.DeliverySeq, claim.Token, []byte(`{"messageId":"provider-receipt"}`), "provider-receipt", f.scope.TopicID); err != nil {
		t.Fatal(err)
	}
	if err = f.groups.CompleteDelivery(t.Context(), f.scope.GroupID, v.DeliverySeq, claim.Token, f.scope.TopicID); err != nil {
		t.Fatal(err)
	}
	stored, err = f.store.Get(t.Context(), v.ID)
	if err != nil || stored.DeliveryState != "delivered" {
		t.Fatalf("publication missing: %+v %v", stored, err)
	}
}

func TestPermissionRecoveryDoesNotRegenerateReport(t *testing.T) {
	f := newReportFixture(t)
	f.native.deny = true
	v, err := f.service.Publish(t.Context(), f.scope, f.input)
	if !errors.Is(err, ErrPermission) || v.State != "document_created" {
		t.Fatalf("report=%+v err=%v", v, err)
	}
	f.native.deny = false
	v, err = f.service.Retry(t.Context(), v.ID)
	if err != nil || v.State != "queued" || f.native.creates != 1 {
		t.Fatalf("retry=%+v err=%v creates=%d", v, err, f.native.creates)
	}
}

func TestUnknownCreationIsDurableAndCannotBeBlindlyRepeated(t *testing.T) {
	f := newReportFixture(t)
	f.native.unknown = true
	v, err := f.service.Publish(t.Context(), f.scope, f.input)
	if !errors.Is(err, ErrUnknown) || v.State != "creating_unknown" {
		t.Fatalf("report=%+v err=%v", v, err)
	}
	_, err = f.service.Retry(t.Context(), v.ID)
	if !errors.Is(err, ErrUnknown) || f.native.creates != 1 {
		t.Fatalf("unknown retried: %v creates=%d", err, f.native.creates)
	}
}

func TestVersionTwoKeepsVersionOneAndRejectsChangedCommand(t *testing.T) {
	f := newReportFixture(t)
	v1, err := f.service.Publish(t.Context(), f.scope, f.input)
	if err != nil {
		t.Fatal(err)
	}
	f.input.Markdown = "# v2\n新结论"
	if _, err = f.service.Publish(t.Context(), f.scope, f.input); !errors.Is(err, ErrConflict) {
		t.Fatalf("changed command accepted: %v", err)
	}
	f.input.CommandID = "report-v2"
	v2, err := f.service.Publish(t.Context(), f.scope, f.input)
	if err != nil || v2.Number != 2 || v1.ID == v2.ID || v1.DocumentID == v2.DocumentID {
		t.Fatalf("versions: %+v %+v %v", v1, v2, err)
	}
	old, err := f.store.Get(t.Context(), v1.ID)
	if err != nil || old.Digest != v1.Digest || old.URL != v1.URL {
		t.Fatalf("old version overwritten: %+v %v", old, err)
	}
}

func TestConcurrentImportHasOnlyOneWinner(t *testing.T) {
	f := newReportFixture(t)
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() { _, _ = f.service.Publish(t.Context(), f.scope, f.input) })
	}
	wg.Wait()
	if f.native.creates != 1 {
		t.Fatalf("native creates=%d", f.native.creates)
	}
	var count int
	if err := f.store.Pool.QueryRow(t.Context(), `SELECT count(*) FROM fusion_work_reports`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("versions=%d %v", count, err)
	}
}

func TestRevokedOwnerAndTamperedSourceNeverPublish(t *testing.T) {
	f := newReportFixture(t)
	f.service.Authorize = func(context.Context, Scope) error { return ErrForbidden }
	if _, err := f.service.Publish(t.Context(), f.scope, f.input); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	if f.native.creates != 0 {
		t.Fatal("revoked owner created a document")
	}
	f.service.Authorize = func(context.Context, Scope) error { return nil }
	f.scope.OwnerID = "another"
	if _, err := f.service.Publish(t.Context(), f.scope, f.input); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	if f.native.creates != 0 {
		t.Fatal("another owner created a document")
	}
}
