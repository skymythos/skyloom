package notificationconnection

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPostgresConcurrentCASAndVersionTransaction(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	store := PostgresStore{Pool: pool}
	if err = store.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	s, admin, member := fixture(t)
	s.Store = store
	original := create(t, s, admin, "workspace", "a")
	winner := concurrentConnectionEdits(t, s, original)
	assertPostgresConnectionAudits(t, store, original, winner)
	if _, err = s.Credentials(t.Context(), member, "a", original.ID, 1); err != nil {
		t.Fatal(err)
	}
	stale := forgedConnectionAudit(original)
	if _, err = s.Save(t.Context(), admin, SaveRequest{Connection: stale, ExpectedRevision: 1}); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale service save error=%v", err)
	}
	// 直接触发存储层 CAS 拒绝，确保落败写入不能覆盖胜者审计。
	rejected, err := store.Get(t.Context(), original.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	rejected.Connection = forgedConnectionAudit(rejected.Connection)
	rejected.Revision = 3
	if _, err = store.Save(t.Context(), rejected, 1); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale repository save error=%v", err)
	}
	assertPostgresConnectionAudits(t, store, original, winner)
	// 插入版本失败时头指针与四项审计必须一起回滚。
	if _, err = pool.Exec(t.Context(), `ALTER TABLE notification_connection_revisions ADD CONSTRAINT reject_third CHECK(revision<3)`); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Save(t.Context(), admin, SaveRequest{Connection: forgedConnectionAudit(winner), ExpectedRevision: 2}); err == nil {
		t.Fatal("failed transaction committed")
	}
	assertPostgresConnectionAudits(t, store, original, winner)
	if _, err = store.Get(t.Context(), original.ID, 3); !errors.Is(err, ErrNotFound) {
		t.Fatalf("failed write left an audit revision: %v", err)
	}
	if _, err = store.Get(t.Context(), "missing", 0); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
}

func concurrentConnectionEdits(t *testing.T, s Service, original Connection) Connection {
	t.Helper()
	type outcome struct {
		connection Connection
		err        error
	}
	var group sync.WaitGroup
	outcomes := make(chan outcome, 8)
	started := time.Now().UTC()
	for index := range 8 {
		group.Go(func() {
			actor := workspaceActor(fmt.Sprintf("editor-%d", index), "a", iam.WorkspaceMember)
			input := forgedConnectionAudit(original)
			input.Name = actor.SubjectID
			connection, err := s.Save(t.Context(), actor, SaveRequest{Connection: input, ExpectedRevision: 1})
			outcomes <- outcome{connection: connection, err: err}
		})
	}
	group.Wait()
	close(outcomes)
	successes, winner := 0, Connection{}
	for result := range outcomes {
		if result.err == nil {
			successes++
			winner = result.connection
		} else if !errors.Is(result.err, ErrConflict) {
			t.Fatal(result.err)
		}
	}
	if successes != 1 || winner.Revision != 2 || !strings.HasPrefix(winner.Name, "editor-") {
		t.Fatalf("successes=%d winner=%+v", successes, winner)
	}
	assertConnectionAudit(t, winner, original, winner.Name, started)
	return winner
}

func assertPostgresConnectionAudits(t *testing.T, store PostgresStore, original, winner Connection) {
	t.Helper()
	for _, version := range []struct {
		revision uint64
		want     Connection
	}{{0, winner}, {1, original}, {2, winner}} {
		record, err := store.Get(t.Context(), original.ID, version.revision)
		if err != nil || !reflect.DeepEqual(record.Connection, version.want) {
			t.Fatalf("revision=%d persisted=%+v want=%+v error=%v", version.revision, record, version.want, err)
		}
	}
	records, err := store.List(t.Context())
	if err != nil || len(records) != 1 || !reflect.DeepEqual(records[0].Connection, winner) {
		t.Fatalf("listed audit changed: %+v error=%v", records, err)
	}
}

func TestProtectLegacyURLsKeepsHistoryAndRollsBackFailures(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	store := PostgresStore{Pool: pool}
	if err = store.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	s, admin, member := fixture(t)
	s.Store = store
	for revision := uint64(1); revision <= 2; revision++ {
		c := Connection{ID: "legacy", Name: "legacy", Scope: "workspace", WorkspaceID: "a", URL: "https://hooks.example/old-token", AllowedFields: []string{"status"}, Enabled: true, Revision: revision, SecretConfigured: true}
		ciphertext, err := s.Cipher.Wrap(t.Context(), []byte(strings.Repeat("s", 32)), aad(c))
		if err != nil {
			t.Fatal(err)
		}
		if _, err = store.Save(t.Context(), Record{Connection: c, Ciphertext: ciphertext, KeyVersion: s.Cipher.Version()}, revision-1); err != nil {
			t.Fatal(err)
		}
	}
	broken := s.Cipher
	s.Cipher = rejectingCipher{Cipher: broken}
	if err = store.ProtectURLs(t.Context(), s.Cipher); !errors.Is(err, ErrUnavailable) {
		t.Fatal("migration accepted unavailable encryption", err)
	}
	prior, err := store.Get(t.Context(), "legacy", 1)
	if err != nil || prior.URL != "https://hooks.example/old-token" {
		t.Fatal("failed migration lost the old destination", err)
	}
	s.Cipher = broken
	for range 2 {
		if err = store.ProtectURLs(t.Context(), s.Cipher); err != nil {
			t.Fatal(err)
		}
	}
	for revision := uint64(1); revision <= 2; revision++ {
		credentials, err := s.Credentials(t.Context(), member, "a", "legacy", revision)
		if err != nil || credentials.URL != "https://hooks.example/old-token" || credentials.Secret != strings.Repeat("s", 32) {
			t.Fatal("migration changed a frozen credential", err)
		}
		record, err := store.Get(t.Context(), "legacy", revision)
		raw, marshalErr := json.Marshal(record.Connection)
		if err != nil || marshalErr != nil || strings.Contains(string(raw), "old-token") || record.Revision != revision {
			t.Fatal("legacy metadata still contains a secret", err, marshalErr)
		}
	}
	current, err := s.Resolve(t.Context(), admin, "a", "legacy", 0)
	if err != nil || current.Revision != 2 {
		t.Fatal(err)
	}
	if _, err = s.Save(t.Context(), admin, SaveRequest{Connection: current, ExpectedRevision: 2}); err != nil {
		t.Fatal("migrated record cannot be edited without exposing its URL", err)
	}
}
