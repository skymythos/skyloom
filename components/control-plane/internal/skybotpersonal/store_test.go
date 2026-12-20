package skybotpersonal

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

func openStore(t *testing.T) *Store {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	store := NewStore(pool)
	for range 2 {
		if err := store.Migrate(t.Context(), true); err != nil {
			t.Fatal(err)
		}
	}
	return store
}

func pairDevice(t *testing.T, store *Store, owner string) Device {
	t.Helper()
	pairing, err := store.CreatePairing(t.Context(), owner)
	if err != nil {
		t.Fatal(err)
	}
	device, err := store.Pair(t.Context(), pairing.Code)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.Pair(t.Context(), pairing.Code); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("replayed code accepted: %v", err)
	}
	return device
}

func connectDevice(t *testing.T, store *Store, owner string, device Device) {
	t.Helper()
	if job, err := store.Claim(t.Context(), device.Token); err != nil || job != nil {
		t.Fatalf("first poll: %+v, %v", job, err)
	}
	job, err := store.RequestConnection(t.Context(), owner, KindConnect)
	if err != nil {
		t.Fatal(err)
	}
	if pending, err := store.Status(t.Context(), owner); err != nil || !pending.Pending || pending.Connected {
		t.Fatalf("bad pending projection: %+v %v", pending, err)
	}
	claimed, err := store.Claim(t.Context(), device.Token)
	if err != nil || claimed == nil || claimed.ID != job.ID {
		t.Fatalf("claim = %+v, %v", claimed, err)
	}
	models := []Model{{ID: "gpt-6.1-sol", DisplayName: "GPT 6.1 Sol", Runtimes: []string{RuntimePi, RuntimeCodex}}, {ID: "pi-only", Runtimes: []string{RuntimePi}}}
	if err := store.Complete(t.Context(), device.Token, claimed.ID, Completion{OK: true, Connected: true, Models: models}); err != nil {
		t.Fatal(err)
	}
}

func TestConcurrentPostgresMigration(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	store := NewStore(pool)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if err := store.Migrate(t.Context(), true); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if _, err := store.CreatePairing(t.Context(), "alice"); err != nil {
		t.Fatalf("paired device schema is unusable after migration: %v", err)
	}
}

func TestPostgresPairingDoesNotReportOnlineUntilFirstPoll(t *testing.T) {
	store := openStore(t)
	ctx := t.Context()
	device := pairDevice(t, store, "alice")
	if status, err := store.Status(ctx, "alice"); err != nil || !status.Paired || status.Online {
		t.Fatalf("paired without polling: %+v, %v", status, err)
	}
	if job, err := store.Claim(ctx, device.Token); err != nil || job != nil {
		t.Fatalf("first poll: %+v, %v", job, err)
	}
	if status, err := store.Status(ctx, "alice"); err != nil || !status.Paired || !status.Online {
		t.Fatalf("paired after polling: %+v, %v", status, err)
	}
}

func TestPostgresPairingAndExplicitSubscriptionScopes(t *testing.T) {
	store := openStore(t)
	ctx := t.Context()
	if status, err := store.Status(ctx, "alice"); err != nil || status.Paired {
		t.Fatalf("fresh status: %+v %v", status, err)
	}
	device := pairDevice(t, store, "alice")
	other := pairDevice(t, store, "bob")
	var storedHash []byte
	if err := store.pool.QueryRow(ctx, `SELECT token_hash FROM skybot_personal_runners WHERE owner_id='alice'`).Scan(&storedHash); err != nil || string(storedHash) != string(secretHash(device.Token)) {
		t.Fatal("device token not stored as digest")
	}
	connectDevice(t, store, "alice", device)
	if status, err := store.Status(ctx, "alice"); err != nil || !status.Connected || !status.Online || len(status.Models) != 2 {
		t.Fatalf("connected status: %+v %v", status, err)
	}
	assertScopeAdmission(t, store)

	job, err := store.Submit(ctx, "alice", validRequest())
	if err != nil {
		t.Fatal(err)
	}
	if job.Prompt != "" {
		t.Fatal("prompt leaked in submission response")
	}
	resume, err := store.Submit(ctx, "alice", validRequest())
	if err != nil || resume.ID != job.ID {
		t.Fatalf("retry returned %q, %v", resume.ID, err)
	}
	mismatch := validRequest()
	mismatch.Prompt = "a different prompt"
	if _, err := store.Submit(ctx, "alice", mismatch); !errors.Is(err, ErrConflict) {
		t.Fatalf("conflicting retry: %v", err)
	}
	assertWorkerFencing(t, store, device, other, job)
}

