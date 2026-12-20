package identity

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/001_identity.sql
var identityMigration string

//go:embed migrations/002_external_identity.sql
var externalIdentityMigration string

//go:embed migrations/003_organizations.sql
var organizationMigration string

//go:embed migrations/004_workspace_lifecycle.sql
var workspaceLifecycleMigration string

//go:embed migrations/005_account_profiles.sql
var accountProfilesMigration string

//go:embed migrations/006_single_organization_platform_roles.sql
var platformRolesMigration string

//go:embed migrations/007_organization_slug_dots.sql
var organizationSlugDotsMigration string

//go:embed migrations/008_service_users.sql
var serviceUsersMigration string

//go:embed migrations/009_deleted_users.sql
var deletedUsersMigration string

//go:embed migrations/010_personal_instructions.sql
var personalInstructionsMigration string

//go:embed migrations/011_apigo_oidc.sql
var oidcMigration string

//go:embed migrations/012_workspace_description.sql
var workspaceDescriptionMigration string

//go:embed migrations/013_account_onboarding.sql
var accountOnboardingMigration string

//go:embed migrations/014_deleted_email_reuse.sql
var deletedEmailReuseMigration string

//go:embed migrations/015_git_clone_timeout.sql
var gitCloneTimeoutMigration string

//go:embed migrations/016_chat_detail_mode.sql
var chatDetailModeMigration string

//go:embed migrations/017_default_workspace_name.sql
var defaultWorkspaceNameMigration string

//go:embed migrations/018_default_chat_detail_mode_verbose.sql
var defaultChatDetailModeVerboseMigration string

//go:embed migrations/019_identity_links_union_id.sql
var identityLinksUnionIDMigration string

var identityMigrations = []string{
	identityMigration,
	externalIdentityMigration,
	organizationMigration,
	workspaceLifecycleMigration,
	accountProfilesMigration,
	platformRolesMigration,
	organizationSlugDotsMigration,
	serviceUsersMigration,
	deletedUsersMigration,
	personalInstructionsMigration,
	oidcMigration,
	workspaceDescriptionMigration,
	accountOnboardingMigration,
	deletedEmailReuseMigration,
	gitCloneTimeoutMigration,
	chatDetailModeMigration,
	defaultWorkspaceNameMigration,
	defaultChatDetailModeVerboseMigration,
	identityLinksUnionIDMigration,
}

type pgQuerier interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

type PostgresRepository struct {
	pool  *pgxpool.Pool
	query pgQuerier
}

func OpenPostgres(ctx context.Context, databaseURL string) (*pgxpool.Pool, *PostgresRepository, error) {
	pool, err := openConfiguredPool(ctx, databaseURL)
	if err != nil {
		return nil, nil, err
	}
	if err = pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, nil, err
	}
	repo := &PostgresRepository{pool: pool, query: pool}
	if err = repo.Migrate(ctx); err != nil {
		pool.Close()
		return nil, nil, err
	}
	return pool, repo, nil
}
func NewPostgresRepository(pool *pgxpool.Pool) *PostgresRepository {
	return &PostgresRepository{pool: pool, query: pool}
}
func (r *PostgresRepository) Migrate(ctx context.Context) error {
	for _, migration := range identityMigrations {
		if _, err := r.query.Exec(ctx, migration); err != nil {
			return err
		}
	}
	return nil
}
func (r *PostgresRepository) WithTx(ctx context.Context, fn func(Repository) error) error {
	if r.pool == nil {
		return errors.New("nested identity transaction is unsupported")
	}
	// Bootstrap and lifecycle mutations may make decisions from multiple rows.
	// Serializable prevents two control-plane replicas from both observing an
	// empty installation and creating competing first administrators.
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if err != nil {
		return err
	}
	child := &PostgresRepository{query: tx}
	if err = fn(child); err != nil {
		_ = tx.Rollback(ctx)
		return err
	}
	return tx.Commit(ctx)
}
func (r *PostgresRepository) CountUsers(ctx context.Context) (int, error) {
	var n int
	err := r.query.QueryRow(ctx, "SELECT count(*) FROM users").Scan(&n)
	return n, err
}
func (r *PostgresRepository) CreateUser(ctx context.Context, u User) error {
	if u.Revision == 0 {
		u.Revision = 1
	}
	if u.Kind == "" {
		u.Kind = UserKindHuman
	}
	_, err := r.query.Exec(ctx, "INSERT INTO users(id,email,display_name,status,revision,password_hash,kind,created_at,updated_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)", u.ID, u.Email, u.DisplayName, u.Status, u.Revision, u.PasswordHash, u.Kind, u.CreatedAt, u.UpdatedAt)
	return mapPGError(err)
}
func scanUser(row pgx.Row) (User, error) {
	var u User
	err := row.Scan(&u.ID, &u.Email, &u.DisplayName, &u.Status, &u.Revision, &u.PasswordHash, &u.Kind, &u.CreatedAt, &u.UpdatedAt, &u.DeletedAt, &u.DeletedBy)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotFound
	}
	return u, err
}

