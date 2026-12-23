package managed

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/e2bpool"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type testSecretCipher struct {
	version string
	key     [32]byte
}

func newTestSecretCipher(t *testing.T) *testSecretCipher {
	t.Helper()
	var k [32]byte
	for i := range k {
		k[i] = byte(i + 11)
	}
	return &testSecretCipher{version: "v1", key: k}
}

func (c *testSecretCipher) Version() string { return c.version }

func (c *testSecretCipher) Wrap(_ context.Context, plaintext, aad []byte) (string, error) {
	block, err := aes.NewCipher(c.key[:])
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(gcm.Seal(nonce, nonce, plaintext, aad)), nil
}

func (c *testSecretCipher) Unwrap(_ context.Context, version, encoded string, aad []byte) ([]byte, error) {
	if version != c.version {
		return nil, errors.New("version mismatch")
	}
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(c.key[:])
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	ns := gcm.NonceSize()
	if len(raw) < ns {
		return nil, errors.New("short ciphertext")
	}
	return gcm.Open(nil, raw[:ns], raw[ns:], aad)
}

type storedSecretRow struct {
	version    string
	ciphertext string
	updatedAt  time.Time
}

type fakeSecretPG struct {
	mu    sync.Mutex
	rows  map[string]storedSecretRow
	nowFn func() time.Time
}

func (f *fakeSecretPG) Exec(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := time.Now().UTC()
	if f.nowFn != nil {
		now = f.nowFn()
	}
	switch {
	case strings.Contains(sql, "INSERT INTO managed_run_secrets") && len(args) >= 5:
		f.rows[runMapKey(args[0].(string), args[1].(string))] = storedSecretRow{
			version: args[2].(string), ciphertext: args[3].(string), updatedAt: args[4].(time.Time),
		}
	case strings.Contains(sql, "DELETE FROM managed_run_secrets WHERE updated_at") && len(args) >= 1:
		cutoff := args[0].(time.Time)
		for k, r := range f.rows {
			if r.updatedAt.Before(cutoff) {
				delete(f.rows, k)
			}
		}
	case strings.Contains(sql, "DELETE FROM managed_run_secrets") && len(args) >= 2:
		delete(f.rows, runMapKey(args[0].(string), args[1].(string)))
	}
	_ = now
	return pgconn.NewCommandTag("OK"), nil
}

func (f *fakeSecretPG) QueryRow(_ context.Context, _ string, args ...any) pgx.Row {
	f.mu.Lock()
	row, ok := f.rows[runMapKey(args[0].(string), args[1].(string))]
	f.mu.Unlock()
	if !ok {
		return mockRow{scan: func(...any) error { return pgx.ErrNoRows }}
	}
	return mockRow{scan: func(dest ...any) error {
		*(dest[0].(*string)) = row.version
		*(dest[1].(*string)) = row.ciphertext
		return nil
	}}
}

func sampleRunSpecWithSecrets() RunSpec {
	return RunSpec{
		WorkspaceID: "ws-sec",
		RunID:       "run-sec-1",
		Domain:      DomainTask,
		ClusterID:   "c1",
		Git: &GitSpec{
			RepositoryURL: "https://git.example/org/repo.git",
			AuthHeader:    "Bearer glpat-secret",
		},
		Nodes: []NodeSpec{{
			ID: "n1",
			Env: map[string]string{
				"PRIVATE_TOKEN": "env-secret-1",
			},
			Model: ModelSpec{
				ModelID: "claude-sonnet",
				APIKey:  "sk-model-secret",
			},
			Materialize: &NodeMaterializationSpec{
				Packages: []SkillPackageSpec{{
					Kind: "cli", Name: "tool-a", Digest: "sha256:abc", DownloadURL: "https://cap.internal/a.zip", DownloadToken: "Bearer dl-tok",
				}},
				MCPServers: []MCPServerSpec{{
					Name: "mcp-1", Type: "http", URL: "https://mcp.internal", Headers: map[string]string{"Authorization": "Bearer mcp-hdr-secret"},
				}},
				LarkCLI: []agentbotv1.LarkCLIConnection{{
					ID: "lc-1", URL: "https://lark.internal", Token: "lark-tok-secret", GrantedScopes: []string{"docx:read"},
				}},
				GitCredentials: []agentbotv1.GitCredential{{
					ScopeURL: "https://ghe.corp.internal", Username: "x-access-token", Token: "ghe-tok-secret", Identity: "ghe-1", Provider: "github",
				}},
			},
		}},
	}
}

