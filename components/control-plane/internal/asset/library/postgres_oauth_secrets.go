package assetlibrary

import (
	"bytes"
	"context"
	"fmt"
	"strings"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/jackc/pgx/v5"
)

type storedOAuthContent struct {
	Key, AssetID string
	Content      []byte
}

// EncryptOAuthSecrets 原位迁移旧明文应用配置，不改变版本、修订、发布摘要或其他字段。
func (r *PostgresRepository) EncryptOAuthSecrets(ctx context.Context, cipher SecretCipher) error {
	for _, table := range []struct{ name, key string }{{"marketplace_asset_drafts", "asset_id"}, {"marketplace_asset_releases", "id"}} {
		if err := r.encryptOAuthTable(ctx, cipher, table.name, table.key); err != nil {
			return err
		}
	}
	return nil
}
func (r *PostgresRepository) encryptOAuthTable(ctx context.Context, cipher SecretCipher, table, key string) error {
	rows, err := r.pool.Query(ctx, fmt.Sprintf(`SELECT d.%s::text,d.asset_id::text,d.content FROM %s d JOIN marketplace_assets a ON a.id=d.asset_id WHERE a.kind='mcp'`, key, table))
	if err != nil {
		return err
	}
	records, err := pgx.CollectRows(rows, pgx.RowToStructByPos[storedOAuthContent])
	if err != nil {
		return err
	}
	for _, record := range records {
		if err := r.encryptStoredOAuth(ctx, cipher, table, key, record); err != nil {
			return err
		}
	}
	return nil
}
func (r *PostgresRepository) encryptStoredOAuth(ctx context.Context, cipher SecretCipher, table, key string, record storedOAuthContent) error {
	content, err := api.TransformOAuthSecrets(record.Content, func(name, secret string) (string, error) {
		return encryptLegacyOAuthSecret(ctx, cipher, record.AssetID, name, secret)
	})
	if err != nil {
		return err
	}
	if bytes.Equal(content, record.Content) {
		return nil
	}
	// JSON equality makes repeated startup and concurrent saves harmless.
	_, err = r.pool.Exec(ctx, fmt.Sprintf(`UPDATE %s SET content=$2 WHERE %s=$1::uuid AND content=$3::jsonb`, table, key), record.Key, content, record.Content)
	return err
}
func encryptLegacyOAuthSecret(ctx context.Context, cipher SecretCipher, assetID, name, secret string) (string, error) {
	if api.IsLegacyOAuthReference(secret) || strings.HasPrefix(secret, oauthCipherPrefix) {
		return secret, nil
	}
	return sealOAuthSecret(ctx, cipher, assetID, name, secret)
}
