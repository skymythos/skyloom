package application

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	sandboxcatalog "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/catalog"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/locksession"
	development "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/development"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	agentsandbox "github.com/SkyMythos-ai/fusion-harness/components/sandbox/agent-sandbox"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

type lifecycleFaultAPI struct {
	mu       sync.Mutex
	versions map[string]string
	epochs   map[string]string
	mode     string
	before   func(*http.Request, map[string]any)
}

func (api *lifecycleFaultAPI) serve(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if r.Method == http.MethodPatch {
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}
	if api.before != nil {
		api.before(r, body)
	}
	api.mu.Lock()
	defer api.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	path := r.URL.Path
	version, exists := api.versions[path]
	if !exists {
		http.Error(w, "missing", http.StatusNotFound)
		return
	}
	if r.Method == http.MethodPatch {
		metadata := body["metadata"].(map[string]any)
		if metadata["resourceVersion"] != version {
			http.Error(w, "stale version", http.StatusConflict)
			return
		}
		number, _ := strconv.Atoi(version)
		api.versions[path] = strconv.Itoa(number + 1)
		if annotations, ok := metadata["annotations"].(map[string]any); ok {
			api.epochs[path], _ = annotations["fusion.io/lifecycle-operation-version"].(string)
		}
		if spec, ok := body["spec"].(map[string]any); ok {
			api.mode, _ = spec["operatingMode"].(string)
		}
		_, _ = w.Write([]byte(`{}`))
		return
	}
	name, uid := "fusion-task-dev-owner", "sandbox-uid"
	if strings.Contains(path, "persistentvolumeclaims") {
		name, uid = "dev-owner", "pvc-uid"
	}
	metadata := map[string]any{"name": name, "uid": uid, "resourceVersion": version, "labels": map[string]string{"app.kubernetes.io/managed-by": "fusion", "fusion.io/installation-id": "fusion-local", "fusion.io/task-id": "dev-owner", "fusion.io/user-id": "owner"}, "annotations": map[string]string{"fusion.io/spec-digest": "spec", "fusion.io/lifecycle-operation-version": api.epochs[path]}}
	_ = json.NewEncoder(w).Encode(map[string]any{"metadata": metadata, "spec": map[string]any{"operatingMode": api.mode, "resources": map[string]any{"requests": map[string]string{"storage": "50Gi"}}}, "status": map[string]string{"phase": "Bound"}})
}

type startFaultProvider struct {
	*agentsandbox.Adapter
	beforeStart func()
}

func (provider *startFaultProvider) Start(ctx context.Context, handle sandbox.Handle) error {
	provider.beforeStart()
	return provider.Adapter.Start(ctx, handle)
}

