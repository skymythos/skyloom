package remotetask

import (
	"context"
	"errors"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	customconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/custom"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

type postgresTaskConnector struct {
	tasks                *PostgresRepository
	pool                 *pgxpool.Pool
	owner                identity.Principal
	authorizer, resolver customconnector.Service
}

type postgresConnectorExchanger struct{}

func (postgresConnectorExchanger) Exchange(_ context.Context, _ customconnector.Connector, _, code, _, _ string) (customconnector.TokenGrant, error) {
	return customconnector.TokenGrant{AccessToken: code, RefreshToken: "refresh", Scopes: []string{"read"}, ExpiresAt: new(time.Now().Add(time.Hour))}, nil
}
func (postgresConnectorExchanger) Refresh(context.Context, customconnector.Connector, string, string, string) (customconnector.TokenGrant, error) {
	return customconnector.TokenGrant{AccessToken: "refreshed", RefreshToken: "refresh", Scopes: []string{"read"}, ExpiresAt: new(time.Now().Add(time.Hour))}, nil
}

func newPostgresTaskConnector(t *testing.T) postgresTaskConnector {
	t.Helper()
	tasks, pool, workspace := newPostgresCreationFixture(t, "connector-lifecycle")
	owner := identity.Principal{SubjectID: uuid.NewString(), WorkspaceIDs: []string{workspace}, Roles: []identity.Role{identity.RoleWorkspaceMember}}
	if _, err := pool.Exec(t.Context(), `INSERT INTO users(id,email,display_name,status,password_hash,created_at,updated_at) VALUES($1,$2,'Connector Test','active','unused',now(),now())`, owner.SubjectID, owner.SubjectID+"@example.test"); err != nil {
		t.Fatal(err)
	}
	repository, err := customconnector.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err := repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	service := func() customconnector.Service {
		keys, err := llmgateway.NewAESKeyProvider("test-v1", []byte("0123456789abcdef0123456789abcdef"))
		if err != nil {
			t.Fatal(err)
		}
		repo, err := customconnector.NewPostgresRepository(pool)
		if err != nil {
			t.Fatal(err)
		}
		svc, err := customconnector.New(customconnector.Config{Repository: repo, Cipher: keys, Exchanger: postgresConnectorExchanger{}, PublicBaseURL: "https://console.example"})
		if err != nil {
			t.Fatal(err)
		}
		return svc
	}
	f := postgresTaskConnector{tasks: tasks, pool: pool, owner: owner, authorizer: service(), resolver: service()}
	admin := owner
	admin.Roles = []identity.Role{identity.RoleSystemAdmin}
	secret := "client-secret"
	_, err = f.authorizer.Save(t.Context(), admin, customconnector.SaveRequest{Connector: customconnector.Connector{ID: "jira-work", WorkspaceID: workspace, Name: "Work account", EnvironmentName: "JIRA_TOKEN", AuthorizationURL: "https://auth.example/authorize", TokenURL: "https://auth.example/token", ClientID: "client", Scopes: []string{"read"}, Exposed: true}, ClientSecret: &secret})
	if err != nil {
		t.Fatal(err)
	}
	f.authorize(t, "pg-token-initial")
	return f
}

func (f postgresTaskConnector) authorize(t *testing.T, code string) {
	t.Helper()
	redirect, err := f.authorizer.Begin(t.Context(), f.owner, customconnector.BeginRequest{WorkspaceID: f.owner.WorkspaceIDs[0], ConnectorID: "jira-work"})
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(redirect.URL)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.authorizer.Finish(t.Context(), customconnector.OAuthCallback{State: parsed.Query().Get("state"), Code: code}); err != nil {
		t.Fatal(err)
	}
}
func (f postgresTaskConnector) revoke(t *testing.T) {
	t.Helper()
	statuses, err := f.authorizer.Status(t.Context(), f.owner, f.owner.WorkspaceIDs[0])
	if err != nil || len(statuses) != 1 {
		t.Fatal("authorization status missing", err)
	}
	if _, err := f.authorizer.Revoke(t.Context(), f.owner, f.owner.WorkspaceIDs[0], "jira-work", statuses[0].Revision); err != nil {
		t.Fatal(err)
	}
}
func (f postgresTaskConnector) freeze(record persistedRecord) persistedRecord {
	request, resolution := taskConnectorFixture()
	record.WorkspaceID = f.owner.WorkspaceIDs[0]
	record.Request.WorkspaceID, record.Request.CreatedByUserID = record.WorkspaceID, f.owner.SubjectID
	record.Request.ConnectorSelections = request.ConnectorSelections
	record.CapabilityLock = resolution.Lock
	record.CapabilityLock.ConnectorBindings = []sandbox.ConnectorBindingLock{{CapabilityID: "public/issues", Slot: "jira", ConnectorID: "jira-work", Revision: 1}}
	if record.FrozenLifecycleSpec != nil {
		record.FrozenLifecycleSpec.WorkspaceID = record.WorkspaceID
		record.FrozenLifecycleSpec.Bootstrap.Capabilities = record.CapabilityLock
	}
	if record.FinalSnapshot != nil {
		record.FinalSnapshot.WorkspaceID = record.WorkspaceID
	}
	return record
}
func (f postgresTaskConnector) reload(t *testing.T, record persistedRecord) persistedRecord {
	t.Helper()
	if _, err := f.tasks.Create(t.Context(), record); err != nil {
		t.Fatal(err)
	}
	fresh, err := NewPostgresRepository(f.pool)
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := fresh.Get(t.Context(), record.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	return loaded
}
func (f postgresTaskConnector) refresh(_ context.Context, _ CreateRequest, _ string, lock sandbox.CapabilityLock) (CapabilityResolution, error) {
	return CapabilityResolution{Lock: lock}, nil
}

func TestPostgresTaskRestoreRenewsSelectedCredentialAndHonorsRevocation(t *testing.T) {
	for _, revoked := range []bool{false, true} {
		t.Run(map[bool]string{false: "renewed", true: "revoked"}[revoked], func(t *testing.T) {
			f := newPostgresTaskConnector(t)
			m, provider, _, runner, route := newRestoreTestManager(t)
			record := f.reload(t, f.freeze(m.records["task-restore"]))
			m.repository = f.tasks
			m.records[record.TaskID] = record
			route.workspaceID, route.last.WorkspaceID = record.WorkspaceID, record.WorkspaceID
			runner.snapshot.WorkspaceID = record.WorkspaceID
			m.refreshCapabilities, m.resolveSelectedConnector = f.refresh, f.resolver.ResolveSelected
			f.authorize(t, "pg-token-renewed")
			if revoked {
				f.revoke(t)
			}
			ctx := identity.WithPrincipal(t.Context(), f.owner)
			_, err := m.RestoreRuntime(ctx, RestoreTaskRequest{WorkspaceID: record.WorkspaceID, TaskID: record.TaskID, SnapshotID: "snapshot-ready", RequestedByUserID: f.owner.SubjectID, IdempotencyKey: "postgres-restore"})
			if revoked {
				if !errors.Is(err, taskcontract.ErrTaskCredentialsRequired) || provider.createCount != 0 {
					t.Fatal("revoked database grant reached restored Sandbox", err)
				}
				failed, loadErr := f.tasks.Get(t.Context(), record.TaskID)
				if loadErr != nil || failed.Restore == nil || failed.Restore.State != RestoreFailed || failed.RuntimeGeneration != record.RuntimeGeneration {
					t.Fatal("revoked restore did not persist a failed transition", loadErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			fresh, err := f.tasks.Get(t.Context(), record.TaskID)
			if err != nil || fresh.RuntimeGeneration != 2 || fresh.Restore == nil || fresh.Restore.State != RestoreReady || !reflect.DeepEqual(fresh.CapabilityLock, record.CapabilityLock) || !reflect.DeepEqual(fresh.Request.ConnectorSelections, record.Request.ConnectorSelections) {
				t.Fatal("database restore changed the frozen selection or lost completion", err)
			}
			f.assertNoTaskSecrets(t, record.TaskID)
			if provider.material["mcp:public/issues"]["JIRA_TOKEN"] != "pg-token-renewed" {
				t.Fatal("restore delivered an old encrypted grant")
			}
			for audience, material := range provider.material {
				if strings.HasSuffix(audience, ":connectors") || audience != "mcp:public/issues" && material["JIRA_TOKEN"] != "" {
					t.Fatal("restore credential escaped the selected MCP")
				}
			}
		})
	}
}

func TestPostgresTaskReplacementPreservesFrozenSelectionAndHonorsRevocation(t *testing.T) {
	for _, revoked := range []bool{false, true} {
		t.Run(map[bool]string{false: "renewed", true: "revoked"}[revoked], func(t *testing.T) {
			f := newPostgresTaskConnector(t)
			m, original, runtime, broker := replacementFixture(t)
			record := f.reload(t, f.freeze(original))
			m.refreshCapabilities, m.resolveSelectedConnector = f.refresh, f.resolver.ResolveSelected
			f.authorize(t, "pg-token-renewed")
			if revoked {
				f.revoke(t)
			}
			prepared, leases, err := m.prepareCreationReplacement(identity.WithPrincipal(t.Context(), f.owner), record, runtime)
			if revoked {
				if !errors.Is(err, taskcontract.ErrTaskCredentialsRequired) || len(leases) != 0 || len(broker.issued) != 0 {
					t.Fatal("revoked database grant issued replacement leases", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.tasks.Save(t.Context(), prepared, record.Revision); err != nil {
				t.Fatal(err)
			}
			fresh, err := f.tasks.Get(t.Context(), record.TaskID)
			if err != nil || fresh.RuntimeGeneration != record.RuntimeGeneration+1 || !reflect.DeepEqual(fresh.CapabilityLock, record.CapabilityLock) {
				t.Fatal("replacement lost the frozen database binding", err)
			}
			f.assertNoTaskSecrets(t, record.TaskID)
			found := false
			for _, lease := range leases {
				if strings.HasSuffix(lease.Audience, ":connectors") {
					t.Fatal("replacement issued a global Connector lease")
				}
				if lease.Audience == "mcp:public/issues" {
					material, err := broker.Exchange(t.Context(), lease, lease.Audience)
					if err != nil || string(material["JIRA_TOKEN"]) != "pg-token-renewed" {
						t.Fatal("replacement delivered an old encrypted grant", err)
					}
					found = true
				}
			}
			if !found {
				t.Fatal("replacement did not issue the selected MCP lease")
			}
		})
	}
}

func (f postgresTaskConnector) assertNoTaskSecrets(t *testing.T, taskID string) {
	t.Helper()
	var payload string
	if err := f.pool.QueryRow(t.Context(), `SELECT payload::text FROM task_orchestration_records WHERE task_id=$1`, taskID).Scan(&payload); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(payload, "pg-token-") {
		t.Fatal("raw Connector credential persisted in the task record")
	}
}
