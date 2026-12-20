package secretlease

import (
	"context"
	"crypto/rand"
	"embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"sort"
	"strings"
	"time"

	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

// PostgresBroker is the production, multi-replica SecretLeaseBroker. Secret
// material is encrypted before it reaches PostgreSQL; only opaque metadata and
// ciphertext are persisted.
type PostgresBroker struct {
	pool *pgxpool.Pool
	keys llmgateway.KeyProvider
	now  func() time.Time
}

func NewPostgresBroker(pool *pgxpool.Pool, keys llmgateway.KeyProvider) (*PostgresBroker, error) {
	if pool == nil {
		return nil, errors.New("secret lease PostgreSQL pool is required")
	}
	if keys == nil || strings.TrimSpace(keys.Version()) == "" {
		return nil, errors.New("secret lease key provider is required")
	}
	broker := &PostgresBroker{pool: pool, keys: keys, now: time.Now}
	return broker, nil
}

func (b *PostgresBroker) Migrate(ctx context.Context) error {
	entries, err := fs.ReadDir(migrationFiles, "migrations")
	if err != nil {
		return fmt.Errorf("read secret lease migrations: %w", err)
	}
	tx, err := b.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("begin secret lease migrations: %w", err)
	}
	defer func() {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if rollbackErr := tx.Rollback(cleanupCtx); rollbackErr != nil && !errors.Is(rollbackErr, pgx.ErrTxClosed) {
			slog.Warn("secret lease transaction rollback failed", "error", rollbackErr)
		}
	}()
	// Every control-plane replica may start at once. Serialize this package's
	// transactional DDL without requiring a process-local migration leader.
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('fusion:secretlease:migrations'))`); err != nil {
		return fmt.Errorf("lock secret lease migrations: %w", err)
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		body, readErr := migrationFiles.ReadFile("migrations/" + entry.Name())
		if readErr != nil {
			return fmt.Errorf("read secret lease migration %s: %w", entry.Name(), readErr)
		}
		if _, execErr := tx.Exec(ctx, string(body)); execErr != nil {
			return fmt.Errorf("migrate secret leases %s: %w", entry.Name(), execErr)
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit secret lease migrations: %w", err)
	}
	return nil
}

type storedLease struct {
	reference  sandbox.SecretLeaseRef
	keyVersion string
	ciphertext string
	consumed   bool
	revoked    bool
	reservedBy string
}

const leaseColumns = `lease_id,audience,expires_at,one_time,bindings,key_version,
COALESCE(material_ciphertext,''),consumed_at IS NOT NULL,revoked_at IS NOT NULL,COALESCE(reservation_id,'')`
const joinedLeaseColumns = `lease.lease_id,lease.audience,lease.expires_at,lease.one_time,lease.bindings,lease.key_version,
COALESCE(lease.material_ciphertext,''),lease.consumed_at IS NOT NULL,lease.revoked_at IS NOT NULL,COALESCE(lease.reservation_id,'')`

type rowScanner interface {
	Scan(...any) error
}

func scanLease(row rowScanner) (storedLease, error) {
	var value storedLease
	err := row.Scan(
		&value.reference.LeaseID,
		&value.reference.Audience,
		&value.reference.ExpiresAt,
		&value.reference.OneTime,
		&value.reference.Bindings,
		&value.keyVersion,
		&value.ciphertext,
		&value.consumed,
		&value.revoked,
		&value.reservedBy,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return storedLease{}, sandbox.ErrSecretLeaseNotFound
	}
	return value, err
}

func (b *PostgresBroker) Issue(ctx context.Context, audience string, ttl time.Duration, oneTime bool, material sandbox.SecretMaterial) (sandbox.SecretLeaseRef, error) {
	if err := ctx.Err(); err != nil {
		return sandbox.SecretLeaseRef{}, err
	}
	audience = strings.TrimSpace(audience)
	if audience == "" {
		return sandbox.SecretLeaseRef{}, errors.New("secret lease audience is required")
	}
	if ttl <= 0 {
		return sandbox.SecretLeaseRef{}, errors.New("secret lease TTL must be positive")
	}
	cloned, bindings, err := validateMaterial(material)
	if err != nil {
		return sandbox.SecretLeaseRef{}, err
	}

	for attempt := 0; attempt < 3; attempt++ {
		leaseID, idErr := opaqueID("lease_")
		if idErr != nil {
			return sandbox.SecretLeaseRef{}, idErr
		}
		reference := sandbox.SecretLeaseRef{
			LeaseID:   leaseID,
			Audience:  audience,
			ExpiresAt: b.now().UTC().Add(ttl),
			OneTime:   oneTime,
			Bindings:  bindings,
		}
		ciphertext, encryptErr := b.encrypt(ctx, reference, cloned)
		if encryptErr != nil {
			return sandbox.SecretLeaseRef{}, encryptErr
		}
		_, insertErr := b.pool.Exec(ctx, `INSERT INTO secret_leases