func validRequest() Inference {
	return Inference{WorkspaceID: "workspace-a", IdempotencyKey: "retry-key", Usage: UsageTask, Runtime: RuntimeCodex, Model: "gpt-6.1-sol", Prompt: "hello"}
}

func assertScopeAdmission(t *testing.T, store *Store) {
	t.Helper()
	ctx := t.Context()
	for name, request := range map[string]Inference{
		"automation":               {Usage: "automation", Runtime: RuntimeCodex, Model: "gpt-6.1-sol", Prompt: "hi"},
		"chat cannot select Codex": {Usage: UsageChat, Runtime: RuntimeCodex, Model: "gpt-6.1-sol", Prompt: "hi"},
	} {
		if _, err := store.Submit(ctx, "alice", request); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := store.Submit(ctx, "alice", Inference{Usage: UsageTask, Runtime: RuntimeCodex, Model: "pi-only", Prompt: "hi"}); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("unsupported model admitted: %v", err)
	}
}

func assertWorkerFencing(t *testing.T, store *Store, device, other Device, job Job) {
	t.Helper()
	ctx := t.Context()
	if _, _, err := store.Result(ctx, "alice", "workspace-b", job.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-workspace result: %v", err)
	}
	if _, _, err := store.Result(ctx, "bob", "workspace-a", job.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-user result: %v", err)
	}
	if claimed, err := store.Claim(ctx, other.Token); err != nil || claimed != nil {
		t.Fatalf("cross-user claim: %+v, %v", claimed, err)
	}
	if err := store.Complete(ctx, other.Token, job.ID, Completion{OK: true, Reply: "wrong"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-user completion: %v", err)
	}

	claimed, err := store.Claim(ctx, device.Token)
	if err != nil || claimed == nil || claimed.ID != job.ID || claimed.Prompt != "hello" || claimed.OwnerID != "alice" || claimed.WorkspaceID != "workspace-a" {
		t.Fatalf("own claim: %+v, %v", claimed, err)
	}
	var persistedPrompt string
	if err := store.pool.QueryRow(ctx, `SELECT prompt FROM skybot_personal_jobs WHERE id=$1`, job.ID).Scan(&persistedPrompt); err != nil || persistedPrompt != "" {
		t.Fatal("claimed prompt was retained")
	}
	if err := store.Complete(ctx, device.Token, job.ID, Completion{OK: true, Reply: "hi"}); err != nil {
		t.Fatal(err)
	}
	if err := store.Complete(ctx, device.Token, job.ID, Completion{OK: true, Reply: "different"}); err != nil {
		t.Fatal(err)
	}
	result, err := store.Wait(ctx, "alice", job.ID)
	if err != nil || !result.OK || result.Reply != "hi" {
		t.Fatalf("receipt: %+v, %v", result, err)
	}
}

func TestPostgresConcurrentClaimsDisconnectAndFencing(t *testing.T) {
	store := openStore(t)
	ctx := t.Context()
	device := pairDevice(t, store, "alice")
	connectDevice(t, store, "alice", device)
	job, err := store.Submit(ctx, "alice", validRequest())
	if err != nil {
		t.Fatal(err)
	}
	assertSingleClaim(t, store, device.Token, job.ID)
	disconnect, err := store.RequestConnection(ctx, "alice", KindDisconnect)
	if err != nil {
		t.Fatal(err)
	}
	secondRequest := validRequest()
	secondRequest.IdempotencyKey = "different-key"
	if _, err := store.Submit(ctx, "alice", secondRequest); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("admitted inference while disconnecting: %v", err)
	}
	if canceled, err := store.Heartbeat(ctx, device.Token, job.ID); err != nil || !canceled {
		t.Fatalf("disconnect did not cancel prior job: %v %v", canceled, err)
	}
	if claimed, err := store.Claim(ctx, device.Token); err != nil || claimed != nil {
		t.Fatalf("issued concurrent command: %+v %v", claimed, err)
	}
	if err := store.Complete(ctx, device.Token, job.ID, Completion{OK: true, Reply: "must not commit"}); err != nil {
		t.Fatal(err)
	}
	if result, err := store.Wait(ctx, "alice", job.ID); err != nil || result.OK || result.Error != "canceled" {
		t.Fatalf("canceled outcome: %+v %v", result, err)
	}
	if claimed, err := store.Claim(ctx, device.Token); err != nil || claimed == nil || claimed.ID != disconnect.ID {
		t.Fatalf("disconnect claim: %+v %v", claimed, err)
	}
	if err := store.Complete(ctx, device.Token, disconnect.ID, Completion{Error: "remote secret leaked here"}); err != nil {
		t.Fatal(err)
	}
	if status, err := store.Status(ctx, "alice"); err != nil || status.Connected || status.Pending || status.Error != "revocation_unconfirmed" {
		t.Fatalf("disconnect status: %+v %v", status, err)
	}
	if err := store.Unpair(ctx, "alice"); err != nil {
		t.Fatal(err)
	}
	pairDevice(t, store, "alice")
	if _, err := store.Claim(ctx, device.Token); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("old token survived unpair: %v", err)
	}
}