func TestPostgresSecretStoreAEADRoundTripAndTamper(t *testing.T) {
	t.Parallel()

	if _, err := NewPostgresSecretStore(nil, nil); err == nil {
		t.Fatal("expected error when AEAD cipher is nil")
	}

	cipherImpl := newTestSecretCipher(t)
	db := &fakeSecretPG{rows: make(map[string]storedSecretRow)}
	store, err := NewPostgresSecretStore(nil, cipherImpl)
	if err != nil {
		t.Fatalf("NewPostgresSecretStore: %v", err)
	}
	store.query = db

	// Empty secret spec does not write a row.
	noSecret := RunSpec{WorkspaceID: "ws-sec", RunID: "run-empty", Domain: DomainTask, ClusterID: "c1", Nodes: []NodeSpec{{ID: "n1"}}}
	if err := store.SaveRunSecrets(t.Context(), noSecret); err != nil {
		t.Fatalf("SaveRunSecrets(no-secret): %v", err)
	}
	if len(db.rows) != 0 {
		t.Fatalf("expected 0 persisted rows for empty secret spec, got %d", len(db.rows))
	}

	full := sampleRunSpecWithSecrets()
	full.Nodes[0].Materialize.TaskRequirement = "private-task-requirement"
	if err := store.SaveRunSecrets(t.Context(), full); err != nil {
		t.Fatalf("SaveRunSecrets: %v", err)
	}
	row, ok := db.rows[runMapKey("ws-sec", "run-sec-1")]
	if !ok {
		t.Fatal("expected encrypted row persisted")
	}
	for _, secret := range []string{"glpat-secret", "env-secret-1", "sk-model-secret", "dl-tok", "mcp-hdr-secret", "lark-tok-secret", "ghe-tok-secret", "private-task-requirement"} {
		if strings.Contains(row.ciphertext, secret) {
			t.Fatalf("plaintext secret %q leaked into stored ciphertext", secret)
		}
	}

	// Hydrate onto redacted spec as a remote replica would after ClaimNextRun.
	hydrated := full.RedactedCopy()
	if err := store.HydrateRunSpec(t.Context(), &hydrated); err != nil {
		t.Fatalf("HydrateRunSpec: %v", err)
	}
	assertHydratedSpecSecrets(t, hydrated)
	if hydrated.Nodes[0].Materialize.TaskRequirement != "private-task-requirement" {
		t.Fatal("task requirement not restored")
	}

	// Swapping ciphertext to another workspace/run must fail AAD authentication.
	db.rows[runMapKey("ws-other", "run-sec-1")] = row
	tampered := full.RedactedCopy()
	tampered.WorkspaceID = "ws-other"
	if err := store.HydrateRunSpec(t.Context(), &tampered); err == nil {
		t.Fatal("expected AEAD tamper error across workspace AAD mismatch")
	}

	// DeleteRunSecrets and DeleteStaleSecrets clean up rows.
	if err := store.DeleteRunSecrets(t.Context(), "ws-sec", "run-sec-1"); err != nil {
		t.Fatalf("DeleteRunSecrets: %v", err)
	}
	if _, exists := db.rows[runMapKey("ws-sec", "run-sec-1")]; exists {
		t.Fatal("expected DeleteRunSecrets to remove row")
	}
	if err := store.DeleteStaleSecrets(t.Context(), time.Now().UTC().Add(time.Hour)); err != nil {
		t.Fatalf("DeleteStaleSecrets: %v", err)
	}
	if len(db.rows) != 0 {
		t.Fatalf("expected stale secrets purged, remaining=%d", len(db.rows))
	}
}