(lease_id,audience,expires_at,one_time,bindings,key_version,material_ciphertext,created_at)
VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, reference.LeaseID, reference.Audience, reference.ExpiresAt, reference.OneTime, reference.Bindings, b.keys.Version(), ciphertext, b.now().UTC())
		if insertErr == nil {
			return reference, nil
		}
		var pgErr *pgconn.PgError
		if !errors.As(insertErr, &pgErr) || pgErr.Code != "23505" {
			return sandbox.SecretLeaseRef{}, fmt.Errorf("persist secret lease: %w", insertErr)
		}
	}
	return sandbox.SecretLeaseRef{}, errors.New("generate unique secret lease ID")
}

func (b *PostgresBroker) Exchange(ctx context.Context, reference sandbox.SecretLeaseRef, audience string) (sandbox.SecretMaterial, error) {
	tx, err := b.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, fmt.Errorf("begin secret lease exchange: %w", err)
	}
	defer func() {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if rollbackErr := tx.Rollback(cleanupCtx); rollbackErr != nil && !errors.Is(rollbackErr, pgx.ErrTxClosed) {
			slog.Warn("secret lease transaction rollback failed", "error", rollbackErr)
		}
	}()

	lease, err := scanLease(tx.QueryRow(ctx, "SELECT "+leaseColumns+" FROM secret_leases WHERE lease_id=$1 FOR UPDATE", reference.LeaseID))
	if err != nil {
		return nil, err
	}
	if err = validateExchange(lease, reference, audience, b.now().UTC()); err != nil {
		return nil, err
	}
	material, err := b.decrypt(ctx, lease)
	if err != nil {
		return nil, err
	}
	if lease.reference.OneTime {
		tag, updateErr := tx.Exec(ctx, `UPDATE secret_leases
SET consumed_at=$2,material_ciphertext=NULL
WHERE lease_id=$1 AND consumed_at IS NULL AND revoked_at IS NULL AND reservation_id IS NULL`, reference.LeaseID, b.now().UTC())
		if updateErr != nil {
			return nil, fmt.Errorf("consume secret lease: %w", updateErr)
		}
		if tag.RowsAffected() != 1 {
			return nil, sandbox.ErrSecretLeaseConsumed
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit secret lease exchange: %w", err)
	}
	return material, nil
}

func (b *PostgresBroker) Revoke(ctx context.Context, leaseID string) error {
	leaseID = strings.TrimSpace(leaseID)
	if leaseID == "" {
		return nil
	}
	if _, err := b.pool.Exec(ctx, `UPDATE secret_leases
SET revoked_at=COALESCE(revoked_at,$2),material_ciphertext=NULL
WHERE lease_id=$1`, leaseID, b.now().UTC()); err != nil {
		return fmt.Errorf("revoke secret lease: %w", err)
	}
	return nil
}

func validateExchange(lease storedLease, reference sandbox.SecretLeaseRef, audience string, now time.Time) error {
	if lease.revoked {
		return sandbox.ErrSecretLeaseRevoked
	}
	if lease.reference.Audience != strings.TrimSpace(audience) || reference.Audience != lease.reference.Audience {
		return sandbox.ErrSecretLeaseAudience
	}
	if reference.LeaseID != lease.reference.LeaseID ||
		reference.ExpiresAt.UnixMilli() != lease.reference.ExpiresAt.UnixMilli() ||
		reference.OneTime != lease.reference.OneTime ||
		!sameBindings(reference.Bindings, lease.reference.Bindings) {
		return sandbox.ErrSecretLeaseNotFound
	}
	if !now.Before(lease.reference.ExpiresAt) {
		return sandbox.ErrSecretLeaseExpired
	}
	if lease.consumed || lease.reservedBy != "" {
		return sandbox.ErrSecretLeaseConsumed
	}
	if lease.ciphertext == "" {
		return sandbox.ErrSecretLeaseNotFound
	}
	return nil
}

