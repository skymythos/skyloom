package llmgateway

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"

	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
)

func TestPostgresBuiltinEmbeddingBootstrapIsConcurrentEncryptedAndAtomic(t *testing.T) {
	databaseURL := pgtest.Isolated(t)
	pool, _, err := identity.OpenPostgres(t.Context(), databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repository := NewPostgresRepository(pool)
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	keys, err := NewAESKeyProvider("test-v1", testKey())
	if err != nil {
		t.Fatal(err)
	}
	service := NewService(repository, keys)
	config := BuiltinEmbeddingConfig{BaseURL: "http://embedding.test.svc:8080/v1", APIKey: "postgres-bootstrap-secret"}
	const workers = 8
	created := make(chan bool, workers)
	errorsSeen := make(chan error, workers)
	var group sync.WaitGroup
	for range workers {
		group.Add(1)
		go func() {
			defer group.Done()
			value, callErr := service.BootstrapBuiltinEmbedding(context.Background(), config)
			created <- value
			errorsSeen <- callErr
		}()
	}
	group.Wait()
	close(created)
	close(errorsSeen)
	createdCount := 0
	for value := range created {
		if value {
			createdCount++
		}
	}
	for callErr := range errorsSeen {
		if callErr != nil {
			t.Fatalf("concurrent BootstrapBuiltinEmbedding() error = %v", callErr)
		}
	}
	if createdCount != 1 {
		t.Fatalf("created count = %d, want 1", createdCount)
	}
	var gatewayCount, credentialCount int
	var ciphertext string
	if err = pool.QueryRow(t.Context(), "SELECT count(*) FROM llm_gateways WHERE kind='embedding'").Scan(&gatewayCount); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(t.Context(), "SELECT count(*),COALESCE(max(ciphertext),'') FROM platform_llm_credential_revisions WHERE gateway_id=$1", builtinEmbeddingGatewayID).Scan(&credentialCount, &ciphertext); err != nil {
		t.Fatal(err)
	}
	if gatewayCount != 1 || credentialCount != 1 || ciphertext == config.APIKey {
		t.Fatalf("bootstrap persistence gateway=%d credential=%d ciphertext=%q", gatewayCount, credentialCount, ciphertext)
	}
	if resolved, resolveErr := service.resolveCurrentPlatformCredential(t.Context(), builtinEmbeddingGatewayID); resolveErr != nil || resolved != config.APIKey {
		t.Fatalf("resolved bootstrap credential=%q err=%v", resolved, resolveErr)
	}

	failedURL := pgtest.Isolated(t)
	failedPool, _, err := identity.OpenPostgres(t.Context(), failedURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(failedPool.Close)
	failedRepository := NewPostgresRepository(failedPool)
	if err = failedRepository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err = failedPool.Exec(t.Context(), `CREATE FUNCTION reject_builtin_embedding_credential() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'injected credential failure'; END $$; CREATE TRIGGER reject_builtin_embedding_credential BEFORE INSERT ON platform_llm_credential_revisions FOR EACH ROW EXECUTE FUNCTION reject_builtin_embedding_credential();`); err != nil {
		t.Fatal(err)
	}
	failedService := NewService(failedRepository, keys)
	if _, err = failedService.BootstrapBuiltinEmbedding(t.Context(), config); err == nil {
		t.Fatal("BootstrapBuiltinEmbedding() succeeded despite credential insert failure")
	}
	if err = failedPool.QueryRow(t.Context(), "SELECT count(*) FROM llm_gateways WHERE kind='embedding'").Scan(&gatewayCount); err != nil {
		t.Fatal(err)
	}
	if err = failedPool.QueryRow(t.Context(), "SELECT count(*) FROM platform_llm_credentials WHERE gateway_id=$1", builtinEmbeddingGatewayID).Scan(&credentialCount); err != nil {
		t.Fatal(err)
	}
	if gatewayCount != 0 || credentialCount != 0 {
		t.Fatalf("failed bootstrap committed partial state: gateways=%d credentials=%d", gatewayCount, credentialCount)
	}

	historicalURL := pgtest.Isolated(t)
	historicalPool, _, err := identity.OpenPostgres(t.Context(), historicalURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(historicalPool.Close)
	historicalRepository := NewPostgresRepository(historicalPool)
	if err = historicalRepository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err = historicalPool.Exec(t.Context(), `INSERT INTO llm_gateways(id,kind,name,base_url,protocols,models,revision,singleton) VALUES('retired-embedding','embedding','历史 Embedding','https://embedding.example/v1','[]'::jsonb,'{"legacy/model":{"providerId":"vendor","modelId":"legacy/model","embeddingDimension":768}}'::jsonb,1,false)`); err != nil {
		t.Fatal(err)
	}
	historicalService := NewService(historicalRepository, keys)
	didCreate, err := historicalService.BootstrapBuiltinEmbedding(t.Context(), config)
	if err != nil || !didCreate {
		t.Fatalf("historical embedding bootstrap = %t, %v", didCreate, err)
	}
	if err = historicalPool.QueryRow(t.Context(), "SELECT count(*) FROM platform_llm_credentials WHERE gateway_id=$1", builtinEmbeddingGatewayID).Scan(&credentialCount); err != nil {
		t.Fatal(err)
	}
	if credentialCount != 1 {
		t.Fatalf("historical embedding bootstrap created credential=%d", credentialCount)
	}
}

func TestPostgresIdentityCatalogAndCredentialRoundTrip(t *testing.T) {
	databaseURL := pgtest.Isolated(t)
	pool, identityRepository, err := identity.OpenPostgres(t.Context(), databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	gatewayRepository := NewPostgresRepository(pool)
	if err = gatewayRepository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	identityService := identity.NewService(identityRepository)
	user, err := identityService.Bootstrap(t.Context(), identity.BootstrapInput{Email: "admin@example.com", DisplayName: "Admin", Password: "correct horse battery staple", OrganizationName: "Acme", OrganizationSlug: "acme"})
	if err != nil {
		t.Fatal(err)
	}
	login, err := identityService.Login(t.Context(), user.Email, "correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	principal, ok := identityService.Authenticate(t.Context(), login.Token)
	if !ok {
		t.Fatal("database session did not authenticate")
	}
	ctx := identity.WithPrincipal(t.Context(), principal)
	keyProvider, _ := NewAESKeyProvider("test-v1", testKey())
	service := NewService(gatewayRepository, keyProvider)
	gateway := testGateway()
	model := gateway.Models["coding"]
	model.Protocol = runnerv1.ModelProtocolOpenAIResponses
	model.SupportedProtocols = []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses, runnerv1.ModelProtocolAnthropicMessages, runnerv1.ModelProtocolOpenAIChatCompletions}
	gateway.Models["coding"] = model
	if _, err = service.Save(ctx, SaveRequest{Gateway: gateway}); err != nil {
		t.Fatal(err)
	}
	second, err := normalizeGateway(testGateway())
	if err != nil {
		t.Fatal(err)
	}
	second.ID, second.Name = "second-gateway", "Second gateway"
	if _, err = gatewayRepository.SaveGateway(ctx, second, 0); err != nil {
		t.Fatalf("second PostgreSQL Gateway save = %v", err)
	}
	embedding, err := service.SaveEmbedding(ctx, SaveRequest{Gateway: Gateway{ID: "platform-embedding", Name: "Embedding Gateway", BaseURL: "https://embedding.invalid/v1", Models: map[string]Model{"legacy-alias": {ProviderID: "openai", ModelID: "BAAI/bge-m3", EmbeddingDimension: 1024}}}})
	if err != nil || embedding.Kind != GatewayKindEmbedding || embedding.Models["BAAI/bge-m3"].EmbeddingDimension != 1024 {
		t.Fatalf("SaveEmbedding() = %#v, %v", embedding, err)
	}
	if _, err = pool.Exec(t.Context(), `CREATE SCHEMA IF NOT EXISTS knowledge_control; CREATE TABLE IF NOT EXISTS knowledge_control.platform_models(gateway_id text NOT NULL, gateway_model text NOT NULL, type text NOT NULL); TRUNCATE knowledge_control.platform_models; INSERT INTO knowledge_control.platform_models(gateway_id,gateway_model,type) VALUES('platform-embedding','legacy-alias','embedding'); UPDATE llm_gateways SET models=jsonb_build_object('legacy-alias',models->'BAAI/bge-m3') WHERE id='platform-embedding'`); err != nil {
		t.Fatal(err)
	}
	if err = gatewayRepository.Migrate(t.Context()); err != nil {
		t.Fatalf("replay migrations with both gateway kinds: %v", err)
	}
	var canonicalModel, legacyModel bool
	var platformModel string
	if err = pool.QueryRow(t.Context(), `SELECT models ? 'BAAI/bge-m3', models ? 'legacy-alias' FROM llm_gateways WHERE id='platform-embedding'`).Scan(&canonicalModel, &legacyModel); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(t.Context(), `SELECT gateway_model FROM knowledge_control.platform_models WHERE gateway_id='platform-embedding'`).Scan(&platformModel); err != nil {
		t.Fatal(err)
	}
	if !canonicalModel || legacyModel || platformModel != "BAAI/bge-m3" {
		t.Fatalf("embedding migration canonical=%v legacy=%v platformModel=%q", canonicalModel, legacyModel, platformModel)
	}
	if _, err = pool.Exec(t.Context(), `DROP SCHEMA knowledge_control CASCADE`); err != nil {
		t.Fatal(err)
	}
	if _, err = service.SetEmbeddingPlatform(ctx, SetPlatformCredentialRequest{GatewayID: embedding.ID, APIKey: "embedding-platform-secret"}); err != nil {
		t.Fatal(err)
	}
	credential, err := service.SetCurrent(ctx, SetCredentialRequest{GatewayID: "openai-prod", APIKey: "postgres-secret"})
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := service.ResolveForUser(ctx, user.ID, ModelRef{GatewayID: "openai-prod", Model: "coding"})
	if err != nil || resolved.Secret != "postgres-secret" || resolved.CredentialRevision != credential.Revision {
		t.Fatalf("resolved=%#v err=%v", resolved, err)
	}
	if _, err = service.SetCurrent(ctx, SetCredentialRequest{GatewayID: "openai-prod", APIKey: "rotated-personal-secret", ExpectedRevision: credential.Revision}); err != nil {
		t.Fatal(err)
	}
	if frozen, resolveErr := service.ResolveUserCredential(ctx, user.ID, "openai-prod", credential.Revision); resolveErr != nil || frozen != "postgres-secret" {
		t.Fatalf("frozen personal credential: %v", resolveErr)
	}
	if _, err = service.DeleteCurrent(ctx, DeleteCredentialRequest{GatewayID: "openai-prod", ExpectedRevision: credential.Revision + 1}); err != nil {
		t.Fatal(err)
	}
	if _, err = service.ResolveUserCredential(ctx, user.ID, "openai-prod", credential.Revision); !errors.Is(err, ErrSecretUnavailable) {
		t.Fatalf("revoked personal credential: %v", err)
	}
	platformCredential, err := service.SetPlatform(ctx, SetPlatformCredentialRequest{GatewayID: "openai-prod", APIKey: "platform-postgres-secret"})
	if err != nil {
		t.Fatal(err)
	}
	platformResolved, err := service.ResolvePlatformModel(t.Context(), ModelRef{GatewayID: "openai-prod", Model: "coding"}, platformCredential.Revision)
	if err != nil || platformResolved.Secret != "platform-postgres-secret" || platformResolved.CredentialRevision != platformCredential.Revision {
		t.Fatalf("platform resolved=%#v err=%v", platformResolved, err)
	}
	selectedProtocol, compatible := SelectAgentProtocol(platformResolved.SupportedProtocols)
	if !reflect.DeepEqual(platformResolved.SupportedProtocols, model.SupportedProtocols) || !compatible || selectedProtocol != runnerv1.ModelProtocolAnthropicMessages {
		t.Fatal("PostgreSQL model capabilities did not round trip into protocol selection")
	}
	if len(principal.WorkspaceIDs) == 0 {
		t.Fatal("bootstrap principal has no Workspace")
	}
	workspaceCredential, err := service.SetWorkspace(ctx, SetWorkspaceCredentialRequest{WorkspaceID: principal.WorkspaceIDs[0], GatewayID: "openai-prod", APIKey: "workspace-postgres-secret"})
	if err != nil || workspaceCredential.Source != CredentialSourceWorkspace {
		t.Fatalf("workspace credential=%#v err=%v", workspaceCredential, err)
	}
	workspaceResolved, err := service.ResolveWorkspaceModel(t.Context(), principal.WorkspaceIDs[0], ModelRef{GatewayID: "openai-prod", Model: "coding"})
	if err != nil || workspaceResolved.Secret != "platform-postgres-secret" || workspaceResolved.CredentialSource != CredentialSourcePlatform {
		t.Fatalf("workspace resolved=%#v err=%v", workspaceResolved, err)
	}
	if _, err = service.DeleteWorkspace(ctx, DeleteWorkspaceCredentialRequest{WorkspaceID: principal.WorkspaceIDs[0], GatewayID: "openai-prod", ExpectedRevision: workspaceCredential.Revision}); err != nil {
		t.Fatal(err)
	}
	inherited, err := service.ResolveWorkspaceModel(t.Context(), principal.WorkspaceIDs[0], ModelRef{GatewayID: "openai-prod", Model: "coding"})
	if err != nil || inherited.Secret != "platform-postgres-secret" || inherited.CredentialSource != CredentialSourcePlatform {
		t.Fatalf("workspace inherited=%#v err=%v", inherited, err)
	}
	selection, err := service.SelectPlatformAgentModel(ctx, SelectPlatformAgentModelRequest{GatewayID: "openai-prod", Model: "coding"})
	if err != nil || selection.Revision != 1 || selection.UpdatedBy != user.ID {
		t.Fatalf("platform Agent selection=%#v err=%v", selection, err)
	}
	agentModel, err := service.ResolvePlatformAgentModel(t.Context())
	if err != nil || agentModel.ModelID != "gpt-5-codex" || agentModel.Secret != "platform-postgres-secret" {
		t.Fatalf("platform Agent resolved=%#v err=%v", agentModel, err)
	}
}
