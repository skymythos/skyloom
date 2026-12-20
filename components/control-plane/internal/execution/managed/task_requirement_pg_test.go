package managed

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPostgresTaskRequirementIsEncryptedAndBound(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	db := NewPostgresStore(pool)
	if err = db.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	secrets, err := NewPostgresSecretStore(pool, newTestSecretCipher(t))
	if err != nil {
		t.Fatal(err)
	}
	input := `{"goal":"private approved proposal"}`
	sum := sha256.Sum256([]byte(input))
	spec := sampleRunSpecWithSecrets()
	spec.Nodes[0].TaskRequirementDigest = hex.EncodeToString(sum[:])
	spec.Nodes[0].Materialize.TaskRequirement = input
	orch := &Orchestrator{cfg: Config{Store: db, Secrets: secrets}}
	rec, err := orch.SubmitRun(t.Context(), spec)
	if err != nil {
		t.Fatal(err)
	}
	var specJSON, ciphertext string
	if err = pool.QueryRow(t.Context(), `SELECT spec_json::text FROM managed_runs WHERE workspace_id=$1 AND run_id=$2`, spec.WorkspaceID, spec.RunID).Scan(&specJSON); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(t.Context(), `SELECT ciphertext FROM managed_run_secrets WHERE workspace_id=$1 AND run_id=$2`, spec.WorkspaceID, spec.RunID).Scan(&ciphertext); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(specJSON, input) || strings.Contains(ciphertext, input) {
		t.Fatal("requirement persisted in plaintext")
	}
	if err = secrets.HydrateRunSpec(t.Context(), &rec.Spec); err != nil {
		t.Fatal(err)
	}
	if err = validateTaskRequirement(rec.Spec.Nodes[0]); err != nil || rec.Spec.Nodes[0].Materialize.TaskRequirement != input {
		t.Fatalf("restored requirement: %v", err)
	}
}
