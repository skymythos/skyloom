package oauth

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/mcp-gateway/internal/storage"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

func reuseBinding() api.BindingRequest {
	return api.BindingRequest{OwnerUserID: "alice", WorkspaceID: "workspace", EnvironmentID: "dev", AssetID: "asset", Version: "1", Source: sourceFor("https://upstream.example")}
}

func reuseGrant(t *testing.T, source api.Source, token string) grant {
	t.Helper()
	fingerprint, err := sourceFingerprint(source)
	if err != nil {
		t.Fatal(err)
	}
	return grant{Status: "authorized", Client: clientConfig{SourceFingerprint: fingerprint}, AccessToken: token}
}

func TestBindingIDPreservesExistingGrantAndNeverFallsBackAfterRevocation(t *testing.T) {
	store := newStore()
	m := New(store, nil, allowURL)
	q := reuseBinding()
	value := reuseGrant(t, q.Source, "existing")
	if err := m.write(t.Context(), tokenKey("original"), value, 0); err != nil {
		t.Fatal(err)
	}
	id, err := m.BindingID(t.Context(), "original", q)
	if err != nil || id == "original" {
		t.Fatal("grant did not move to a configuration-specific identity", id, err)
	}
	other := New(store, nil, allowURL)
	q.Version, q.Source.Document, q.Source.Transport, q.Source.AllowedTools = "2", "new definition", "sse", []string{"read"}
	shared, err := other.BindingID(t.Context(), "second", q)
	if err != nil || shared != id {
		t.Fatal("compatible versions diverged", shared, err)
	}
	if token, err := other.TokenForSource(t.Context(), id, q.Source); err != nil || token != "existing" {
		t.Fatal(token, err)
	}
	if err := other.Revoke(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	if err := m.write(t.Context(), tokenKey("second"), value, 0); err != nil {
		t.Fatal(err)
	}
	id, err = m.BindingID(t.Context(), "second", q)
	if err != nil {
		t.Fatal(err)
	}
	if token, err := m.TokenForSource(t.Context(), id, q.Source); token != "" || !errors.Is(err, ErrRevoked) {
		t.Fatal("legacy fallback resurrected authorization", token, err)
	}
}

func TestBindingIDConcurrentVersionsChooseOnePersistedGrant(t *testing.T) {
	store := newStore()
	m := New(store, nil, allowURL)
	value := reuseGrant(t, reuseBinding().Source, "existing")
	for i := range 32 {
		if err := m.write(t.Context(), tokenKey(strings.Repeat("v", i+1)), value, 0); err != nil {
			t.Fatal(err)
		}
	}
	var wg sync.WaitGroup
	ids := make(chan string, 32)
	for i := range 32 {
		wg.Go(func() {
			m := New(store, nil, allowURL)
			q := reuseBinding()
			q.Version = strings.Repeat("v", i+1)
			id, err := m.BindingID(t.Context(), q.Version, q)
			if err != nil {
				t.Error(err)
			}
			ids <- id
		})
	}
	wg.Wait()
	close(ids)
	var chosen string
	for id := range ids {
		if chosen == "" {
			chosen = id
		}
		if id == "" || id != chosen {
			t.Fatal("concurrent versions created independent grants")
		}
	}
}

type bindingCASStore struct {
	*memoryStore
	puts    atomic.Int32
	failure error
	winner  grant
}

func (s *bindingCASStore) Put(ctx context.Context, key string, value json.RawMessage, revision uint64) error {
	if s.failure != nil {
		return s.failure
	}
	if s.puts.Add(1) == 1 {
		raw, err := json.Marshal(s.winner)
		if err != nil {
			return err
		}
		if err := s.memoryStore.Put(ctx, key, raw, 0); err != nil {
			return err
		}
		return storage.ErrConflict
	}
	return s.memoryStore.Put(ctx, key, value, revision)
}

func TestBindingIDConflictFailureAndCorruptionNeverUseLocalFallback(t *testing.T) {
	base := newStore()
	q := reuseBinding()
	previous := reuseGrant(t, q.Source, "loser")
	if err := New(base, nil, allowURL).write(t.Context(), tokenKey("legacy"), previous, 0); err != nil {
		t.Fatal(err)
	}
	store := &bindingCASStore{memoryStore: base, winner: reuseGrant(t, q.Source, "winner")}
	m := New(store, nil, allowURL)
	id, err := m.BindingID(t.Context(), "legacy", q)
	if err != nil {
		t.Fatal(err)
	}
	if token, err := m.TokenForSource(t.Context(), id, q.Source); err != nil || token != "winner" {
		t.Fatal(token, err)
	}
	for _, value := range []json.RawMessage{json.RawMessage(`{`), json.RawMessage(`""`)} {
		store.records[tokenKey(id)] = storage.Record{Version: 2, Value: value}
		if id, err := m.BindingID(t.Context(), "legacy", q); err == nil || id != "" {
			t.Fatal("corrupt shared grant used local token", id, err)
		}
	}
	delete(store.records, tokenKey(id))
	store.failure = errors.New("write unavailable")
	if id, err := m.BindingID(t.Context(), "legacy", q); !errors.Is(err, store.failure) || id != "" {
		t.Fatal(id, err)
	}
	store.memoryStore.failure = errors.New("read unavailable")
	if id, err := m.BindingID(t.Context(), "legacy", q); !errors.Is(err, store.memoryStore.failure) || id != "" {
		t.Fatal(id, err)
	}
}

func TestBindingIDDoesNotImportIncompatiblePendingOrRefreshingLegacyGrant(t *testing.T) {
	for _, state := range []string{"mismatch", "pending", "refreshing", "revoked"} {
		t.Run(state, func(t *testing.T) {
			m := New(newStore(), nil, allowURL)
			q := reuseBinding()
			previous := reuseGrant(t, q.Source, "legacy")
			switch state {
			case "mismatch":
				previous.Client.SourceFingerprint = "different"
			case "pending":
				previous.Status = "authorization_required"
			case "refreshing":
				previous.RefreshingUntil = m.now().Add(time.Minute)
			case "revoked":
				previous = grant{Status: "revoked"}
			}
			if err := m.write(t.Context(), tokenKey("legacy"), previous, 0); err != nil {
				t.Fatal(err)
			}
			id, err := m.BindingID(t.Context(), "legacy", q)
			if state == "refreshing" {
				if !errors.Is(err, storage.ErrConflict) || id != "" {
					t.Fatal("copied an in-flight legacy refresh", id, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			status, err := m.StatusForSource(t.Context(), id, q.Source)
			want := "authorization_required"
			if state == "revoked" {
				want = "revoked"
			}
			if err != nil || status != want {
				t.Fatal(status, err)
			}
		})
	}
}
