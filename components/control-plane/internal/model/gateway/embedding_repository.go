package llmgateway

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
)

// SaveEmbeddingConnection 文件替身只发布一次完整状态，持久化失败不改变内存。
func (r *FileRepository) SaveEmbeddingConnection(ctx context.Context, gateway Gateway, expected uint64, credential *encryptedPlatformCredential, credentialExpected uint64, unchanged bool) (Gateway, encryptedPlatformCredential, error) {
	if err := ctx.Err(); err != nil {
		return Gateway{}, encryptedPlatformCredential{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	latest, err := r.checkEmbeddingConnection(gateway, expected, credentialExpected)
	if err != nil {
		return Gateway{}, latest, err
	}
	nextGateways, nextCredentials := r.cloneGateways(), r.clonePlatformCredentials()
	gateway.Revision = expected
	if !unchanged {
		gateway.Revision++
	}
	nextGateways[gateway.ID] = cloneGateway(gateway)
	if credential != nil {
		latest = *credential
		nextCredentials[gateway.ID] = append(nextCredentials[gateway.ID], latest)
	}
	if err := persistFile(r.path, nextGateways, r.credentials, nextCredentials, r.workspaceCredentials, r.platformAgentModel, r.developerAgentCLIProfiles); err != nil {
		return Gateway{}, encryptedPlatformCredential{}, err
	}
	r.gateways, r.platformCredentials = nextGateways, nextCredentials
	return cloneGateway(gateway), latest, nil
}

func (r *FileRepository) checkEmbeddingConnection(gateway Gateway, expected, credentialExpected uint64) (encryptedPlatformCredential, error) {
	current := r.gateways[gateway.ID]
	if current.Revision != expected || current.Source == GatewaySourceBuiltin {
		return encryptedPlatformCredential{}, ErrRevisionConflict
	}
	for _, value := range r.gateways {
		if value.ID != gateway.ID && value.Kind == gateway.Kind && value.Source == gateway.Source {
			return encryptedPlatformCredential{}, ErrGatewayAlreadyConfigured
		}
	}
	revisions := r.platformCredentials[gateway.ID]
	var latest encryptedPlatformCredential
	if len(revisions) > 0 {
		latest = revisions[len(revisions)-1]
	}
	if latest.Revision != credentialExpected {
		return latest, ErrRevisionConflict
	}
	return latest, nil
}

// SaveEmbeddingConnection 在同一事务中执行两个 CAS，任一失败全部回滚。
func (r *PostgresRepository) SaveEmbeddingConnection(ctx context.Context, gateway Gateway, expected uint64, credential *encryptedPlatformCredential, credentialExpected uint64, unchanged bool) (Gateway, encryptedPlatformCredential, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return Gateway{}, encryptedPlatformCredential{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext($1))", "fusion:embedding-connection:"+gateway.ID); err != nil {
		return Gateway{}, encryptedPlatformCredential{}, err
	}
	repository := &PostgresRepository{query: tx}
	saved, err := saveEmbeddingGatewayInTransaction(ctx, repository, gateway, expected, unchanged)
	if err != nil {
		return Gateway{}, encryptedPlatformCredential{}, err
	}
	latest, err := saveEmbeddingCredentialInTransaction(ctx, tx, repository, gateway.ID, credential, credentialExpected)
	if err != nil {
		return Gateway{}, encryptedPlatformCredential{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Gateway{}, encryptedPlatformCredential{}, err
	}
	return saved, latest, nil
}

func (r *FileRepository) BootstrapBuiltinEmbedding(ctx context.Context, gateway Gateway, credential encryptedPlatformCredential) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	nextGateways := r.cloneGateways()
	for _, existing := range r.gateways {
		if existing.Kind != GatewayKindEmbedding {
			continue
		}
		if existing.Source == GatewaySourceBuiltin {
			return false, nil
		}
		if legacyBuiltinEmbedding(existing, gateway) {
			existing.Source = GatewaySourceBuiltin
			nextGateways[existing.ID] = existing
			if err := persistFile(r.path, nextGateways, r.credentials, r.platformCredentials, r.workspaceCredentials, r.platformAgentModel, r.developerAgentCLIProfiles); err != nil {
				return false, err
			}
			r.gateways = nextGateways
			return false, nil
		}
	}
	if _, exists := r.gateways[gateway.ID]; exists {
		return false, ErrRevisionConflict
	}
	nextCredentials := r.clonePlatformCredentials()
	gateway.Revision = 1
	nextGateways[gateway.ID] = cloneGateway(gateway)
	nextCredentials[gateway.ID] = []encryptedPlatformCredential{credential}
	if err := persistFile(r.path, nextGateways, r.credentials, nextCredentials, r.workspaceCredentials, r.platformAgentModel, r.developerAgentCLIProfiles); err != nil {
		return false, err
	}
	r.gateways, r.platformCredentials = nextGateways, nextCredentials
	return true, nil
}

// BootstrapBuiltinEmbedding 串行化部署初始化，只认领精确匹配的旧种子。
func (r *PostgresRepository) BootstrapBuiltinEmbedding(ctx context.Context, gateway Gateway, credential encryptedPlatformCredential) (bool, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext('fusion:builtin-embedding-bootstrap'))"); err != nil {
		return false, err
	}
	claimed, err := claimBuiltinEmbedding(ctx, tx, gateway)
	if err != nil {
		return false, err
	}
	if claimed {
		return false, tx.Commit(ctx)
	}
	repository := &PostgresRepository{query: tx}
	if _, err = repository.SaveGateway(ctx, gateway, 0); err != nil {
		return false, err
	}
	if _, err = savePlatformCredentialInTransaction(ctx, tx, credential, 0); err != nil {
		return false, err
	}
	if err = tx.Commit(ctx); err != nil {
		return false, err
	}
	return true, nil
}
func claimBuiltinEmbedding(ctx context.Context, tx pgx.Tx, desired Gateway) (bool, error) {
	rows, err := tx.Query(ctx, "SELECT id,kind,name,base_url,protocols,models,revision,source,enabled,catalog_type,source_gateway_id FROM llm_gateways WHERE kind='embedding' ORDER BY id")
	if err != nil {
		return false, err
	}
	var legacyID string
	for rows.Next() {
		value, scanErr := scanGateway(rows)
		if scanErr != nil {
			rows.Close()
			return false, scanErr
		}
		if value.Source == GatewaySourceBuiltin {
			rows.Close()
			return true, nil
		}
		if legacyBuiltinEmbedding(value, desired) {
			legacyID = value.ID
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return false, err
	}
	if legacyID == "" {
		return false, nil
	}
	_, err = tx.Exec(ctx, "UPDATE llm_gateways SET source='builtin',singleton=true WHERE id=$1", legacyID)
	return true, err
}

func saveEmbeddingGatewayInTransaction(ctx context.Context, repository *PostgresRepository, gateway Gateway, expected uint64, unchanged bool) (Gateway, error) {
	current, err := scanGateway(repository.query.QueryRow(ctx, "SELECT id,kind,name,base_url,protocols,models,revision,source,enabled,catalog_type,source_gateway_id FROM llm_gateways WHERE id=$1 AND singleton IS TRUE FOR UPDATE", gateway.ID))
	if err != nil && !errors.Is(err, ErrNotFound) {
		return Gateway{}, err
	}
	if current.Revision != expected || current.Source == GatewaySourceBuiltin {
		return Gateway{}, ErrRevisionConflict
	}
	if unchanged {
		return current, nil
	}
	return repository.SaveGateway(ctx, gateway, expected)
}
func saveEmbeddingCredentialInTransaction(ctx context.Context, tx pgx.Tx, repository *PostgresRepository, id string, credential *encryptedPlatformCredential, expected uint64) (encryptedPlatformCredential, error) {
	// 锁住当前凭据指针，保证复用凭据与 Gateway 更新也共享 CAS 的提交点。
	var lockedRevision uint64
	lockErr := tx.QueryRow(ctx, "SELECT revision FROM platform_llm_credentials WHERE gateway_id=$1 FOR UPDATE", id).Scan(&lockedRevision)
	if lockErr != nil && !errors.Is(lockErr, pgx.ErrNoRows) {
		return encryptedPlatformCredential{}, lockErr
	}
	latest, err := repository.GetPlatformCredential(ctx, id, 0)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return encryptedPlatformCredential{}, err
	}
	if latest.Revision != expected {
		return encryptedPlatformCredential{}, ErrRevisionConflict
	}
	if credential == nil {
		return latest, nil
	}
	return savePlatformCredentialInTransaction(ctx, tx, *credential, expected)
}

// ListBuiltinEmbeddingCandidates 返回所有历史行，仅供部署种子认领与冲突安全 ID 选择。
func (r *PostgresRepository) ListBuiltinEmbeddingCandidates(ctx context.Context) ([]Gateway, error) {
	rows, err := r.query.Query(ctx, "SELECT id,kind,name,base_url,protocols,models,revision,source,enabled,catalog_type,source_gateway_id FROM llm_gateways ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []Gateway{}
	for rows.Next() {
		value, scanErr := scanGateway(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		values = append(values, value)
	}
	return values, rows.Err()
}