func (b *PostgresBroker) encrypt(ctx context.Context, reference sandbox.SecretLeaseRef, material sandbox.SecretMaterial) (string, error) {
	payload, err := json.Marshal(material)
	if err != nil {
		return "", errors.New("encode secret lease material")
	}
	ciphertext, err := b.keys.Wrap(ctx, payload, leaseAAD(reference))
	if err != nil {
		return "", fmt.Errorf("encrypt secret lease material: %w", err)
	}
	return ciphertext, nil
}

func (b *PostgresBroker) decrypt(ctx context.Context, lease storedLease) (sandbox.SecretMaterial, error) {
	payload, err := b.keys.Unwrap(ctx, lease.keyVersion, lease.ciphertext, leaseAAD(lease.reference))
	if err != nil {
		return nil, fmt.Errorf("decrypt secret lease material: %w", err)
	}
	var material sandbox.SecretMaterial
	if err = json.Unmarshal(payload, &material); err != nil {
		return nil, errors.New("decode secret lease material")
	}
	cloned, bindings, err := validateMaterial(material)
	if err != nil || !sameBindings(bindings, lease.reference.Bindings) {
		return nil, errors.New("invalid encrypted secret lease material")
	}
	return cloned, nil
}

func leaseAAD(reference sandbox.SecretLeaseRef) []byte {
	bindings := append([]string(nil), reference.Bindings...)
	sort.Strings(bindings)
	value := struct {
		LeaseID   string   `json:"leaseId"`
		Audience  string   `json:"audience"`
		ExpiresAt int64    `json:"expiresAtUnixMillis"`
		OneTime   bool     `json:"oneTime"`
		Bindings  []string `json:"bindings"`
	}{
		LeaseID: reference.LeaseID, Audience: reference.Audience,
		ExpiresAt: reference.ExpiresAt.UnixMilli(), OneTime: reference.OneTime, Bindings: bindings,
	}
	payload, _ := json.Marshal(value)
	return payload
}

func validateMaterial(material sandbox.SecretMaterial) (sandbox.SecretMaterial, []string, error) {
	if len(material) == 0 {
		return nil, nil, errors.New("secret lease material is required")
	}
	cloned := make(sandbox.SecretMaterial, len(material))
	bindings := make([]string, 0, len(material))
	for name, value := range material {
		if strings.TrimSpace(name) == "" || len(value) == 0 {
			return nil, nil, errors.New("secret lease material contains an empty name or value")
		}
		cloned[name] = append([]byte(nil), value...)
		bindings = append(bindings, name)
	}
	sort.Strings(bindings)
	return cloned, bindings, nil
}

func sameBindings(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	leftCopy := append([]string(nil), left...)
	rightCopy := append([]string(nil), right...)
	sort.Strings(leftCopy)
	sort.Strings(rightCopy)
	for index := range leftCopy {
		if leftCopy[index] != rightCopy[index] {
			return false
		}
	}
	return true
}

func uniqueLeaseIDs(references []sandbox.SecretLeaseRef) []string {
	set := make(map[string]struct{}, len(references))
	for _, reference := range references {
		set[reference.LeaseID] = struct{}{}
	}
	result := make([]string, 0, len(set))
	for leaseID := range set {
		result = append(result, leaseID)
	}
	sort.Strings(result)
	return result
}

func opaqueID(prefix string) (string, error) {
	value := make([]byte, 24)
	if _, err := rand.Read(value); err != nil {
		return "", errors.New("generate secret lease opaque ID")
	}
	return prefix + base64.RawURLEncoding.EncodeToString(value), nil
}

var _ sandbox.SecretLeaseBroker = (*PostgresBroker)(nil)
