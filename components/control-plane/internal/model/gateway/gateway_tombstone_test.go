package llmgateway

import (
	"errors"
	"testing"
	"time"
)

func assertGatewayCredentialHistoryRetained(t *testing.T, registry *Registry, gatewayID, workspaceID string) {
	t.Helper()
	switch repository := registry.repository.(type) {
	case *FileRepository:
		historical := repository.workspaceCredentials[workspaceCredentialKey(workspaceID, gatewayID)][0]
		if !historical.Configured || historical.Ciphertext != "historical-ciphertext" {
			t.Fatal("workspace history lost")
		}
		if !repository.platformCredentials[gatewayID][0].Configured {
			t.Fatal("platform history lost")
		}
	case *PostgresRepository:
		var retained bool
		if err := repository.pool.QueryRow(t.Context(), `SELECT EXISTS(SELECT 1 FROM workspace_llm_credential_revisions WHERE gateway_id=$1 AND revision=1 AND configured AND ciphertext='historical-ciphertext') AND EXISTS(SELECT 1 FROM platform_llm_credential_revisions WHERE gateway_id=$1 AND revision=1 AND configured AND ciphertext<>'')`, gatewayID).Scan(&retained); err != nil || !retained {
			t.Fatalf("credential history lost: %v", err)
		}
	}
}

func TestGatewayArchiveRevokesCredentialsAndRetainsImmutableHistory(t *testing.T) {
	for _, backend := range []string{"file", "postgres"} {
		t.Run(backend, func(t *testing.T) {
			registry := fileRegistry(t)
			workspace := frozenWorkspace
			if backend == "postgres" {
				registry = postgresRegistry(t)
				workspace = postgresWorkspaces[0]
			}
			ctx := frozenAdmin(t)
			gateway, err := registry.Save(ctx, SaveRequest{Gateway: testGateway()})
			if err != nil {
				t.Fatal(err)
			}
			if _, err = registry.SetPlatform(ctx, SetPlatformCredentialRequest{GatewayID: gateway.ID, APIKey: "archive-secret"}); err != nil {
				t.Fatal(err)
			}
			credential := encryptedWorkspaceCredential{WorkspaceID: workspace, GatewayID: gateway.ID, Revision: 1, Configured: true, Ciphertext: "historical-ciphertext", WrappedDEK: "wrapped", KeyVersion: "v1", UpdatedAt: time.Now()}
			if _, err = registry.repository.SaveWorkspaceCredential(ctx, credential, 0); err != nil {
				t.Fatal(err)
			}
			gateway.Models = map[string]Model{}
			gateway, err = registry.Save(ctx, SaveRequest{Gateway: gateway, ExpectedRevision: gateway.Revision})
			if err != nil {
				t.Fatal(err)
			}
			if err = registry.Delete(ctx, DeleteGatewayRequest{GatewayID: gateway.ID, ExpectedRevision: gateway.Revision}); err != nil {
				t.Fatal(err)
			}
			latest, err := registry.repository.GetWorkspaceCredential(ctx, workspace, gateway.ID, 0)
			if err != nil || latest.Configured || latest.Revision != 2 {
				t.Fatalf("workspace key not revoked: %+v, %v", latest, err)
			}
			assertGatewayCredentialHistoryRetained(t, registry, gateway.ID, workspace)
			platform, err := registry.repository.GetPlatformCredential(ctx, gateway.ID, 0)
			if err != nil || platform.Configured || platform.Revision != 2 {
				t.Fatalf("platform key not revoked: %+v, %v", platform, err)
			}
			values, err := registry.repository.ListGateways(ctx)
			if err != nil || len(values) != 0 {
				t.Fatalf("archived gateway in catalog: %+v, %v", values, err)
			}
			if _, err = registry.ResolvePlatformModel(ctx, ModelRef{GatewayID: gateway.ID, Model: "coding"}, 1); !errors.Is(err, ErrNotFound) {
				t.Fatalf("historical key bypassed tombstone: %v", err)
			}
			credential.Revision = 3
			if _, err = registry.repository.SaveWorkspaceCredential(ctx, credential, 2); err == nil {
				t.Fatal("archived workspace key reactivated")
			}
		})
	}
}
