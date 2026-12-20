package knowledge

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

type PostgresRepository struct{ pool *pgxpool.Pool }

func NewPostgresRepository(pool *pgxpool.Pool) (*PostgresRepository, error) {
	if pool == nil {
		return nil, ErrInvalid
	}
	return &PostgresRepository{pool: pool}, nil
}

func (r *PostgresRepository) Migrate(ctx context.Context) error {
	entries, err := fs.ReadDir(migrationFiles, "migrations")
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		body, readErr := migrationFiles.ReadFile("migrations/" + entry.Name())
		if readErr != nil {
			return readErr
		}
		if _, err = r.pool.Exec(ctx, string(body)); err != nil {
			return fmt.Errorf("migrate knowledge control %s: %w", entry.Name(), err)
		}
	}
	return nil
}

func (r *PostgresRepository) SaveOrganizationRuntime(ctx context.Context, value OrganizationRuntimeBinding, credential RuntimeCredential, expected uint64) (OrganizationRuntimeBinding, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return OrganizationRuntimeBinding{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	value.Revision = expected + 1
	if expected == 0 {
		_, err = tx.Exec(ctx, `INSERT INTO knowledge_control.organization_runtimes(organization_id,base_url,revision,updated_by,updated_at) VALUES($1,$2,$3,$4,$5)`, value.OrganizationID, value.BaseURL, value.Revision, value.UpdatedBy, value.UpdatedAt)
	} else {
		var revision uint64
		err = tx.QueryRow(ctx, `UPDATE knowledge_control.organization_runtimes SET base_url=$2,revision=revision+1,updated_by=$3,updated_at=$4 WHERE organization_id=$1 AND revision=$5 RETURNING revision`, value.OrganizationID, value.BaseURL, value.UpdatedBy, value.UpdatedAt, expected).Scan(&revision)
		value.Revision = revision
	}
	if err != nil {
		return OrganizationRuntimeBinding{}, mapPostgresError(err, ErrRevisionConflict)
	}
	_, err = tx.Exec(ctx, `INSERT INTO knowledge_control.organization_runtime_credentials(organization_id,ciphertext,key_version) VALUES($1,$2,$3) ON CONFLICT(organization_id) DO UPDATE SET ciphertext=EXCLUDED.ciphertext,key_version=EXCLUDED.key_version`, value.OrganizationID, credential.APIKey.Ciphertext, credential.APIKey.KeyVersion)
	if err != nil {
		return OrganizationRuntimeBinding{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return OrganizationRuntimeBinding{}, err
	}
	return value, nil
}

func (r *PostgresRepository) GetOrganizationRuntime(ctx context.Context, organizationID string) (OrganizationRuntimeBinding, RuntimeCredential, error) {
	var binding OrganizationRuntimeBinding
	var credential RuntimeCredential
	err := r.pool.QueryRow(ctx, `SELECT r.organization_id,r.base_url,r.revision,r.updated_by,r.updated_at,c.ciphertext,c.key_version FROM knowledge_control.organization_runtimes r JOIN knowledge_control.organization_runtime_credentials c USING(organization_id) WHERE r.organization_id=$1`, organizationID).Scan(&binding.OrganizationID, &binding.BaseURL, &binding.Revision, &binding.UpdatedBy, &binding.UpdatedAt, &credential.APIKey.Ciphertext, &credential.APIKey.KeyVersion)
	if err != nil {
		return OrganizationRuntimeBinding{}, RuntimeCredential{}, mapPostgresError(err, ErrNotFound)
	}
	return binding, credential, nil
}

func (r *PostgresRepository) ListOrganizationRuntimes(ctx context.Context) ([]OrganizationRuntimeBinding, error) {
	rows, err := r.pool.Query(ctx, `SELECT organization_id,base_url,revision,updated_by,updated_at FROM knowledge_control.organization_runtimes ORDER BY organization_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []OrganizationRuntimeBinding{}
	for rows.Next() {
		var value OrganizationRuntimeBinding
		if err = rows.Scan(&value.OrganizationID, &value.BaseURL, &value.Revision, &value.UpdatedBy, &value.UpdatedAt); err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

func scanPlatformModel(row rowScanner) (PlatformModel, error) {
	var value PlatformModel
	var parameters []byte
	if err := row.Scan(&value.ID, &value.GatewayID, &value.GatewayModel, &value.DisplayName, &value.Type, &value.Description, &value.Default, &parameters, &value.Revision, &value.UpdatedBy, &value.UpdatedAt); errors.Is(err, pgx.ErrNoRows) {
		return PlatformModel{}, ErrNotFound
	} else if err != nil {
		return PlatformModel{}, err
	}
	if err := json.Unmarshal(parameters, &value.Parameters); err != nil {
		return PlatformModel{}, err
	}
	return value, nil
}

const platformModelColumns = `id::text,gateway_id,gateway_model,display_name,type,description,is_default,parameters,revision,updated_by::text,updated_at`

func (r *PostgresRepository) SavePlatformModel(ctx context.Context, value PlatformModel, expected uint64) (PlatformModel, error) {
	parameters, err := json.Marshal(value.Parameters)
	if err != nil {
		return PlatformModel{}, err
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return PlatformModel{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if value.Default {
		if _, err = tx.Exec(ctx, `UPDATE knowledge_control.platform_models SET is_default=false,revision=revision+1,updated_at=$3,updated_by=$4 WHERE type=$1 AND is_default=true AND id::text<>$2`, value.Type, value.ID, value.UpdatedAt, value.UpdatedBy); err != nil {
			return PlatformModel{}, err
		}
	}
	var row pgx.Row
	if expected == 0 {
		row = tx.QueryRow(ctx, `INSERT INTO knowledge_control.platform_models(id,gateway_id,gateway_model,display_name,type,description,is_default,parameters,revision,updated_by,updated_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,1,$9,$10) ON CONFLICT DO NOTHING RETURNING `+platformModelColumns, value.ID, value.GatewayID, value.GatewayModel, value.DisplayName, value.Type, value.Description, value.Default, parameters, value.UpdatedBy, value.UpdatedAt)
	} else {
		row = tx.QueryRow(ctx, `UPDATE knowledge_control.platform_models SET gateway_id=$2,gateway_model=$3,display_name=$4,type=$5,description=$6,is_default=$7,parameters=$8,revision=revision+1,updated_by=$9,updated_at=$10 WHERE id=$1 AND revision=$11 RETURNING `+platformModelColumns, value.ID, value.GatewayID, value.GatewayModel, value.DisplayName, value.Type, value.Description, value.Default, parameters, value.UpdatedBy, value.UpdatedAt, expected)
	}
	saved, err := scanPlatformModel(row)
	if errors.Is(err, ErrNotFound) {
		return PlatformModel{}, ErrRevisionConflict
	}
	if err = mapPostgresError(err, ErrConflict); err != nil {
		return PlatformModel{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return PlatformModel{}, err
	}
	return saved, nil
}
func (r *PostgresRepository) GetPlatformModel(ctx context.Context, id string) (PlatformModel, error) {
	return scanPlatformModel(r.pool.QueryRow(ctx, `SELECT `+platformModelColumns+` FROM knowledge_control.platform_models WHERE id=$1`, id))
}
func (r *PostgresRepository) ListPlatformModels(ctx context.Context) ([]PlatformModel, error) {
	rows, err := r.pool.Query(ctx, `SELECT `+platformModelColumns+` FROM knowledge_control.platform_models ORDER BY type,display_name,id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []PlatformModel{}
	for rows.Next() {
		value, scanErr := scanPlatformModel(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

const knowledgeBaseColumns = `id,organization_id,owner_workspace_id,owner_subject_id,scope,project_id,name,description,draft_backend_kb_id,latest_release_id,status,revision,created_by,created_at,updated_at,embedding_binding,updated_by`

func (r *PostgresRepository) CreateKnowledgeBase(ctx context.Context, value KnowledgeBase) error {
	embedding, err := json.Marshal(value.Embedding)
	if err != nil {
		return err
	}
	_, err = r.pool.Exec(ctx, `INSERT INTO knowledge_control.knowledge_bases(`+knowledgeBaseColumns+`) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17)`, value.ID, value.OrganizationID, value.OwnerWorkspaceID, value.OwnerSubjectID, value.Scope, value.ProjectID, value.Name, value.Description, value.DraftBackendKBID, value.LatestReleaseID, value.Status, value.Revision, value.CreatedBy, value.CreatedAt, value.UpdatedAt, embedding, value.UpdatedBy)
	return mapPostgresError(err, ErrConflict)
}

func (r *PostgresRepository) GetKnowledgeBase(ctx context.Context, id string) (KnowledgeBase, error) {
	return scanKnowledgeBase(r.pool.QueryRow(ctx, `SELECT `+knowledgeBaseColumns+` FROM knowledge_control.knowledge_bases WHERE id=$1`, id))
}

func (r *PostgresRepository) ListKnowledgeBases(ctx context.Context) ([]KnowledgeBase, error) {
	rows, err := r.pool.Query(ctx, `SELECT `+knowledgeBaseColumns+` FROM knowledge_control.knowledge_bases ORDER BY updated_at DESC,id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []KnowledgeBase{}
	for rows.Next() {
		value, scanErr := scanKnowledgeBase(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

func (r *PostgresRepository) UpdateKnowledgeBase(ctx context.Context, value KnowledgeBase, expected uint64) error {
	tag, err := r.pool.Exec(ctx, `UPDATE knowledge_control.knowledge_bases SET organization_id=$2,owner_workspace_id=$3,owner_subject_id=$4,scope=$5,project_id=$6,name=$7,description=$8,draft_backend_kb_id=$9,latest_release_id=$10,status=$11,revision=revision+1,updated_at=$12,updated_by=$14 WHERE id=$1 AND revision=$13`, value.ID, value.OrganizationID, value.OwnerWorkspaceID, value.OwnerSubjectID, value.Scope, value.ProjectID, value.Name, value.Description, value.DraftBackendKBID, value.LatestReleaseID, value.Status, value.UpdatedAt, expected, value.UpdatedBy)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrRevisionConflict
	}
	return nil
}

const folderColumns = `id,knowledge_base_id,path,revision,created_by,created_at,updated_by,updated_at,archived_at`

func scanFolder(row rowScanner) (Folder, error) {
	var value Folder
	if err := row.Scan(&value.ID, &value.KnowledgeBaseID, &value.Path, &value.Revision, &value.CreatedBy, &value.CreatedAt, &value.UpdatedBy, &value.UpdatedAt, &value.ArchivedAt); err != nil {
		return Folder{}, mapPostgresError(err, ErrNotFound)
	}
	return value, nil
}

func (r *PostgresRepository) CreateFolderHierarchy(ctx context.Context, values []Folder) error {
	if len(values) == 0 {
		return ErrInvalid
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	batch := &pgx.Batch{}
	for _, value := range values {
		batch.Queue(`INSERT INTO knowledge_control.folders(`+folderColumns+`) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9) ON CONFLICT (knowledge_base_id,path) WHERE archived_at IS NULL DO NOTHING`, value.ID, value.KnowledgeBaseID, value.Path, value.Revision, value.CreatedBy, value.CreatedAt, value.UpdatedBy, value.UpdatedAt, value.ArchivedAt)
	}
	results := tx.SendBatch(ctx, batch)
	for index := range values {
		tag, execErr := results.Exec()
		if execErr != nil {
			_ = results.Close()
			return mapPostgresError(execErr, ErrConflict)
		}
		if tag.RowsAffected() == 0 && index == len(values)-1 {
			_ = results.Close()
			return ErrConflict
		}
	}
	if closeErr := results.Close(); closeErr != nil {
		return mapPostgresError(closeErr, ErrConflict)
	}
	return tx.Commit(ctx)
}

func (r *PostgresRepository) GetFolder(ctx context.Context, id string) (Folder, error) {
	return scanFolder(r.pool.QueryRow(ctx, `SELECT `+folderColumns+` FROM knowledge_control.folders WHERE id=$1`, id))
}

func (r *PostgresRepository) ListFolders(ctx context.Context, knowledgeBaseID string) ([]Folder, error) {
	rows, err := r.pool.Query(ctx, `SELECT `+folderColumns+` FROM knowledge_control.folders WHERE knowledge_base_id=$1 AND archived_at IS NULL ORDER BY path,id`, knowledgeBaseID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []Folder{}
	for rows.Next() {
		value, scanErr := scanFolder(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

func (r *PostgresRepository) MoveFolderTree(ctx context.Context, value Folder, oldPath string, expected uint64) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var revision uint64
	if err = tx.QueryRow(ctx, `SELECT revision FROM knowledge_control.folders WHERE id=$1 AND archived_at IS NULL FOR UPDATE`, value.ID).Scan(&revision); err != nil {
		return mapPostgresError(err, ErrNotFound)
	}
	if revision != expected {
		return ErrRevisionConflict
	}
	_, err = tx.Exec(ctx, `UPDATE knowledge_control.folders SET path=$3||substring(path from length($2)+1),revision=revision+1,updated_by=$4,updated_at=$5 WHERE knowledge_base_id=$1 AND archived_at IS NULL AND (path=$2 OR path LIKE $2||'/%')`, value.KnowledgeBaseID, oldPath, value.Path, value.UpdatedBy, value.UpdatedAt)
	if err = mapPostgresError(err, ErrConflict); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE knowledge_control.documents SET path=$3||substring(path from length($2)+1),draft_revision=draft_revision+1,updated_by=$4,updated_at=$5 WHERE knowledge_base_id=$1 AND archived_at IS NULL AND path LIKE $2||'/%'`, value.KnowledgeBaseID, oldPath, value.Path, value.UpdatedBy, value.UpdatedAt)
	if err = mapPostgresError(err, ErrConflict); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (r *PostgresRepository) ArchiveFolderTree(ctx context.Context, value Folder, expected uint64) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var path string
	var revision uint64
	if err = tx.QueryRow(ctx, `SELECT path,revision FROM knowledge_control.folders WHERE id=$1 AND archived_at IS NULL FOR UPDATE`, value.ID).Scan(&path, &revision); err != nil {
		return mapPostgresError(err, ErrNotFound)
	}
	if revision != expected {
		return ErrRevisionConflict
	}
	_, err = tx.Exec(ctx, `UPDATE knowledge_control.folders SET archived_at=$3,revision=revision+1,updated_by=$4,updated_at=$5 WHERE knowledge_base_id=$1 AND archived_at IS NULL AND (path=$2 OR path LIKE $2||'/%')`, value.KnowledgeBaseID, path, value.ArchivedAt, value.UpdatedBy, value.UpdatedAt)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE knowledge_control.documents SET archived_at=$3,draft_revision=draft_revision+1,updated_by=$4,updated_at=$5 WHERE knowledge_base_id=$1 AND archived_at IS NULL AND path LIKE $2||'/%'`, value.KnowledgeBaseID, path, value.ArchivedAt, value.UpdatedBy, value.UpdatedAt)
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

const documentColumns = `id,knowledge_base_id,path,title,kind,source_kind,content_type,draft_object_key,draft_sha256,draft_revision,published_revision_id,pending_published_revision_id,created_by,created_at,updated_by,updated_at,archived_at,draft_source_bytes`

func scanDocument(row rowScanner) (Document, error) {
	var value Document
	if err := row.Scan(&value.ID, &value.KnowledgeBaseID, &value.Path, &value.Title, &value.Kind, &value.SourceKind, &value.ContentType, &value.DraftSource.ObjectKey, &value.DraftSource.SHA256, &value.DraftRevision, &value.PublishedRevisionID, &value.PendingPublishedRevisionID, &value.CreatedBy, &value.CreatedAt, &value.UpdatedBy, &value.UpdatedAt, &value.ArchivedAt, &value.SourceBytes); err != nil {
		return Document{}, mapPostgresError(err, ErrNotFound)
	}
	value.DraftSource.ContentType = value.ContentType
	return value, nil
}

func (r *PostgresRepository) CreateDocument(ctx context.Context, value Document) error {
	if value.SourceKind == "" {
		value.SourceKind = DocumentSourceUnknown
	}
	_, err := r.pool.Exec(ctx, `INSERT INTO knowledge_control.documents(`+documentColumns+`) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18)`, value.ID, value.KnowledgeBaseID, value.Path, value.Title, value.Kind, value.SourceKind, value.ContentType, value.DraftSource.ObjectKey, value.DraftSource.SHA256, value.DraftRevision, value.PublishedRevisionID, value.PendingPublishedRevisionID, value.CreatedBy, value.CreatedAt, value.UpdatedBy, value.UpdatedAt, value.ArchivedAt, value.SourceBytes)
	return mapPostgresError(err, ErrConflict)
}

func (r *PostgresRepository) GetDocument(ctx context.Context, id string) (Document, error) {
	return scanDocument(r.pool.QueryRow(ctx, `SELECT `+documentColumns+` FROM knowledge_control.documents WHERE id=$1`, id))
}

func (r *PostgresRepository) ListWorkspaceDocuments(ctx context.Context, knowledgeBaseID string) ([]Document, error) {
	rows, err := r.pool.Query(ctx, `SELECT `+documentColumns+` FROM knowledge_control.documents WHERE knowledge_base_id=$1 AND archived_at IS NULL ORDER BY path,id`, knowledgeBaseID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []Document{}
	for rows.Next() {
		value, scanErr := scanDocument(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

func (r *PostgresRepository) ListPublishedDocumentRevisions(ctx context.Context, knowledgeBaseID string) (map[string]DocumentRevision, error) {
	rows, err := r.pool.Query(ctx, `SELECT `+documentRevisionColumns+` FROM knowledge_control.document_revisions WHERE id IN (SELECT published_revision_id FROM knowledge_control.documents WHERE knowledge_base_id=$1 AND archived_at IS NULL AND published_revision_id<>'')`, knowledgeBaseID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := map[string]DocumentRevision{}
	for rows.Next() {
		value, scanErr := scanDocumentRevision(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		values[value.ID] = value
	}
	return values, rows.Err()
}

func (r *PostgresRepository) SaveDocumentDraft(ctx context.Context, value Document, expected uint64) error {
	tag, err := r.pool.Exec(ctx, `UPDATE knowledge_control.documents SET path=$2,title=$3,kind=$4,content_type=$5,draft_object_key=$6,draft_sha256=$7,draft_revision=draft_revision+1,published_revision_id=$8,pending_published_revision_id=$9,updated_by=$10,updated_at=$11,archived_at=$12,draft_source_bytes=$14 WHERE id=$1 AND draft_revision=$13 AND archived_at IS NULL`, value.ID, value.Path, value.Title, value.Kind, value.ContentType, value.DraftSource.ObjectKey, value.DraftSource.SHA256, value.PublishedRevisionID, value.PendingPublishedRevisionID, value.UpdatedBy, value.UpdatedAt, value.ArchivedAt, expected, value.SourceBytes)
	if err = mapPostgresError(err, ErrConflict); err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrRevisionConflict
	}
	return nil
}

// SaveDocumentVersion 将正文指针和不可变版本放在同一事务中，避免 CAS 冲突产生半次保存。
func (r *PostgresRepository) SaveDocumentVersion(ctx context.Context, value Document, revision *DocumentRevision, expected uint64, create bool) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if create {
		if expected != 0 {
			return ErrRevisionConflict
		}
		_, err = tx.Exec(ctx, `INSERT INTO knowledge_control.documents(`+documentColumns+`) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,1,'',$10,$11,$12,$13,$14,$15,$16)`, value.ID, value.KnowledgeBaseID, value.Path, value.Title, value.Kind, value.SourceKind, value.ContentType, value.DraftSource.ObjectKey, value.DraftSource.SHA256, revision.ID, value.CreatedBy, value.CreatedAt, value.UpdatedBy, value.UpdatedAt, value.ArchivedAt, value.SourceBytes)
	} else {
		var tag pgconn.CommandTag
		tag, err = tx.Exec(ctx, `UPDATE knowledge_control.documents SET path=$2,title=$3,kind=$4,content_type=$5,draft_object_key=$6,draft_sha256=$7,draft_revision=draft_revision+1,pending_published_revision_id=$8,updated_by=$9,updated_at=$10,draft_source_bytes=$12 WHERE id=$1 AND draft_revision=$11 AND pending_published_revision_id='' AND archived_at IS NULL`, value.ID, value.Path, value.Title, value.Kind, value.ContentType, value.DraftSource.ObjectKey, value.DraftSource.SHA256, revision.ID, value.UpdatedBy, value.UpdatedAt, expected, value.SourceBytes)
		if err == nil && tag.RowsAffected() == 0 {
			return ErrRevisionConflict
		}
	}
	if err = mapPostgresError(err, ErrConflict); err != nil {
		return err
	}
	if err = tx.QueryRow(ctx, `SELECT COALESCE(MAX(revision_number),0)+1 FROM knowledge_control.document_revisions WHERE document_id=$1`, value.ID).Scan(&revision.RevisionNumber); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO knowledge_control.document_revisions(`+documentRevisionColumns+`) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)`, revision.ID, revision.DocumentID, revision.RevisionNumber, revision.Path, revision.Title, revision.Kind, revision.ContentType, revision.Source.ObjectKey, revision.Source.SHA256, revision.BackendBuildID, revision.Status, revision.Failure, revision.PublishedBy, revision.CreatedAt, revision.ReadyAt)
	if err = mapPostgresError(err, ErrConflict); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (r *PostgresRepository) ArchiveDocument(ctx context.Context, value Document, expected uint64) error {
	return r.SaveDocumentDraft(ctx, value, expected)
}

const documentRevisionColumns = `id,document_id,revision_number,path,title,kind,content_type,source_object_key,source_sha256,backend_build_id,status,failure,published_by,created_at,ready_at`

func scanDocumentRevision(row rowScanner) (DocumentRevision, error) {
	var value DocumentRevision
	if err := row.Scan(&value.ID, &value.DocumentID, &value.RevisionNumber, &value.Path, &value.Title, &value.Kind, &value.ContentType, &value.Source.ObjectKey, &value.Source.SHA256, &value.BackendBuildID, &value.Status, &value.Failure, &value.PublishedBy, &value.CreatedAt, &value.ReadyAt); err != nil {
		return DocumentRevision{}, mapPostgresError(err, ErrNotFound)
	}
	value.Source.ContentType = value.ContentType
	return value, nil
}

func (r *PostgresRepository) CreateDocumentRevision(ctx context.Context, value DocumentRevision, expectedDraft uint64, expectedPublished string) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	tag, err := tx.Exec(ctx, `UPDATE knowledge_control.documents SET pending_published_revision_id=$2 WHERE id=$1 AND draft_revision=$3 AND published_revision_id=$4 AND pending_published_revision_id='' AND archived_at IS NULL`, value.DocumentID, value.ID, expectedDraft, expectedPublished)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrRevisionConflict
	}
	_, err = tx.Exec(ctx, `INSERT INTO knowledge_control.document_revisions(`+documentRevisionColumns+`) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)`, value.ID, value.DocumentID, value.RevisionNumber, value.Path, value.Title, value.Kind, value.ContentType, value.Source.ObjectKey, value.Source.SHA256, value.BackendBuildID, value.Status, value.Failure, value.PublishedBy, value.CreatedAt, value.ReadyAt)
	if err = mapPostgresError(err, ErrConflict); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (r *PostgresRepository) GetDocumentRevision(ctx context.Context, id string) (DocumentRevision, error) {
	return scanDocumentRevision(r.pool.QueryRow(ctx, `SELECT `+documentRevisionColumns+` FROM knowledge_control.document_revisions WHERE id=$1`, id))
}

func (r *PostgresRepository) ListDocumentRevisions(ctx context.Context, documentID string) ([]DocumentRevision, error) {
	rows, err := r.pool.Query(ctx, `SELECT `+documentRevisionColumns+` FROM knowledge_control.document_revisions WHERE document_id=$1 ORDER BY revision_number DESC,id`, documentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []DocumentRevision{}
	for rows.Next() {
		value, scanErr := scanDocumentRevision(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

// UpdateDocumentRevision 在取得版本锁之后重新读取 pending，防止等待期间旧快照覆盖 ready。
// 版本锁先于文档锁，与 PromoteDocumentRevision 的顺序一致，避免互相等待。
func (r *PostgresRepository) UpdateDocumentRevision(ctx context.Context, value DocumentRevision) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var documentID string
	if err = tx.QueryRow(ctx, `SELECT document_id FROM knowledge_control.document_revisions WHERE id=$1 FOR UPDATE`, value.ID).Scan(&documentID); err != nil {
		return mapPostgresError(err, ErrRevisionConflict)
	}
	if documentID != value.DocumentID {
		return ErrRevisionConflict
	}
	var pending string
	if err = tx.QueryRow(ctx, `SELECT pending_published_revision_id FROM knowledge_control.documents WHERE id=$1 FOR UPDATE`, documentID).Scan(&pending); err != nil {
		return mapPostgresError(err, ErrRevisionConflict)
	}
	if pending != value.ID {
		return ErrRevisionConflict
	}
	_, err = tx.Exec(ctx, `UPDATE knowledge_control.document_revisions SET backend_build_id=$2,status=$3,failure=$4,ready_at=$5 WHERE id=$1`, value.ID, value.BackendBuildID, value.Status, value.Failure, value.ReadyAt)
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (r *PostgresRepository) ResumeDocumentRevision(ctx context.Context, value DocumentRevision, expectedPublished string) error {
	tag, err := r.pool.Exec(ctx, `UPDATE knowledge_control.documents SET pending_published_revision_id=$2 WHERE id=$1 AND published_revision_id=$3 AND pending_published_revision_id='' AND archived_at IS NULL`, value.DocumentID, value.ID, expectedPublished)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrRevisionConflict
	}
	return nil
}

func (r *PostgresRepository) PromoteDocumentRevision(ctx context.Context, value DocumentRevision, expectedPending string) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err = tx.Exec(ctx, `UPDATE knowledge_control.document_revisions SET backend_build_id=$2,status=$3,failure=$4,ready_at=$5 WHERE id=$1`, value.ID, value.BackendBuildID, value.Status, value.Failure, value.ReadyAt); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `UPDATE knowledge_control.documents SET published_revision_id=$2,pending_published_revision_id='' WHERE id=$1 AND pending_published_revision_id=$3`, value.DocumentID, value.ID, expectedPending)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrRevisionConflict
	}
	return tx.Commit(ctx)
}

func (r *PostgresRepository) FailDocumentRevision(ctx context.Context, value DocumentRevision, expectedPending string) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err = tx.Exec(ctx, `UPDATE knowledge_control.document_revisions SET backend_build_id=$2,status=$3,failure=$4,ready_at=$5 WHERE id=$1`, value.ID, value.BackendBuildID, value.Status, value.Failure, value.ReadyAt); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `UPDATE knowledge_control.documents SET pending_published_revision_id='' WHERE id=$1 AND pending_published_revision_id=$2`, value.DocumentID, expectedPending)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrRevisionConflict
	}
	return tx.Commit(ctx)
}

