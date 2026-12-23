package environmentconfig_test

import (
	"context"
	ec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	sandboxprofiletest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/sandboxprofiletest"
	"testing"
)

type batchVariableRepository struct {
	*sandboxprofiletest.MemoryRepository
	variableBatches, valueReads int
}

func (r *batchVariableRepository) ListEnvironmentVariablesIn(ctx context.Context, ids []string) ([]ec.SecretValue, error) {
	r.variableBatches++
	out := []ec.SecretValue{}
	for _, id := range ids {
		for _, kind := range []ec.ArtifactKind{"", ec.VariableKind} {
			rows, err := r.MemoryRepository.ListValues(ctx, id, "", kind, "")
			if err != nil {
				return nil, err
			}
			out = append(out, rows...)
		}
	}
	return out, nil
}
func (r *batchVariableRepository) ListPlatformValuesIn(ctx context.Context, ids []string) ([]ec.SecretValue, error) {
	out := []ec.SecretValue{}
	for _, id := range ids {
		rows, err := r.MemoryRepository.ListValues(ctx, id, "", "", "")
		if err != nil {
			return nil, err
		}
		out = append(out, rows...)
	}
	return out, nil
}
func (r *batchVariableRepository) ListValues(ctx context.Context, e, u string, k ec.ArtifactKind, a string) ([]ec.SecretValue, error) {
	r.valueReads++
	return r.MemoryRepository.ListValues(ctx, e, u, k, a)
}
func TestEnvironmentDetailsBatchesTypedVariableProjection(t *testing.T) {
	repo := &batchVariableRepository{MemoryRepository: sandboxprofiletest.NewMemoryRepository()}
	service, _ := ec.New(repo, testCipher{}, &allowAuthorizer{})
	p := admin()
	for _, name := range []string{"One", "Two", "Three"} {
		env, err := service.SaveEnvironment(t.Context(), p, ec.SaveEnvironmentRequest{Environment: ec.Environment{Name: name, WorkspaceID: "workspace"}})
		if err != nil {
			t.Fatal(err)
		}
		saveVariable(t, service, p, env.ID, "ALIAS", literal("visible"), false, 0)
	}
	details, err := service.ListEnvironmentDetails(t.Context(), p, "workspace")
	if err != nil {
		t.Fatal(err)
	}
	if repo.variableBatches != 1 || repo.valueReads != 0 {
		t.Fatalf("details query count varies with environments: batches=%d values=%d", repo.variableBatches, repo.valueReads)
	}
	for _, detail := range details {
		if detail.EnvironmentID == "default" {
			continue
		}
		if len(detail.Variables) != 1 || detail.Variables[0].Resolution.Status != "resolved" {
			t.Fatalf("typed projection missing %+v", detail)
		}
	}
}