func TestOrchestratorMultiReplicaSecretHandoffAndLifecycle(t *testing.T) {
	t.Parallel()

	var cloneMu sync.Mutex
	var cloneAuthHeader string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/sandboxes":
			_, _ = w.Write([]byte(`[]`))
		case r.Method == http.MethodPost && r.URL.Path == "/sandboxes":
			_, _ = w.Write([]byte(`{"sandboxID":"sbx-replica","templateID":"tpl"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/sandboxes/sbx-replica/connect":
			_, _ = w.Write([]byte(`{"sandboxID":"sbx-replica","templateID":"tpl"}`))
		case r.URL.Path == "/process.Process/Start":
			buf := make([]byte, 4096)
			n, _ := r.Body.Read(buf)
			if n > 5 {
				var req e2bclient.StartProcessRequest
				_ = json.Unmarshal(buf[5:n], &req)
				if v := req.Process.Envs["GIT_CONFIG_VALUE_0"]; v != "" {
					cloneMu.Lock()
					cloneAuthHeader = v
					cloneMu.Unlock()
				}
			}
			w.Header().Set("Content-Type", "application/connect+json")
			w.WriteHeader(http.StatusOK)
			raw, _ := json.Marshal(map[string]any{"event": map[string]any{"end": map[string]any{"exitCode": 0, "exited": true}}})
			frame, _ := e2bclient.EncodeConnectFrame(0x00, raw)
			_, _ = w.Write(frame)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer srv.Close()

	pool, _ := e2bpool.NewPool(e2bpool.ClusterConfig{
		ClusterID: "c1", DefaultTemplate: "tpl",
		ClientConfig: e2bclient.Config{
			APIURL:        srv.URL,
			SandboxDomain: "e2b.local",
			DataScheme:    "http",
			DataProxyAddr: srv.Listener.Addr().String(),
			Capabilities:  e2bclient.Capabilities{SupportsPauseResume: true},
		},
	})
	store := NewMemoryStore()
	secrets := NewMemorySecretStore(newTestSecretCipher(t))
	blobs := transcriptstore.NewMemoryBlobSink()

	var mu sync.Mutex
	var observed []RunSpec
	var waitOnce sync.Once
	execFn := func(_ context.Context, rec RunRecord, _ *e2bclient.Client, _ e2bclient.EnvdTarget, node NodeSpec) (NodeResult, error) {
		mu.Lock()
		specCopy := rec.Spec
		specCopy.Nodes = slices.Clone([]NodeSpec{node})
		observed = append(observed, specCopy)
		mu.Unlock()
		park := false
		waitOnce.Do(func() { park = true })
		if park {
			return NodeResult{NodeID: node.ID, State: string(StateWaiting)}, nil
		}
		return NodeResult{NodeID: node.ID, State: string(StateCompleted), OutputText: "ok"}, nil
	}

	orchA, err := NewOrchestrator(Config{Pool: pool, Store: store, Secrets: secrets, Blobs: blobs, WorkerID: "pod-a", NodeExecutor: execFn})
	if err != nil {
		t.Fatalf("NewOrchestrator A: %v", err)
	}
	orchB, err := NewOrchestrator(Config{Pool: pool, Store: store, Secrets: secrets, Blobs: blobs, WorkerID: "pod-b", NodeExecutor: execFn})
	if err != nil {
		t.Fatalf("NewOrchestrator B: %v", err)
	}

	// Pod A submits run (populates orchA.specs + SecretStore), Pod B claims it (empty orchB.specs) -> parks waiting.
	full := sampleRunSpecWithSecrets()
	if _, err := orchA.SubmitRun(t.Context(), full); err != nil {
		t.Fatalf("SubmitRun: %v", err)
	}
	if claimed, err := orchB.ProcessOne(t.Context()); !claimed || err != nil {
		t.Fatalf("orchB ProcessOne #1 claimed=%v err=%v", claimed, err)
	}
	waitingRec, _ := orchB.GetRun(t.Context(), full.WorkspaceID, full.RunID)
	if waitingRec.State != StateWaiting {
		t.Fatalf("expected StateWaiting after pass #1, got %s", waitingRec.State)
	}

	// Secrets must remain intact while parked in StateWaiting, so resume on Pod B still hydrates them.
	if _, woke, err := orchB.ResumeWithInput(t.Context(), full.WorkspaceID, full.RunID, "approve"); err != nil || !woke {
		t.Fatalf("ResumeWithInput woke=%v err=%v", woke, err)
	}
	if claimed, err := orchB.ProcessOne(t.Context()); !claimed || err != nil {
		t.Fatalf("orchB ProcessOne #2 claimed=%v err=%v", claimed, err)
	}
	doneRec, _ := orchB.GetRun(t.Context(), full.WorkspaceID, full.RunID)
	if doneRec.State != StateCompleted {
		t.Fatalf("expected StateCompleted, got %s", doneRec.State)
	}

	mu.Lock()
	seen := slices.Clone(observed)
	mu.Unlock()
	cloneMu.Lock()
	gotCloneAuth := cloneAuthHeader
	cloneMu.Unlock()
	if !strings.Contains(gotCloneAuth, "Bearer glpat-secret") {
		t.Fatalf("expected hydrated git auth header during remote clone, got %q", gotCloneAuth)
	}
	if len(seen) != 2 {
		t.Fatalf("expected 2 node executions across replicas, got %d", len(seen))
	}
	for i, s := range seen {
		assertHydratedSpecSecrets(t, s)
		if len(s.Nodes) != 1 || s.Nodes[0].Env["PRIVATE_TOKEN"] != "env-secret-1" {
			t.Fatalf("pass %d missing hydrated env: %+v", i, s.Nodes)
		}
	}

	// Terminal completion must purge encrypted secrets from SecretStore.
	checkEmpty := full.RedactedCopy()
	if err := secrets.HydrateRunSpec(t.Context(), &checkEmpty); err != nil {
		t.Fatalf("HydrateRunSpec post-terminal: %v", err)
	}
	if checkEmpty.Git.AuthHeader != "" || checkEmpty.Nodes[0].Model.APIKey != "" || checkEmpty.Nodes[0].Materialize != nil {
		t.Fatalf("expected run secrets deleted after terminal completion, got %+v", checkEmpty)
	}
}

func assertHydratedSpecSecrets(t *testing.T, spec RunSpec) {
	t.Helper()
	if spec.Git == nil || spec.Git.AuthHeader != "Bearer glpat-secret" {
		t.Fatalf("git auth mismatch: %+v", spec.Git)
	}
	if len(spec.Nodes) == 0 {
		t.Fatal("missing nodes")
	}
	n := spec.Nodes[0]
	if n.Env["PRIVATE_TOKEN"] != "env-secret-1" || n.Model.APIKey != "sk-model-secret" {
		t.Fatalf("node env/model mismatch: %+v %+v", n.Env, n.Model)
	}
	if n.Materialize == nil || len(n.Materialize.Packages) != 1 || n.Materialize.Packages[0].DownloadToken != "Bearer dl-tok" {
		t.Fatalf("materialize package token mismatch: %+v", n.Materialize)
	}
	if len(n.Materialize.MCPServers) != 1 || n.Materialize.MCPServers[0].Headers["Authorization"] != "Bearer mcp-hdr-secret" {
		t.Fatalf("materialize MCP headers mismatch: %+v", n.Materialize.MCPServers)
	}
	if len(n.Materialize.LarkCLI) != 1 || n.Materialize.LarkCLI[0].Token != "lark-tok-secret" {
		t.Fatalf("materialize LarkCLI mismatch: %+v", n.Materialize.LarkCLI)
	}
	if len(n.Materialize.GitCredentials) != 1 || n.Materialize.GitCredentials[0].Token != "ghe-tok-secret" {
		t.Fatalf("materialize GitCredentials mismatch: %+v", n.Materialize.GitCredentials)
	}
}

func TestMaterialDigestDetectsMissingFieldsAndPermitsRotation(t *testing.T) {
	original := sampleRunSpecWithSecrets()
	original.Nodes[0].Materialize.TaskRequirement = "approved task"
	sum := sha256.Sum256([]byte(original.Nodes[0].Materialize.TaskRequirement))
	original.Nodes[0].TaskRequirementDigest = hex.EncodeToString(sum[:])
	original.MaterialDigest = original.materialDigest()
	if original.MaterialDigest == "" || original.validateMaterial() != nil {
		t.Fatal("complete material rejected")
	}
	rotated := original
	rotated.Git = &GitSpec{AuthHeader: "new-token"}
	rotated.Nodes = slices.Clone(original.Nodes)
	rotated.Nodes[0].Env = maps.Clone(original.Nodes[0].Env)
	rotated.Nodes[0].Env["PRIVATE_TOKEN"] = "rotated-value"
	rotated.Nodes[0].Model.APIKey = "rotated-model-key"
	rotated.Nodes[0].Materialize = fromSecretMaterialization(toSecretMaterialization(original.Nodes[0].Materialize))
	rotated.Nodes[0].Materialize.MCPServers[0].Headers["Authorization"] = "rotated-header"
	if err := rotated.validateMaterial(); err != nil {
		t.Fatalf("rotation rejected: %v", err)
	}
	delete(rotated.Nodes[0].Materialize.MCPServers[0].Headers, "Authorization")
	if err := rotated.validateMaterial(); err == nil {
		t.Fatal("missing header accepted")
	}
	rotated.Nodes[0].Materialize.MCPServers[0].Headers["Authorization"] = ""
	if err := rotated.validateMaterial(); err == nil {
		t.Fatal("empty header accepted")
	}
	rotated.MaterialDigest = ""
	if err := rotated.validateMaterial(); err != nil {
		t.Fatalf("legacy run rejected: %v", err)
	}
}