const releaseColumns = `id,knowledge_base_id,backend_kb_id,backend_task_id,source_revision,digest,status,failure,published_by,created_at,ready_at,archived_at,purged_at`

func (r *PostgresRepository) CreateRelease(ctx context.Context, value Release) error {
	_, err := r.pool.Exec(ctx, `INSERT INTO knowledge_control.releases(`+releaseColumns+`) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`, value.ID, value.KnowledgeBaseID, value.BackendKBID, value.BackendTaskID, value.SourceRevision, value.ControlDigest, value.Status, value.Failure, value.PublishedBy, value.CreatedAt, value.ReadyAt, value.ArchivedAt, value.PurgedAt)
	return mapPostgresError(err, ErrConflict)
}

func (r *PostgresRepository) GetRelease(ctx context.Context, id string) (Release, error) {
	return scanRelease(r.pool.QueryRow(ctx, `SELECT `+releaseColumns+` FROM knowledge_control.releases WHERE id=$1`, id))
}

func (r *PostgresRepository) ListReleases(ctx context.Context, knowledgeBaseID string) ([]Release, error) {
	rows, err := r.pool.Query(ctx, `SELECT `+releaseColumns+` FROM knowledge_control.releases WHERE knowledge_base_id=$1 ORDER BY created_at DESC,id`, knowledgeBaseID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []Release{}
	for rows.Next() {
		value, scanErr := scanRelease(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

func (r *PostgresRepository) UpdateRelease(ctx context.Context, value Release) error {
	tag, err := r.pool.Exec(ctx, `UPDATE knowledge_control.releases SET backend_kb_id=$2,backend_task_id=$3,source_revision=$4,digest=$5,status=$6,failure=$7,published_by=$8,ready_at=$9,archived_at=$10,purged_at=$11 WHERE id=$1`, value.ID, value.BackendKBID, value.BackendTaskID, value.SourceRevision, value.ControlDigest, value.Status, value.Failure, value.PublishedBy, value.ReadyAt, value.ArchivedAt, value.PurgedAt)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *PostgresRepository) PromoteRelease(ctx context.Context, release Release, base KnowledgeBase, expected uint64) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	tag, err := tx.Exec(ctx, `UPDATE knowledge_control.releases SET backend_kb_id=$2,backend_task_id=$3,source_revision=$4,digest=$5,status=$6,failure=$7,published_by=$8,ready_at=$9,archived_at=$10,purged_at=$11 WHERE id=$1`, release.ID, release.BackendKBID, release.BackendTaskID, release.SourceRevision, release.ControlDigest, release.Status, release.Failure, release.PublishedBy, release.ReadyAt, release.ArchivedAt, release.PurgedAt)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	tag, err = tx.Exec(ctx, `UPDATE knowledge_control.knowledge_bases SET organization_id=$2,owner_workspace_id=$3,owner_subject_id=$4,scope=$5,project_id=$6,name=$7,description=$8,draft_backend_kb_id=$9,latest_release_id=$10,status=$11,revision=revision+1,updated_at=$12,updated_by=$14 WHERE id=$1 AND revision=$13`, base.ID, base.OrganizationID, base.OwnerWorkspaceID, base.OwnerSubjectID, base.Scope, base.ProjectID, base.Name, base.Description, base.DraftBackendKBID, base.LatestReleaseID, base.Status, base.UpdatedAt, expected, base.UpdatedBy)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrRevisionConflict
	}
	return tx.Commit(ctx)
}

func (r *PostgresRepository) SaveGrant(ctx context.Context, value Grant) error {
	_, err := r.pool.Exec(ctx, `INSERT INTO knowledge_control.grants(id,knowledge_base_id,grantee_type,workspace_id,raw_file_download,granted_by,granted_at,revoked_by,revoked_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`, value.ID, value.KnowledgeBaseID, value.GranteeType, value.WorkspaceID, value.RawFileDownload, value.GrantedBy, value.GrantedAt, value.RevokedBy, value.RevokedAt)
	return mapPostgresError(err, ErrConflict)
}

func (r *PostgresRepository) ListGrants(ctx context.Context, knowledgeBaseID string) ([]Grant, error) {
	rows, err := r.pool.Query(ctx, `SELECT id,knowledge_base_id,grantee_type,workspace_id,raw_file_download,granted_by,granted_at,revoked_by,revoked_at FROM knowledge_control.grants WHERE knowledge_base_id=$1 ORDER BY granted_at DESC,id`, knowledgeBaseID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []Grant{}
	for rows.Next() {
		var value Grant
		if err = rows.Scan(&value.ID, &value.KnowledgeBaseID, &value.GranteeType, &value.WorkspaceID, &value.RawFileDownload, &value.GrantedBy, &value.GrantedAt, &value.RevokedBy, &value.RevokedAt); err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

func (r *PostgresRepository) RevokeGrant(ctx context.Context, id, revokedBy string, at time.Time) error {
	tag, err := r.pool.Exec(ctx, `UPDATE knowledge_control.grants SET revoked_by=$2,revoked_at=$3 WHERE id=$1 AND revoked_at IS NULL`, id, revokedBy, at)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *PostgresRepository) SaveTombstone(ctx context.Context, value Tombstone) error {
	tag, err := r.pool.Exec(ctx, `INSERT INTO knowledge_control.tombstones(knowledge_base_id,owner_workspace_id,name,purged_by,purged_at) VALUES($1,$2,$3,$4,$5) ON CONFLICT(knowledge_base_id) DO NOTHING`, value.KnowledgeBaseID, value.OwnerWorkspaceID, value.Name, value.PurgedBy, value.PurgedAt)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		var owner, name, purgedBy string
		if err = r.pool.QueryRow(ctx, `SELECT owner_workspace_id,name,purged_by FROM knowledge_control.tombstones WHERE knowledge_base_id=$1`, value.KnowledgeBaseID).Scan(&owner, &name, &purgedBy); err != nil {
			return mapPostgresError(err, ErrNotFound)
		}
		if owner != value.OwnerWorkspaceID || name != value.Name || purgedBy != value.PurgedBy {
			return ErrConflict
		}
	}
	return nil
}

func (r *PostgresRepository) SaveRecallEvidence(ctx context.Context, value RecallEvidence) error {
	authorized, err := json.Marshal(value.AuthorizedKBs)
	if err != nil {
		return err
	}
	versions, err := json.Marshal(value.IndexVersions)
	if err != nil {
		return err
	}
	hits, err := json.Marshal(value.Hits)
	if err != nil {
		return err
	}
	_, err = r.pool.Exec(ctx, `INSERT INTO knowledge_control.recall_evidence(id,task_id,subject_id,organization_id,workspace_id,query,authorized_knowledge_base_ids,index_versions,hit_references,hit_count,queried_at,query_limit,conversation_id,turn_id,execution_kind) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)`, value.ID, value.TaskID, value.SubjectID, value.OrganizationID, value.WorkspaceID, value.Query, authorized, versions, hits, value.HitCount, value.QueriedAt, value.Limit, value.ConversationID, value.TurnID, value.ExecutionKind)
	return mapPostgresError(err, ErrConflict)
}

func (r *PostgresRepository) GetExternalDocument(ctx context.Context, workspaceID, projectID, provider, externalDocumentID string) (ExternalDocumentBinding, error) {
	var value ExternalDocumentBinding
	err := r.pool.QueryRow(ctx, `SELECT workspace_id,project_id,provider,external_document_id,knowledge_base_id,backend_document_id,content_sha256,revision,updated_at FROM knowledge_control.external_documents WHERE workspace_id=$1 AND project_id=$2 AND provider=$3 AND external_document_id=$4`, workspaceID, projectID, provider, externalDocumentID).Scan(&value.WorkspaceID, &value.ProjectID, &value.Provider, &value.ExternalDocumentID, &value.KnowledgeBaseID, &value.BackendDocumentID, &value.ContentSHA256, &value.Revision, &value.UpdatedAt)
	return value, mapPostgresError(err, ErrNotFound)
}

func (r *PostgresRepository) HasExternalDocumentBinding(ctx context.Context, knowledgeBaseID, backendDocumentID string) (bool, error) {
	var exists bool
	err := r.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM knowledge_control.external_documents WHERE knowledge_base_id=$1 AND backend_document_id=$2)`, knowledgeBaseID, backendDocumentID).Scan(&exists)
	return exists, err
}

func (r *PostgresRepository) SaveExternalDocument(ctx context.Context, value ExternalDocumentBinding, expected uint64) error {
	if expected == 0 {
		_, err := r.pool.Exec(ctx, `INSERT INTO knowledge_control.external_documents(workspace_id,project_id,provider,external_document_id,knowledge_base_id,backend_document_id,content_sha256,revision,updated_at) VALUES($1,$2,$3,$4,$5,$6,$7,1,$8)`, value.WorkspaceID, value.ProjectID, value.Provider, value.ExternalDocumentID, value.KnowledgeBaseID, value.BackendDocumentID, value.ContentSHA256, value.UpdatedAt)
		return mapPostgresError(err, ErrRevisionConflict)
	}
	tag, err := r.pool.Exec(ctx, `UPDATE knowledge_control.external_documents SET knowledge_base_id=$5,backend_document_id=$6,content_sha256=$7,revision=revision+1,updated_at=$8 WHERE workspace_id=$1 AND project_id=$2 AND provider=$3 AND external_document_id=$4 AND revision=$9`, value.WorkspaceID, value.ProjectID, value.Provider, value.ExternalDocumentID, value.KnowledgeBaseID, value.BackendDocumentID, value.ContentSHA256, value.UpdatedAt, expected)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrRevisionConflict
	}
	return nil
}

type rowScanner interface{ Scan(...any) error }

func scanKnowledgeBase(row rowScanner) (KnowledgeBase, error) {
	var value KnowledgeBase
	var embedding []byte
	err := row.Scan(&value.ID, &value.OrganizationID, &value.OwnerWorkspaceID, &value.OwnerSubjectID, &value.Scope, &value.ProjectID, &value.Name, &value.Description, &value.DraftBackendKBID, &value.LatestReleaseID, &value.Status, &value.Revision, &value.CreatedBy, &value.CreatedAt, &value.UpdatedAt, &embedding, &value.UpdatedBy)
	if err != nil {
		return KnowledgeBase{}, mapPostgresError(err, ErrNotFound)
	}
	if err := json.Unmarshal(embedding, &value.Embedding); err != nil {
		return KnowledgeBase{}, err
	}
	return value, nil
}

func scanRelease(row rowScanner) (Release, error) {
	var value Release
	err := row.Scan(&value.ID, &value.KnowledgeBaseID, &value.BackendKBID, &value.BackendTaskID, &value.SourceRevision, &value.ControlDigest, &value.Status, &value.Failure, &value.PublishedBy, &value.CreatedAt, &value.ReadyAt, &value.ArchivedAt, &value.PurgedAt)
	if err != nil {
		return Release{}, mapPostgresError(err, ErrNotFound)
	}
	return value, nil
}

func mapPostgresError(err error, fallback error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return fallback
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return fallback
	}
	return err
}
