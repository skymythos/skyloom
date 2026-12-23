package platformconfighttp

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	sandboxcatalog "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/catalog"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestSandboxProviderInstanceSaveAfterLegacyCatalogUpgrade(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err = iam.NewPostgresRepository(pool).Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	repository := sandboxcatalog.NewPostgresRepository(pool)
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	// 还原旧安装中的目录数据，而非经当前业务校验创建新的旧协议记录。
	definition := sandboxcatalog.ProviderDefinition{
		ID: "fusion-agent-sandbox", Name: "Kubernetes Agent Sandbox",
		ProtocolVersions: []string{"fusion.sandbox/v1"},
		Features:         []sandboxcatalog.Feature{{Name: "lifecycle", Version: 1}},
		ArtifactKinds:    []sandboxcatalog.ArtifactKind{sandboxcatalog.ArtifactOCIImage},
		Platforms:        []string{"linux/amd64"}, UpdatedBy: "bootstrap", UpdatedAt: time.Now().UTC(),
	}
	if _, err = repository.SaveDefinition(t.Context(), definition, 0); err != nil {
		t.Fatal(err)
	}
	instance := sandboxcatalog.ProviderInstance{
		ID: "fusion-agent-sandbox-local", ProviderID: definition.ID,
		Endpoint: "builtin://agent-sandbox", ProtocolVersions: definition.ProtocolVersions,
		Features: definition.Features, ArtifactKinds: definition.ArtifactKinds,
		Platforms: definition.Platforms, RunnerAccessModes: []sandboxcatalog.RunnerAccessMode{sandboxcatalog.RunnerAccessRelay},
		State: sandboxcatalog.InstanceEnabled, Capacity: sandboxcatalog.CapacityAvailable,
		UpdatedBy: "bootstrap", UpdatedAt: definition.UpdatedAt,
	}
	if _, err = repository.SaveInstance(t.Context(), instance, 0); err != nil {
		t.Fatal(err)
	}
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	service, err := sandboxcatalog.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	handler := New(Config{SandboxCatalog: service})
	admin := iam.Principal{SubjectID: "admin", Roles: []iam.Role{iam.RoleSystemAdmin}}
	listed := assertEnvelope(t, serve(handler, http.MethodGet, "/api/v1/sandbox-provider-instance/list", "", admin, ""), http.StatusOK, "ok")
	items := listed.Data.([]any)
	if len(items) != 1 {
		t.Fatalf("instances = %#v, want preserved legacy instance", listed.Data)
	}
	editable := items[0].(map[string]any)
	expectedRevision := editable["revision"]
	// 与 ProviderClusterDrawer 相同：去除只读字段，保留目录能力，填写名称与资源预算。
	for _, key := range []string{"revision", "updatedAt", "updatedBy", "connectionTokenConfigured", "connectionStatus", "supportsPersistentWorkspace", "allocationStatus", "allocatedCpuMillis", "allocatedMemoryMiB", "credentialRef", "region"} {
		delete(editable, key)
	}
	editable["name"], editable["cpuBudgetMillis"], editable["memoryBudgetMiB"] = "生产集群", 64000, 131072
	encode := func(value any) string {
		t.Helper()
		body, encodeErr := json.Marshal(value)
		if encodeErr != nil {
			t.Fatal(encodeErr)
		}
		return string(body)
	}
	stale := map[string]any{}
	for key, value := range editable {
		stale[key] = value
	}
	stale["protocolVersions"] = []string{"fusion.sandbox/v1"}
	assertEnvelope(t, serve(handler, http.MethodPost, "/api/v1/sandbox-provider-instance/save", encode(map[string]any{"instance": stale, "expectedRevision": 1}), admin, "before-upgrade"), http.StatusConflict, "sandbox_catalog.revision_conflict")
	payload := encode(map[string]any{"instance": editable, "expectedRevision": expectedRevision})
	saved := assertEnvelope(t, serve(handler, http.MethodPost, "/api/v1/sandbox-provider-instance/save", payload, admin, "save-existing"), http.StatusOK, "ok")
	result := saved.Data.(map[string]any)
	if result["id"] != instance.ID || result["name"] != "生产集群" || result["cpuBudgetMillis"] != float64(64000) || result["memoryBudgetMiB"] != float64(131072) {
		t.Fatalf("saved instance = %#v", result)
	}
	protocols := result["protocolVersions"].([]any)
	if len(protocols) != 1 || protocols[0] != sandboxcatalog.ProtocolVersion {
		t.Fatalf("protocols = %#v, want current Provider V1", protocols)
	}
	assertEnvelope(t, serve(handler, http.MethodPost, "/api/v1/sandbox-provider-instance/save", payload, admin, "stale-existing"), http.StatusConflict, "sandbox_catalog.revision_conflict")
	// 新接入集群同样来自升级后的 Provider 定义，ID 继续由服务器生成。
	definitions := assertEnvelope(t, serve(handler, http.MethodGet, "/api/v1/sandbox-provider-definition/list", "", admin, ""), http.StatusOK, "ok")
	editable["id"] = ""
	editable["protocolVersions"] = definitions.Data.([]any)[0].(map[string]any)["protocolVersions"]
	created := assertEnvelope(t, serve(handler, http.MethodPost, "/api/v1/sandbox-provider-instance/save", encode(map[string]any{"instance": editable, "expectedRevision": 0}), admin, "create-new"), http.StatusCreated, "ok")
	if id := created.Data.(map[string]any)["id"]; id == "" || id == instance.ID {
		t.Fatalf("generated ID = %#v", id)
	}
}
