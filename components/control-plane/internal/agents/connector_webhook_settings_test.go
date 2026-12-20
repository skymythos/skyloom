package agentsservice

import (
	"errors"
	"math"
	"sync"
	"testing"
)

func TestConnectorWebhookSettingsCAS(t *testing.T) {
	q := eventQueueFixture(t)
	ctx := t.Context()
	if err := q.Store.migrateConnectorWebhookSettings(ctx); err != nil {
		t.Fatal(err)
	}
	initial, err := q.WebhookSettings(ctx, "github-com")
	if err != nil || initial.Enabled || initial.Revision != 0 {
		t.Fatalf("default: %+v %v", initial, err)
	}
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for range 2 {
		wg.Go(func() { _, err := q.SaveWebhookSettings(ctx, "github-com", true, 0); results <- err })
	}
	wg.Wait()
	close(results)
	success, conflicts := 0, 0
	for err := range results {
		if err == nil {
			success++
		} else if errors.Is(err, ErrConflict) {
			conflicts++
		} else {
			t.Fatal(err)
		}
	}
	if success != 1 || conflicts != 1 {
		t.Fatalf("success=%d conflicts=%d", success, conflicts)
	}
	saved, err := q.SaveWebhookSettings(ctx, "github-com", false, 1)
	if err != nil || saved.Enabled || saved.Revision != 2 {
		t.Fatalf("disable: %+v %v", saved, err)
	}
	actual, err := q.WebhookSettings(ctx, "github-com")
	if err != nil || actual != saved {
		t.Fatalf("read: %+v %v", actual, err)
	}
}

func TestConnectorWebhookSettingsRejectsUnavailableAndInvalidRequests(t *testing.T) {
	var missing *EventQueue
	if _, err := missing.WebhookSettings(t.Context(), "github-com"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("read unavailable = %v", err)
	}
	if _, err := missing.SaveWebhookSettings(t.Context(), "github-com", true, 0); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("save unavailable = %v", err)
	}
	q := eventQueueFixture(t)
	if _, err := q.WebhookSettings(t.Context(), ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("empty connector read = %v", err)
	}
	for _, tc := range []struct {
		id       string
		revision uint64
	}{{"", 0}, {"github-com", math.MaxInt64}} {
		if _, err := q.SaveWebhookSettings(t.Context(), tc.id, true, tc.revision); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid save = %v", err)
		}
	}
}