func postgresFencingFixture(t *testing.T) (*development.Service, *pgxpool.Pool, *agentsandbox.Adapter, *lifecycleFaultAPI, identity.Principal, development.PersonalEnvironment) {
	t.Helper()
	owner := identity.Principal{SubjectID: uuid.NewString()}
	now := time.Now().UTC()
	purgeAfter := now.Add(7 * 24 * time.Hour)
	record := development.PersonalEnvironment{ID: "dev-owner", UserID: owner.SubjectID, Name: "machine", Size: "standard", Image: "registry.example/dev@sha256:" + strings.Repeat("a", 64), ImageTemplateID: "default", OperatingSystem: "linux", CPUMillis: 2000, MemoryMiB: 4096, RuntimeRevision: "1", TemplateRef: "fusion-development", ManagedServicesJSON: json.RawMessage("[]"), AgentCLIPlanJSON: json.RawMessage("{}"), AgentCLIStatusesJSON: json.RawMessage("[]"), WorkspaceSizeGiB: 50, StorageProfile: "standard", DesiredState: development.DesiredStopped, ObservedState: development.StatusDeleted, LastActivityAt: now, DeletedAt: &now, PurgeAfter: &purgeAfter, BackupStatus: development.BackupDisabled, LegacyMigrationStatus: development.LegacyMigrationNotApplicable, CreatedAt: now, UpdatedAt: now}
	pool, _, err := identity.OpenPostgres(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repository := development.NewPostgresRepository(pool)
	if err := repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), "INSERT INTO users(id,email,display_name,status,password_hash,created_at,updated_at) VALUES($1,$2,'Fencing Test','active','unused',now(),now())", owner.SubjectID, owner.SubjectID+"@example.test"); err != nil {
		t.Fatal(err)
	}
	api := &lifecycleFaultAPI{mode: "Suspended", versions: map[string]string{"/apis/agents.x-k8s.io/v1beta1/namespaces/fusion/sandboxes/fusion-task-dev-owner": "1", "/api/v1/namespaces/fusion/persistentvolumeclaims/dev-owner": "1"}, epochs: map[string]string{}}
	server := httptest.NewServer(http.HandlerFunc(api.serve))
	t.Cleanup(server.Close)
	adapter, err := agentsandbox.New(agentsandbox.Config{APIURL: server.URL, Namespace: "fusion", InstallationID: "fusion-local", DefaultImage: record.Image})
	if err != nil {
		t.Fatal(err)
	}
	handle := sandbox.Handle{ID: "agentsandbox:fusion/fusion-task-dev-owner", TaskID: "dev-owner", ProviderID: "agent-sandbox", ProviderInstanceID: "fusion-local", SpecDigest: "spec", Properties: map[string]string{"namespace": "fusion", "installation": "fusion-local", "sandbox": "fusion-task-dev-owner", "secret": "fusion-task-dev-owner"}}
	handleJSON, err := json.Marshal(handle)
	if err != nil {
		t.Fatal(err)
	}
	record.UserID, record.Handle, record.WorkspaceReference, record.WorkspaceIdentity = owner.SubjectID, string(handleJSON), "dev-owner", "pvc-uid"
	record, err = repository.CreatePersonalEnvironment(t.Context(), record)
	if err != nil {
		t.Fatal(err)
	}
	service, err := development.New(development.Config{Provider: adapter, EnvironmentRepository: repository, InstallationID: "fusion-local", Image: record.Image})
	if err != nil {
		t.Fatal(err)
	}
	return service, pool, adapter, api, owner, record
}

func terminateLifecycleSession(ctx context.Context, t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	var terminated bool
	// 等待后台退出并释放锁；仅确认终止信号已发送时，新持有者仍可能读到 busy。
	query := "SELECT pg_terminate_backend(l.pid,5000) FROM pg_locks l JOIN pg_stat_activity a ON a.pid=l.pid WHERE l.locktype='advisory' AND l.granted AND a.datname=current_database() AND l.pid<>pg_backend_pid() LIMIT 1"
	if err := pool.QueryRow(ctx, query).Scan(&terminated); err != nil || !terminated {
		t.Fatalf("terminate lifecycle session: terminated=%t err=%v", terminated, err)
	}
}

func TestLostLifecycleLockRejectsOldRestoreAndCompensation(t *testing.T) {
	t.Parallel()
	_, pool, adapter, api, owner, record := postgresFencingFixture(t)
	second := lifecycleFaultService(t, pool, adapter, record, nil)
	released := 0
	provider := &startFaultProvider{Adapter: adapter, beforeStart: func() {
		terminateLifecycleSession(t.Context(), t, pool)
		if _, err := second.Restore(t.Context(), owner, record.ID); err != nil {
			t.Fatalf("new owner could not restore: %v", err)
		}
	}}
	first := lifecycleFaultService(t, pool, provider, record, func(context.Context, string, string) error { released++; return nil })
	if _, err := first.Restore(t.Context(), owner, record.ID); !errors.Is(err, sandbox.ErrLifecycleSuperseded) {
		t.Fatalf("old restore was accepted: %v", err)
	}
	stored, err := development.NewPostgresRepository(pool).GetPersonalEnvironment(t.Context(), owner.SubjectID)
	if err != nil || stored.DeletedAt != nil || stored.DesiredState != development.DesiredRunning || api.operatingMode() != "Running" || released != 0 {
		t.Fatalf("old compensation affected new restore: state=%+v mode=%s released=%d err=%v", stored, api.operatingMode(), released, err)
	}
}