func assertSingleClaim(t *testing.T, store *Store, credential, jobID string) {
	t.Helper()
	found := make(chan *Job, 5)
	var wg sync.WaitGroup
	for range cap(found) {
		wg.Go(func() {
			claim, err := store.Claim(t.Context(), credential)
			if err != nil {
				t.Error(err)
			}
			if claim != nil {
				found <- claim
			}
		})
	}
	wg.Wait()
	close(found)
	if len(found) != 1 || (<-found).ID != jobID {
		t.Fatal("claim did not have exactly one winner")
	}
}

func TestPostgresActiveJobIsScopedAndPromptFree(t *testing.T) {
	store := openStore(t)
	ctx := t.Context()
	device := pairDevice(t, store, "alice")
	other := pairDevice(t, store, "bob")
	connectDevice(t, store, "alice", device)
	job, err := store.Submit(ctx, "alice", validRequest())
	if err != nil {
		t.Fatal(err)
	}
	if current, err := store.ActiveJob(ctx, device.Token, job.ID); err != nil || current != nil {
		t.Fatalf("queued job reported active: %+v, %v", current, err)
	}
	if actual, err := store.Claim(ctx, device.Token); err != nil || actual == nil {
		t.Fatalf("claim: %+v, %v", actual, err)
	}
	if current, err := store.ActiveJob(ctx, other.Token, job.ID); err != nil || current != nil {
		t.Fatalf("leaked active job to another device: %+v, %v", current, err)
	}
	if _, err := store.ActiveJob(ctx, "invalid", job.ID); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("invalid credential returned: %v", err)
	}
	expected := Job{ID: job.ID, OwnerID: "alice", WorkspaceID: "workspace-a", Usage: UsageTask, Kind: KindInference}
	if current, err := store.ActiveJob(ctx, device.Token, job.ID); err != nil || current == nil || *current != expected {
		t.Fatalf("active job metadata: %+v, %v", current, err)
	}
	if err := store.Cancel(ctx, "alice", job.ID); err != nil {
		t.Fatal(err)
	}
	if canceled, err := store.Heartbeat(ctx, device.Token, job.ID); err != nil || !canceled {
		t.Fatalf("canceled flag: %v, %v", canceled, err)
	}
	if err := store.Complete(ctx, device.Token, job.ID, Completion{Error: "canceled"}); err != nil {
		t.Fatal(err)
	}
	if current, err := store.ActiveJob(ctx, device.Token, job.ID); err != nil || current != nil {
		t.Fatalf("finished job reported active: %+v, %v", current, err)
	}
}