const userColumns = `id,email,display_name,status,revision,password_hash,kind,created_at,updated_at,deleted_at,COALESCE(deleted_by::text,'')`

func (r *PostgresRepository) FindUserByID(ctx context.Context, id string) (User, error) {
	return scanUser(r.query.QueryRow(ctx, "SELECT "+userColumns+" FROM users WHERE id=$1", id))
}

// ResolveDisplayNames 只投影指定用户的展示名；缺失或已删除的用户不出现在结果中。
// 供已完成资源权限检查的调用方使用，不返回邮箱等账户资料。
func (r *PostgresRepository) ResolveDisplayNames(ctx context.Context, userIDs []string) (map[string]string, error) {
	names := make(map[string]string)
	if userIDs = filterUUIDStrings(userIDs); len(userIDs) == 0 {
		return names, nil
	}
	rows, err := r.query.Query(ctx, `SELECT id::text, display_name FROM users WHERE id = ANY($1::uuid[]) AND status <> 'deleted'`, userIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		names[id] = name
	}
	return names, rows.Err()
}
func (r *PostgresRepository) FindUserByEmail(ctx context.Context, email string) (User, error) {
	return scanUser(r.query.QueryRow(ctx, "SELECT "+userColumns+" FROM users WHERE lower(email)=lower($1) AND status<>'deleted'", email))
}
func (r *PostgresRepository) ListUsers(ctx context.Context) ([]User, error) {
	rows, err := r.query.Query(ctx, "SELECT "+userColumns+" FROM users ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []User{}
	for rows.Next() {
		var value User
		value, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	return values, rows.Err()
}
func (r *PostgresRepository) SaveUser(ctx context.Context, value User, expected uint64) (User, error) {
	saved, err := scanUser(r.query.QueryRow(ctx, `UPDATE users SET display_name=$2,status=$3,revision=revision+1,updated_at=$4,deleted_at=$6,deleted_by=NULLIF($7,'')::uuid,password_hash=$8 WHERE id=$1 AND revision=$5 AND status<>'deleted' RETURNING `+userColumns, value.ID, value.DisplayName, value.Status, value.UpdatedAt, expected, value.DeletedAt, value.DeletedBy, value.PasswordHash))
	if errors.Is(err, ErrNotFound) {
		if _, findErr := r.FindUserByID(ctx, value.ID); errors.Is(findErr, ErrNotFound) {
			return User{}, ErrNotFound
		}
		return User{}, ErrConflict
	}
	return saved, mapPGError(err)
}

// RevokeUserAccess 撤销可授予访问的所有 IAM 行；调用方必须在保存墓碑的同一事务中执行。
func (r *PostgresRepository) RevokeUserAccess(ctx context.Context, userID string, at time.Time) error {
	for _, query := range []string{
		`DELETE FROM workspace_memberships WHERE user_id=$1`,
		`DELETE FROM organization_memberships WHERE user_id=$1`,
		`DELETE FROM system_admins WHERE user_id=$1`,
	} {
		if _, err := r.query.Exec(ctx, query, userID); err != nil {
			return mapPGError(err)
		}
	}
	for _, query := range []string{
		`UPDATE auth_sessions SET revoked_at=$2 WHERE user_id=$1 AND revoked_at IS NULL`,
		`UPDATE identity_links SET status='inactive',deactivated_at=$2 WHERE user_id=$1 AND status='active'`,
		`UPDATE workspace_invitations SET revoked_at=$2 WHERE lower(email)=(SELECT lower(email) FROM users WHERE id=$1) AND accepted_at IS NULL AND revoked_at IS NULL`,
	} {
		if _, err := r.query.Exec(ctx, query, userID, at); err != nil {
			return mapPGError(err)
		}
	}
	return nil
}
func (r *PostgresRepository) GetAccountProfile(ctx context.Context, userID string) (AccountProfile, error) {
	var value AccountProfile
	err := r.query.QueryRow(ctx, `SELECT user_id::text,display_name,title,department,employee_id,manager,timezone,language,theme,chat_detail_mode,task_notifications,approval_notifications,git_clone_timeout_minutes,revision,updated_at FROM account_profiles WHERE user_id=$1`, userID).Scan(&value.UserID, &value.DisplayName, &value.Title, &value.Department, &value.EmployeeID, &value.Manager, &value.Timezone, &value.Language, &value.Theme, &value.ChatDetailMode, &value.TaskNotifications, &value.ApprovalNotifications, &value.GitCloneTimeoutMinutes, &value.Revision, &value.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return AccountProfile{}, ErrNotFound
	}
	return value, err
}
func (r *PostgresRepository) SaveAccountProfile(ctx context.Context, value AccountProfile, expected uint64) (AccountProfile, error) {
	value.ChatDetailMode = NormalizeChatDetailMode(value.ChatDetailMode)
	if expected == 0 {
		value.Revision = 1
		_, err := r.query.Exec(ctx, `INSERT INTO account_profiles(user_id,display_name,title,department,employee_id,manager,timezone,language,theme,chat_detail_mode,task_notifications,approval_notifications,git_clone_timeout_minutes,revision,updated_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,1,$14)`, value.UserID, value.DisplayName, value.Title, value.Department, value.EmployeeID, value.Manager, value.Timezone, value.Language, value.Theme, value.ChatDetailMode, value.TaskNotifications, value.ApprovalNotifications, value.GitCloneTimeoutMinutes, value.UpdatedAt)
		if err != nil {
			return AccountProfile{}, mapPGError(err)
		}
		return value, nil
	}
	var saved AccountProfile
	err := r.query.QueryRow(ctx, `UPDATE account_profiles SET display_name=$2,title=$3,department=$4,employee_id=$5,manager=$6,timezone=$7,language=$8,theme=$9,chat_detail_mode=$10,task_notifications=$11,approval_notifications=$12,git_clone_timeout_minutes=$13,revision=revision+1,updated_at=$14 WHERE user_id=$1 AND revision=$15 RETURNING user_id::text,display_name,title,department,employee_id,manager,timezone,language,theme,chat_detail_mode,task_notifications,approval_notifications,git_clone_timeout_minutes,revision,updated_at`, value.UserID, value.DisplayName, value.Title, value.Department, value.EmployeeID, value.Manager, value.Timezone, value.Language, value.Theme, value.ChatDetailMode, value.TaskNotifications, value.ApprovalNotifications, value.GitCloneTimeoutMinutes, value.UpdatedAt, expected).Scan(&saved.UserID, &saved.DisplayName, &saved.Title, &saved.Department, &saved.EmployeeID, &saved.Manager, &saved.Timezone, &saved.Language, &saved.Theme, &saved.ChatDetailMode, &saved.TaskNotifications, &saved.ApprovalNotifications, &saved.GitCloneTimeoutMinutes, &saved.Revision, &saved.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return AccountProfile{}, ErrConflict
	}
	return saved, mapPGError(err)
}
func (r *PostgresRepository) CreateIdentityLink(ctx context.Context, link IdentityLink) error {
	if link.OrganizationID == "" {
		link.OrganizationID = DefaultOrganizationID
	}
	if link.ExternalTenantID == "" {
		link.ExternalTenantID = link.Issuer
	}
	if link.Status == "" {
		link.Status = "active"
	}
	tag, err := r.query.Exec(ctx, `INSERT INTO identity_links(organization_id,connection_id,provider,external_tenant_id,issuer,subject,external_union_id,user_id,status,created_at,deactivated_at) SELECT $1,$2,$3,$4,$5,$6,$7,u.id,$9,$10,$11 FROM users u WHERE u.id=$8 AND u.status<>'deleted' FOR UPDATE`, link.OrganizationID, link.ConnectionID, link.Provider, link.ExternalTenantID, link.Issuer, link.Subject, strings.TrimSpace(link.ExternalUnionID), link.UserID, link.Status, link.CreatedAt, link.DeactivatedAt)
	if err == nil && tag.RowsAffected() != 1 {
		return ErrConflict
	}
	return mapPGError(err)
}
func (r *PostgresRepository) FindIdentityLink(ctx context.Context, organizationID, connectionID, provider, externalTenantID, issuer, subject string) (IdentityLink, error) {
	var link IdentityLink
	err := r.query.QueryRow(ctx, `SELECT organization_id::text,connection_id,provider,external_tenant_id,issuer,subject,external_union_id,user_id::text,status,created_at,deactivated_at FROM identity_links WHERE organization_id=$1 AND connection_id=$2 AND provider=$3 AND external_tenant_id=$4 AND issuer=$5 AND subject=$6 AND status='active'`, organizationID, connectionID, provider, externalTenantID, issuer, subject).Scan(&link.OrganizationID, &link.ConnectionID, &link.Provider, &link.ExternalTenantID, &link.Issuer, &link.Subject, &link.ExternalUnionID, &link.UserID, &link.Status, &link.CreatedAt, &link.DeactivatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotFound
	}
	return link, err
}
func (r *PostgresRepository) FindActiveUserIdentityLink(ctx context.Context, organizationID, userID string) (IdentityLink, error) {
	var link IdentityLink
	err := r.query.QueryRow(ctx, `SELECT organization_id::text,connection_id,provider,external_tenant_id,issuer,subject,external_union_id,user_id::text,status,created_at,deactivated_at FROM identity_links WHERE organization_id=$1 AND user_id=$2 AND status='active' AND deactivated_at IS NULL`, organizationID, userID).Scan(&link.OrganizationID, &link.ConnectionID, &link.Provider, &link.ExternalTenantID, &link.Issuer, &link.Subject, &link.ExternalUnionID, &link.UserID, &link.Status, &link.CreatedAt, &link.DeactivatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotFound
	}
	return link, err
}
func (r *PostgresRepository) DeactivateUserIdentityLinks(ctx context.Context, organizationID, userID string, at time.Time) (int, error) {
	tag, err := r.query.Exec(ctx, `UPDATE identity_links SET status='inactive',deactivated_at=$3 WHERE organization_id=$1 AND user_id=$2 AND status='active'`, organizationID, userID, at)
	return int(tag.RowsAffected()), mapPGError(err)
}
func (r *PostgresRepository) CountActiveIdentityLinks(ctx context.Context, organizationID, provider string) (int, error) {
	var count int
	err := r.query.QueryRow(ctx, `SELECT count(*) FROM identity_links WHERE organization_id=$1 AND provider=$2 AND status='active'`, organizationID, provider).Scan(&count)
	return count, err
}
func (r *PostgresRepository) SetSystemAdmin(ctx context.Context, id string, value bool) error {
	var err error
	if value {
		_, err = r.query.Exec(ctx, "INSERT INTO system_admins(user_id) VALUES($1) ON CONFLICT(user_id) DO NOTHING", id)
	} else {
		_, err = r.query.Exec(ctx, "DELETE FROM system_admins WHERE user_id=$1", id)
	}
	return mapPGError(err)
}
func (r *PostgresRepository) IsSystemAdmin(ctx context.Context, id string) (bool, error) {
	var v bool
	err := r.query.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM system_admins WHERE user_id=$1)", id).Scan(&v)
	return v, err
}
func (r *PostgresRepository) CreateOrganization(ctx context.Context, value Organization) error {
	_, err := r.query.Exec(ctx, `INSERT INTO organizations(id,slug,name,status,revision,created_by,created_at,updated_at,archived_at) VALUES($1,$2,$3,$4,$5,NULLIF($6,'')::uuid,$7,$8,$9)`, value.ID, value.Slug, value.Name, value.Status, value.Revision, value.CreatedBy, value.CreatedAt, value.UpdatedAt, value.ArchivedAt)
	return mapPGError(err)
}
func scanOrganization(row pgx.Row) (Organization, error) {
	var value Organization
	err := row.Scan(&value.ID, &value.Slug, &value.Name, &value.Status, &value.Revision, &value.CreatedBy, &value.CreatedAt, &value.UpdatedAt, &value.ArchivedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotFound
	}
	return value, err
}

const organizationColumns = `id::text,slug,name,status,revision,COALESCE(created_by::text,''),created_at,updated_at,archived_at`

func (r *PostgresRepository) FindOrganization(ctx context.Context, id string) (Organization, error) {
	return scanOrganization(r.query.QueryRow(ctx, `SELECT `+organizationColumns+` FROM organizations WHERE id=$1`, id))
}
func (r *PostgresRepository) FindOrganizationBySlug(ctx context.Context, slug string) (Organization, error) {
	return scanOrganization(r.query.QueryRow(ctx, `SELECT `+organizationColumns+` FROM organizations WHERE slug=$1`, slug))
}
func (r *PostgresRepository) ListOrganizations(ctx context.Context, userID string, all bool) ([]Organization, error) {
	query := `SELECT ` + organizationColumns + ` FROM organizations WHERE ($2 OR EXISTS(SELECT 1 FROM organization_memberships m WHERE m.organization_id=organizations.id AND m.user_id=NULLIF($1,'')::uuid)) ORDER BY lower(name),id`
	rows, err := r.query.Query(ctx, query, userID, all)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []Organization{}
	for rows.Next() {
		value, scanErr := scanOrganization(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		values = append(values, value)
	}
	return values, rows.Err()
}
func (r *PostgresRepository) CountOrganizationMembers(ctx context.Context, organizationID string) (int, error) {
	var count int
	err := r.query.QueryRow(ctx, `SELECT COUNT(*) FROM organization_memberships m JOIN users u ON u.id=m.user_id WHERE m.organization_id=$1 AND u.kind='human' AND u.status<>'deleted'`, organizationID).Scan(&count)
	return count, mapPGError(err)
}
func (r *PostgresRepository) SaveOrganization(ctx context.Context, value Organization, expected uint64) (Organization, error) {
	row := r.query.QueryRow(ctx, `UPDATE organizations SET slug=$2,name=$3,status=$4,revision=revision+1,updated_at=$5,archived_at=$6 WHERE id=$1 AND revision=$7 RETURNING `+organizationColumns, value.ID, value.Slug, value.Name, value.Status, value.UpdatedAt, value.ArchivedAt, expected)
	updated, err := scanOrganization(row)
	if errors.Is(err, ErrNotFound) {
		return Organization{}, ErrConflict
	}
	return updated, mapPGError(err)
}
func (r *PostgresRepository) UpsertOrganizationMembership(ctx context.Context, value OrganizationMembership) error {
	tag, err := r.query.Exec(ctx, `INSERT INTO organization_memberships(organization_id,user_id,role,created_at) SELECT $1,u.id,$3,$4 FROM users u WHERE u.id=$2 AND u.status<>'deleted' FOR UPDATE ON CONFLICT(organization_id,user_id) DO UPDATE SET role=EXCLUDED.role`, value.OrganizationID, value.UserID, value.Role, value.CreatedAt)
	if err == nil && tag.RowsAffected() != 1 {
		return ErrConflict
	}
	return mapPGError(err)
}
func (r *PostgresRepository) ListOrganizationMemberships(ctx context.Context, userID string) ([]OrganizationMembership, error) {
	rows, err := r.query.Query(ctx, `SELECT organization_id::text,user_id::text,role,created_at FROM organization_memberships WHERE user_id=$1 ORDER BY organization_id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []OrganizationMembership{}
	for rows.Next() {
		var value OrganizationMembership
		if err = rows.Scan(&value.OrganizationID, &value.UserID, &value.Role, &value.CreatedAt); err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	return values, rows.Err()
}
func (r *PostgresRepository) CreateWorkspace(ctx context.Context, w Workspace) error {
	if w.OrganizationID == "" {
		w.OrganizationID = DefaultOrganizationID
	}
	if w.Region == "" {
		w.Region = "default"
	}
	if w.Status == "" {
		w.Status = "active"
	}
	if w.Revision == 0 {
		w.Revision = 1
	}
	if w.UpdatedAt.IsZero() {
		w.UpdatedAt = w.CreatedAt
	}
	_, err := r.query.Exec(ctx, "INSERT INTO workspaces(id,organization_id,name,region,status,revision,is_public,created_at,updated_at,archived_at,description) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)", w.ID, w.OrganizationID, w.Name, w.Region, w.Status, w.Revision, w.Public, w.CreatedAt, w.UpdatedAt, w.ArchivedAt, w.Description)
	return mapPGError(err)
}
func (r *PostgresRepository) FindWorkspace(ctx context.Context, id string) (Workspace, error) {
	var w Workspace
	err := r.query.QueryRow(ctx, "SELECT id,organization_id::text,name,region,status,revision,is_public,created_at,updated_at,archived_at,description FROM workspaces WHERE id=$1", id).Scan(&w.ID, &w.OrganizationID, &w.Name, &w.Region, &w.Status, &w.Revision, &w.Public, &w.CreatedAt, &w.UpdatedAt, &w.ArchivedAt, &w.Description)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotFound
	}
	return w, err
}
func (r *PostgresRepository) ListWorkspaces(ctx context.Context, organizationID string, all bool) ([]Workspace, error) {
	rows, err := r.query.Query(ctx, "SELECT id,organization_id::text,name,region,status,revision,is_public,created_at,updated_at,archived_at,description FROM workspaces WHERE ($2 OR organization_id=NULLIF($1,'')::uuid) ORDER BY lower(name),id", organizationID, all)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []Workspace{}
	for rows.Next() {
		var value Workspace
		if err = rows.Scan(&value.ID, &value.OrganizationID, &value.Name, &value.Region, &value.Status, &value.Revision, &value.Public, &value.CreatedAt, &value.UpdatedAt, &value.ArchivedAt, &value.Description); err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	return values, rows.Err()
}
func (r *PostgresRepository) SaveWorkspace(ctx context.Context, value Workspace, expected uint64) (Workspace, error) {
	var saved Workspace
	err := r.query.QueryRow(ctx, `UPDATE workspaces SET name=$2,region=$3,status=$4,revision=revision+1,updated_at=$5,archived_at=$6,description=$8 WHERE id=$1 AND revision=$7 RETURNING id,organization_id::text,name,region,status,revision,is_public,created_at,updated_at,archived_at,description`, value.ID, value.Name, value.Region, value.Status, value.UpdatedAt, value.ArchivedAt, expected, value.Description).Scan(&saved.ID, &saved.OrganizationID, &saved.Name, &saved.Region, &saved.Status, &saved.Revision, &saved.Public, &saved.CreatedAt, &saved.UpdatedAt, &saved.ArchivedAt, &saved.Description)
	if errors.Is(err, pgx.ErrNoRows) {
		if _, findErr := r.FindWorkspace(ctx, value.ID); errors.Is(findErr, ErrNotFound) {
			return Workspace{}, ErrNotFound
		}
		return Workspace{}, ErrConflict
	}
	return saved, mapPGError(err)
}
func (r *PostgresRepository) UpsertMembership(ctx context.Context, m Membership) error {
	tag, err := r.query.Exec(ctx, "INSERT INTO workspace_memberships(user_id,workspace_id,role,created_at) SELECT u.id,$2,$3,$4 FROM users u WHERE u.id=$1 AND u.status<>'deleted' FOR UPDATE ON CONFLICT(user_id,workspace_id) DO UPDATE SET role=EXCLUDED.role", m.UserID, m.WorkspaceID, m.Role, m.CreatedAt)
	if err == nil && tag.RowsAffected() != 1 {
		return ErrConflict
	}
	return mapPGError(err)
}
func (r *PostgresRepository) ListMemberships(ctx context.Context, id string) ([]Membership, error) {
	rows, err := r.query.Query(ctx, "SELECT m.user_id,m.workspace_id,w.organization_id::text,m.role,m.created_at FROM workspace_memberships m JOIN workspaces w ON w.id=m.workspace_id WHERE m.user_id=$1 ORDER BY m.workspace_id", id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []Membership{}
	for rows.Next() {
		var m Membership
		if err = rows.Scan(&m.UserID, &m.WorkspaceID, &m.OrganizationID, &m.Role, &m.CreatedAt); err != nil {
			return nil, err
		}
		values = append(values, m)
	}
	return values, rows.Err()
}
func (r *PostgresRepository) ListWorkspaceMembers(ctx context.Context, workspaceID string) ([]WorkspaceMemberView, error) {
	rows, err := r.query.Query(ctx, `SELECT u.id,u.email,u.display_name,u.status,u.kind,m.role,m.created_at FROM workspace_memberships m JOIN users u ON u.id=m.user_id WHERE m.workspace_id=$1 AND u.kind='human' AND u.status<>'deleted' ORDER BY lower(u.email)`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []WorkspaceMemberView{}
	for rows.Next() {
		var member WorkspaceMemberView
		if err = rows.Scan(&member.UserID, &member.Email, &member.DisplayName, &member.Status, &member.Kind, &member.Role, &member.JoinedAt); err != nil {
			return nil, err
		}
		values = append(values, member)
	}
	return values, rows.Err()
}
func (r *PostgresRepository) DeleteMembership(ctx context.Context, userID, workspaceID string) error {
	tag, err := r.query.Exec(ctx, "DELETE FROM workspace_memberships WHERE user_id=$1 AND workspace_id=$2", userID, workspaceID)
	if err == nil && tag.RowsAffected() != 1 {
		return ErrNotFound
	}
	return mapPGError(err)
}
func (r *PostgresRepository) CreateInvitation(ctx context.Context, invitation WorkspaceInvitation) error {
	_, err := r.query.Exec(ctx, `INSERT INTO workspace_invitations(id,workspace_id,email,role,invited_by,token_hash,created_at,expires_at,accepted_at,revoked_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, invitation.ID, invitation.WorkspaceID, invitation.Email, invitation.Role, invitation.InvitedBy, invitation.TokenHash, invitation.CreatedAt, invitation.ExpiresAt, invitation.AcceptedAt, invitation.RevokedAt)
	return mapPGError(err)
}
func scanInvitation(row pgx.Row) (WorkspaceInvitation, error) {
	var invitation WorkspaceInvitation
	err := row.Scan(&invitation.ID, &invitation.WorkspaceID, &invitation.Email, &invitation.Role, &invitation.InvitedBy, &invitation.TokenHash, &invitation.CreatedAt, &invitation.ExpiresAt, &invitation.AcceptedAt, &invitation.RevokedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotFound
	}
	return invitation, err
}
func (r *PostgresRepository) FindInvitationByTokenHash(ctx context.Context, hash []byte) (WorkspaceInvitation, error) {
	return scanInvitation(r.query.QueryRow(ctx, `SELECT id,workspace_id,email,role,invited_by,token_hash,created_at,expires_at,accepted_at,revoked_at FROM workspace_invitations WHERE token_hash=$1`, hash))
}
func (r *PostgresRepository) ListInvitations(ctx context.Context, workspaceID string) ([]WorkspaceInvitation, error) {
	rows, err := r.query.Query(ctx, `SELECT id,workspace_id,email,role,invited_by,token_hash,created_at,expires_at,accepted_at,revoked_at FROM workspace_invitations WHERE workspace_id=$1 ORDER BY created_at DESC`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []WorkspaceInvitation{}
	for rows.Next() {
		var invitation WorkspaceInvitation
		if err = rows.Scan(&invitation.ID, &invitation.WorkspaceID, &invitation.Email, &invitation.Role, &invitation.InvitedBy, &invitation.TokenHash, &invitation.CreatedAt, &invitation.ExpiresAt, &invitation.AcceptedAt, &invitation.RevokedAt); err != nil {
			return nil, err
		}
		invitation.TokenHash = nil
		values = append(values, invitation)
	}
	return values, rows.Err()
}
func (r *PostgresRepository) AcceptInvitation(ctx context.Context, id string, at time.Time) error {
	tag, err := r.query.Exec(ctx, `UPDATE workspace_invitations SET accepted_at=$2 WHERE id=$1 AND accepted_at IS NULL AND revoked_at IS NULL AND expires_at>$2`, id, at)
	if err == nil && tag.RowsAffected() != 1 {
		return ErrConflict
	}
	return mapPGError(err)
}
func (r *PostgresRepository) RevokeInvitation(ctx context.Context, id, workspaceID string, at time.Time) error {
	tag, err := r.query.Exec(ctx, `UPDATE workspace_invitations SET revoked_at=$3 WHERE id=$1 AND workspace_id=$2 AND accepted_at IS NULL AND revoked_at IS NULL`, id, workspaceID, at)
	if err == nil && tag.RowsAffected() != 1 {
		return ErrNotFound
	}
	return mapPGError(err)
}
func (r *PostgresRepository) CreateSession(ctx context.Context, s Session) error {
	_, err := r.query.Exec(ctx, "INSERT INTO auth_sessions(id,user_id,token_hash,created_at,last_seen_at,idle_expires_at,absolute_ends_at,revoked_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8)", s.ID, s.UserID, s.TokenHash, s.CreatedAt, s.LastSeenAt, s.IdleExpires, s.AbsoluteEnds, s.RevokedAt)
	return mapPGError(err)
}
func (r *PostgresRepository) FindSessionByTokenHash(ctx context.Context, h []byte) (Session, error) {
	var s Session
	err := r.query.QueryRow(ctx, "SELECT id,user_id,token_hash,created_at,last_seen_at,idle_expires_at,absolute_ends_at,revoked_at FROM auth_sessions WHERE token_hash=$1", h).Scan(&s.ID, &s.UserID, &s.TokenHash, &s.CreatedAt, &s.LastSeenAt, &s.IdleExpires, &s.AbsoluteEnds, &s.RevokedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotFound
	}
	return s, err
}
func (r *PostgresRepository) TouchSession(ctx context.Context, id string, h []byte, s Session) error {
	tag, err := r.query.Exec(ctx, "UPDATE auth_sessions SET last_seen_at=$3,idle_expires_at=$4 WHERE id=$1 AND token_hash=$2 AND revoked_at IS NULL", id, h, s.LastSeenAt, s.IdleExpires)
	if err == nil && tag.RowsAffected() != 1 {
		return ErrConflict
	}
	return err
}
func (r *PostgresRepository) RevokeSession(ctx context.Context, id string, h []byte) error {
	tag, err := r.query.Exec(ctx, "UPDATE auth_sessions SET revoked_at=now() WHERE id=$1 AND token_hash=$2 AND revoked_at IS NULL", id, h)
	if err == nil && tag.RowsAffected() != 1 {
		return ErrNotFound
	}
	return err
}
func mapPGError(err error) error {
	if err == nil {
		return nil
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && (pgErr.Code == "23505" || pgErr.Code == "23503") {
		return fmt.Errorf("%w: %s", ErrConflict, pgErr.ConstraintName)
	}
	return err
}