func TestLostLifecycleLockRejectsInFlightStopAfterNewStart(t *testing.T) {
	t.Parallel()
	_, pool, adapter, api, owner, record := postgresFencingFixture(t)
	released := 0
	first := lifecycleFaultService(t, pool, adapter, record, func(context.Context, string, string) error { released++; return nil })
	if _, err := first.Restore(t.Context(), owner, record.ID); err != nil {
		t.Fatal(err)
	}
	second := lifecycleFaultService(t, pool, adapter, record, nil)
	var once sync.Once
	api.before = func(r *http.Request, body map[string]any) {
		if r.Method == http.MethodPatch && body["spec"] != nil && body["spec"].(map[string]any)["operatingMode"] == "Suspended" {
			once.Do(func() {
				terminateLifecycleSession(t.Context(), t, pool)
				if _, err := second.Start(t.Context(), owner, record.ID); err != nil {
					t.Errorf("new owner start: %v", err)
				}
			})
		}
	}
	if _, err := first.Stop(t.Context(), owner, record.ID); !errors.Is(err, sandbox.ErrLifecycleSuperseded) {
		t.Fatalf("old in-flight stop was accepted: %v", err)
	}
	stored, err := development.NewPostgresRepository(pool).GetPersonalEnvironment(t.Context(), owner.SubjectID)
	if err != nil || stored.DesiredState != development.DesiredRunning || api.operatingMode() != "Running" || released != 0 {
		t.Fatalf("stale stop affected takeover: state=%+v mode=%s released=%d err=%v", stored, api.operatingMode(), released, err)
	}
}

func TestLostLifecycleLockCannotWriteThroughHealthyPool(t *testing.T) {
	t.Parallel()
	_, pool, _, _, owner, record := postgresFencingFixture(t)
	catalog := sandboxcatalog.NewPostgresRepository(pool)
	if err := catalog.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	err := development.NewPostgresRepository(pool).WithLifecycleOperation(t.Context(), owner.SubjectID, func(ctx context.Context) error {
		terminateLifecycleSession(ctx, t, pool)
		if _, err := development.NewPostgresRepository(pool).SavePersonalEnvironment(ctx, record, record.Revision); !errors.Is(err, sandbox.ErrLifecycleSuperseded) {
			t.Fatal("lost session changed lifecycle record")
		}
		reservation := sandboxcatalog.ResourceReservation{ProviderInstanceID: "fusion-local", Identity: record.ID, Released: true, UpdatedAt: time.Now().UTC()}
		if err := catalog.UpsertReservation(ctx, reservation); !errors.Is(err, sandbox.ErrLifecycleSuperseded) {
			t.Fatal("lost session wrote reservation through healthy pool")
		}
		return nil
	})
	if !errors.Is(err, sandbox.ErrLifecycleSuperseded) {
		t.Fatal(err)
	}
}

func (api *lifecycleFaultAPI) operatingMode() string {
	api.mu.Lock()
	defer api.mu.Unlock()
	return api.mode
}

func TestLifecycleVersionSurvivesRepositoryReplacementAndRejectsUnlockedSession(t *testing.T) {
	t.Parallel()
	_, pool, _, _, owner, record := postgresFencingFixture(t)
	repository := development.NewPostgresRepository(pool)
	var first uint64
	err := repository.WithLifecycleOperation(t.Context(), owner.SubjectID, func(ctx context.Context) error {
		first = sandbox.LifecycleOperationVersion(ctx)
		if _, err := locksession.Query(ctx, pool).Exec(ctx, "SELECT pg_advisory_unlock_all()"); err != nil {
			return err
		}
		if _, err := development.NewPostgresRepository(pool).SavePersonalEnvironment(ctx, record, record.Revision); !errors.Is(err, sandbox.ErrLifecycleSuperseded) {
			t.Fatalf("live session wrote after unlocking: %v", err)
		}
		return nil
	})
	if !errors.Is(err, sandbox.ErrLifecycleSuperseded) {
		t.Fatalf("unlocked session reported success: %v", err)
	}
	if err := development.NewPostgresRepository(pool).WithLifecycleOperation(t.Context(), owner.SubjectID, func(ctx context.Context) error {
		if sandbox.LifecycleOperationVersion(ctx) <= first {
			t.Fatal("operation version reused after repository replacement")
		}
		return sandbox.CheckLifecycleOperation(ctx)
	}); err != nil {
		t.Fatal(err)
	}
}

func lifecycleFaultService(t *testing.T, pool *pgxpool.Pool, provider sandbox.Provider, record development.PersonalEnvironment, release func(context.Context, string, string) error) *development.Service {
	t.Helper()
	service, err := development.New(development.Config{Provider: provider, EnvironmentRepository: development.NewPostgresRepository(pool), InstallationID: "fusion-local", Image: record.Image, ReleaseResources: release})
	if err != nil {
		t.Fatal(err)
	}
	return service
}