func TestPostgresExpiredLeaseCannotPublishOrReplay(t *testing.T) {
	store := openStore(t)
	ctx := t.Context()
	device := pairDevice(t, store, "alice")
	connectDevice(t, store, "alice", device)
	job, err := store.Submit(ctx, "alice", validRequest())
	if err != nil {
		t.Fatal(err)
	}
	if claimed, err := store.Claim(ctx, device.Token); err != nil || claimed == nil {
		t.Fatalf("claim %+v, %v", claimed, err)
	}
	_, err = store.pool.Exec(ctx, `UPDATE skybot_personal_jobs SET lease_until=clock_timestamp()-interval '1 second' WHERE id=$1`, job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if canceled, err := store.Heartbeat(ctx, device.Token, job.ID); err != nil || !canceled {
		t.Fatalf("old lease survived %v, %v", canceled, err)
	}
	if err := store.Complete(ctx, device.Token, job.ID, Completion{OK: true, Reply: "late"}); err != nil {
		t.Fatal(err)
	}
	if result, err := store.Wait(ctx, "alice", job.ID); err != nil || result.OK || result.Error != "runner_offline" {
		t.Fatalf("expired result: %+v, %v", result, err)
	}
	if claimed, err := store.Claim(ctx, device.Token); err != nil || claimed != nil {
		t.Fatalf("expired job replayed %+v, %v", claimed, err)
	}
}

func TestJobSerializationAndProjection(t *testing.T) {
	job := Job{ID: "id", Kind: KindInference, OwnerID: "privateOwner", WorkspaceID: "privateWorkspace", Prompt: "text"}
	output, err := json.Marshal(job)
	if err != nil || strings.Contains(string(output), "private") {
		t.Fatalf("serialized job: %s, %v", output, err)
	}
	result := normalizeCompletion(KindConnect, "running", Completion{OK: true, Connected: true, Reply: "hidden", Models: []Model{
		{ID: "allowed", Runtimes: []string{"future", RuntimeCodex, RuntimeCodex}},
		{ID: "allowed", Runtimes: []string{RuntimePi}},
		{ID: "illegal model", Runtimes: []string{RuntimePi}},
	}})
	if !result.OK || result.Reply != "" || len(result.Models) != 1 || len(result.Models[0].Runtimes) != 1 || result.Models[0].Runtimes[0] != RuntimeCodex {
		t.Fatalf("projection: %+v", result)
	}
	if err := NewStore(nil).Migrate(context.Background()); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
}

func TestPlatformSettingsDisableClearsQueuedWork(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	store := NewStore(pool)
	ctx := t.Context()
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	settings, err := store.PlatformSettings(ctx)
	if err != nil || settings.Enabled || settings.Revision != 0 {
		t.Fatalf("default: %+v %v", settings, err)
	}
	if _, err := store.CreatePairing(ctx, "alice"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("disabled pairing: %v", err)
	}
	settings, err = store.SavePlatformSettings(ctx, true, settings.Revision)
	if err != nil || !settings.Enabled {
		t.Fatalf("enable: %+v %v", settings, err)
	}
	if _, err := store.SavePlatformSettings(ctx, false, 0); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale save: %v", err)
	}
	device := pairDevice(t, store, "alice")
	connectDevice(t, store, "alice", device)
	job, err := store.Submit(ctx, "alice", Inference{Usage: UsageChat, Runtime: RuntimePi, Model: "gpt-6.1-sol", Prompt: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	settings, err = store.SavePlatformSettings(ctx, false, settings.Revision)
	if err != nil {
		t.Fatal(err)
	}
	status, err := store.Status(ctx, "alice")
	if err != nil || status.Enabled || status.Paired || len(status.Models) != 0 {
		t.Fatalf("disabled status: %+v %v", status, err)
	}
	if claimed, err := store.Claim(ctx, device.Token); err != nil || claimed != nil {
		t.Fatalf("disabled claim: %+v %v", claimed, err)
	}
	var state, prompt string
	if err := pool.QueryRow(ctx, `SELECT state,prompt FROM skybot_personal_jobs WHERE id=$1`, job.ID).Scan(&state, &prompt); err != nil || state != "finished" || prompt != "" {
		t.Fatalf("queued job: %s %q %v", state, prompt, err)
	}
	if _, err := store.SavePlatformSettings(ctx, true, settings.Revision); err != nil {
		t.Fatal(err)
	}
	if claimed, err := store.Claim(ctx, device.Token); err != nil || claimed != nil {
		t.Fatalf("re-enabled claim: %+v %v", claimed, err)
	}
	if err := store.Migrate(ctx, true); err != nil {
		t.Fatal(err)
	}
}

func TestPlatformSettingsSerializesAdmission(t *testing.T) {
	store := openStore(t)
	ctx := t.Context()
	tx, err := store.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := requireEnabled(ctx, tx); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := store.SavePlatformSettings(ctx, false, 0); done <- err }()
	select {
	case err := <-done:
		t.Fatalf("disable passed an active admission lock: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreatePairing(ctx, "bob"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("admission after disable: %v", err)
	}
	if err := store.Migrate(ctx, true); err != nil {
		t.Fatal(err)
	}
	settings, err := store.PlatformSettings(ctx)
	if err != nil || settings.Enabled {
		t.Fatalf("legacy flag overwrote setting: %+v %v", settings, err)
	}
}

func TestPlatformSettingsDisablePreservesCanonicalReplay(t *testing.T) {
	store := openStore(t)
	ctx := t.Context()
	device := pairDevice(t, store, "alice")
	connectDevice(t, store, "alice", device)
	request := validRequest()
	request.IdempotencyKey = "resume-after-disable"
	storedRequest := request
	storedRequest.IdempotencyKey = canonicalKeyPrefix + request.IdempotencyKey
	storedRequest.canonical = true
	job, err := store.Submit(ctx, "alice", storedRequest)
	if err != nil {
		t.Fatal(err)
	}
	claimed, err := store.Claim(ctx, device.Token)
	if err != nil || claimed == nil || claimed.ID != job.ID {
		t.Fatalf("claim: %+v %v", claimed, err)
	}
	if _, err = store.SavePlatformSettings(ctx, false, 0); err != nil {
		t.Fatal(err)
	}

	replica := NewStore(store.pool)
	replayed, err := replica.Submit(ctx, "alice", storedRequest)
	if err != nil || replayed.ID != job.ID {
		t.Fatalf("resume in-flight on another replica: %+v %v", replayed, err)
	}
	newRequest := request
	newRequest.IdempotencyKey = "new-after-disable"
	if _, err := replica.Submit(ctx, "alice", newRequest); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("new admission after disable: %v", err)
	}
	const answer = "finished after disable"
	if err := store.Complete(ctx, device.Token, job.ID, Completion{OK: true, Reply: answer}); err != nil {
		t.Fatal(err)
	}
	reply, err := replica.Run(ctx, "alice", request)
	if err != nil || reply != answer {
		t.Fatalf("replay completed receipt after disable: %q %v", reply, err)
	}
}
