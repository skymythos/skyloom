package collaborationrun

import (
	"context"
	"crypto/rand"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

// RowQuerier is the minimal query surface a TimeSource needs.
type RowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// TimeSource is the only clock the repository trusts. It is read again inside
// each transaction after the row locks are held, so a caller that was blocked
// on a lock can never act on the time it had before the wait. Production uses
// the database clock (one authority for every process); tests may wrap it with
// a controlled offset.
type TimeSource interface {
	Now(ctx context.Context, db RowQuerier) (time.Time, error)
}

type databaseClock struct{}

func (databaseClock) Now(ctx context.Context, db RowQuerier) (time.Time, error) {
	var now time.Time
	if err := db.QueryRow(ctx, `SELECT clock_timestamp()`).Scan(&now); err != nil {
		return time.Time{}, fmt.Errorf("read database clock: %w", err)
	}
	return now.UTC(), nil
}

// PostgresRepository is the only production store. Every budget decision is a
// single transaction that holds the root row lock, so counters, reservations
// and the delegation row cannot diverge.
type PostgresRepository struct {
	pool  *pgxpool.Pool
	clock TimeSource
}

func NewPostgresRepository(pool *pgxpool.Pool) (*PostgresRepository, error) {
	return NewPostgresRepositoryWithClock(pool, databaseClock{})
}

func NewPostgresRepositoryWithClock(pool *pgxpool.Pool, clock TimeSource) (*PostgresRepository, error) {
	if pool == nil || isNil(clock) {
		return nil, fmt.Errorf("%w: pool and time source are required", ErrInvalid)
	}
	return &PostgresRepository{pool: pool, clock: clock}, nil
}

func (r *PostgresRepository) Migrate(ctx context.Context) error {
	paths, err := fs.Glob(migrationFiles, "migrations/*.sql")
	if err != nil {
		return fmt.Errorf("list collaboration run migrations: %w", err)
	}
	sort.Strings(paths)
	for _, path := range paths {
		body, readErr := migrationFiles.ReadFile(path)
		if readErr != nil {
			return fmt.Errorf("read collaboration run migration %s: %w", path, readErr)
		}
		if _, execErr := r.pool.Exec(ctx, string(body)); execErr != nil {
			return fmt.Errorf("apply collaboration run migration %s: %w", path, execErr)
		}
	}
	return nil
}

// Now reads the trusted clock outside a transaction (scheduling decisions only;
// every write re-reads the clock after its locks).
func (r *PostgresRepository) Now(ctx context.Context) (time.Time, error) {
	return r.clock.Now(ctx, r.pool)
}

func (r *PostgresRepository) txNow(ctx context.Context, q queryer) (time.Time, error) {
	return r.clock.Now(ctx, q)
}

// commitThen makes withTx commit the transaction and then return err. It is
// used when a refusal must also persist its side effect (abandon on dispatch
// refusal, audit of a currency mismatch).
type commitThen struct{ err error }

func (c *commitThen) Error() string { return c.err.Error() }

func (r *PostgresRepository) withTx(ctx context.Context, fn func(tx pgx.Tx) error) error {
	var last error
	for attempt := 0; attempt < 4; attempt++ {
		tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
		if err != nil {
			return fmt.Errorf("begin collaboration run transaction: %w", err)
		}
		err = fn(tx)
		var deferred *commitThen
		if err == nil || errors.As(err, &deferred) {
			if commitErr := tx.Commit(ctx); commitErr != nil {
				last = commitErr
				if retryable(commitErr) {
					continue
				}
				return mapPostgresError(commitErr)
			}
			if deferred != nil {
				return deferred.err
			}
			return nil
		}
		_ = tx.Rollback(ctx)
		if retryable(err) {
			last = err
			continue
		}
		return mapPostgresError(err)
	}
	return mapPostgresError(last)
}

func retryable(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && (pgErr.Code == "40001" || pgErr.Code == "40P01")
}

func constraintOf(err error) (code, constraint string) {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code, pgErr.ConstraintName
	}
	return "", ""
}

// mapPostgresError keeps typed domain errors and maps raw database failures to
// domain errors. Overflow and CHECK violations are invalid input, never a
// silent clamp.
func mapPostgresError(err error) error {
	if err == nil {
		return nil
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "23505":
			return fmt.Errorf("%w: %s", ErrConflict, pgErr.ConstraintName)
		case "23503":
			return fmt.Errorf("%w: %s", ErrNotFound, pgErr.ConstraintName)
		case "23514", "22P02", "22003", "22001":
			return fmt.Errorf("%w: %s", ErrInvalid, pgErr.Message)
		}
	}
	return err
}

type queryer interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error)
}

func newID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("generate id: %w", err)
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	h := hex.EncodeToString(b[:])
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:], nil
}

func windowStart(now time.Time) time.Time {
	return time.Unix(now.UTC().Unix()/WindowSeconds*WindowSeconds, 0).UTC()
}

// The owner window spans every workspace of the organization: splitting work
// across workspaces or policy versions cannot reset it.
func ownerScope(organizationID, ownerUserID string) string {
	return digestOf("owner", organizationID, ownerUserID)
}

func conversationScope(organizationID, workspaceID, conversationID string) string {
	return digestOf("conversation", organizationID, workspaceID, conversationID)
}

type windowScope struct{ kind, id string }

func scopesOf(root Root) []windowScope {
	return []windowScope{
		{"owner", ownerScope(root.OrganizationID, root.OwnerUserID)},
		{"conversation", conversationScope(root.OrganizationID, root.WorkspaceID, root.ConversationID)},
	}
}

// ensureWindowUnit fixes the cost unit of a window scope on first use and
// reports ErrCurrencyMismatch for any later different currency. There is no
// conversion source, so a switch is refused rather than added or reset.
func ensureWindowUnit(ctx context.Context, tx pgx.Tx, scope windowScope, currency string, now time.Time) error {
	if _, err := tx.Exec(ctx, `INSERT INTO collaboration_window_units (scope_kind, scope_id, currency, established_at) VALUES ($1,$2,$3,$4)
        ON CONFLICT (scope_kind, scope_id) DO NOTHING`, scope.kind, scope.id, currency, now); err != nil {
		return err
	}
	var established string
	if err := tx.QueryRow(ctx, `SELECT currency FROM collaboration_window_units WHERE scope_kind = $1 AND scope_id = $2`, scope.kind, scope.id).Scan(&established); err != nil {
		return err
	}
	if established != currency {
		return ErrCurrencyMismatch
	}
	return nil
}

func ensureWindowUnits(ctx context.Context, tx pgx.Tx, scopes []windowScope, currency string, now time.Time) error {
	for _, scope := range scopes {
		if err := ensureWindowUnit(ctx, tx, scope, currency, now); err != nil {
			return err
		}
	}
	return nil
}

// ---- policy ----

const policyColumns = `organization_id, workspace_id, version, enabled, max_concurrency, max_total_delegations, max_depth,
    max_rework_per_task, max_continuations, max_total_tokens, max_total_cost_micros, currency, root_ttl_seconds,
    reserve_tokens, reserve_cost_micros, window_max_roots, window_max_delegations, window_max_tokens,
    window_max_cost_micros, updated_by, created_at, budget_mode`

func scanPolicy(row pgx.Row) (Policy, error) {
	var p Policy
	var ttl int
	err := row.Scan(&p.OrganizationID, &p.WorkspaceID, &p.Version, &p.Enabled, &p.Limits.MaxConcurrency, &p.Limits.MaxTotalDelegations,
		&p.Limits.MaxDepth, &p.Limits.MaxReworkPerTask, &p.Limits.MaxContinuations, &p.Limits.MaxTotalTokens,
		&p.Limits.MaxTotalCostMicros, &p.Limits.Currency, &ttl, &p.Limits.ReserveTokens, &p.Limits.ReserveCostMicros,
		&p.Limits.WindowMaxRoots, &p.Limits.WindowMaxDelegations, &p.Limits.WindowMaxTokens, &p.Limits.WindowMaxCostMicros,
		&p.UpdatedBy, &p.CreatedAt, &p.Limits.BudgetMode)
	p.Limits.RootTTL = time.Duration(ttl) * time.Second
	p.CreatedAt = p.CreatedAt.UTC()
	return p, err
}

func (r *PostgresRepository) CurrentPolicy(ctx context.Context, organizationID, workspaceID string) (Policy, error) {
	return currentPolicy(ctx, r.pool, organizationID, workspaceID, "")
}

func currentPolicy(ctx context.Context, q queryer, organizationID, workspaceID, lock string) (Policy, error) {
	policy, err := scanPolicy(q.QueryRow(ctx, `SELECT `+policyColumns+` FROM collaboration_policy_versions v
        WHERE (v.organization_id, v.workspace_id, v.version) IN
          (SELECT organization_id, workspace_id, version FROM collaboration_policy_heads WHERE organization_id = $1 AND workspace_id = $2)`+lock,
		organizationID, workspaceID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Policy{}, ErrPolicyMissing
	}
	return policy, err
}

// SavePolicy appends a new immutable version if expectedVersion is still the
// head (compare-and-swap). CreatedAt is stamped by the trusted clock.
func (r *PostgresRepository) SavePolicy(ctx context.Context, policy Policy, expectedVersion int64) (Policy, error) {
	var saved Policy
	err := r.withTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, "collaboration-policy|"+policy.OrganizationID+"|"+policy.WorkspaceID); err != nil {
			return err
		}
		now, err := r.txNow(ctx, tx)
		if err != nil {
			return err
		}
		var current int64
		err = tx.QueryRow(ctx, `SELECT version FROM collaboration_policy_heads WHERE organization_id = $1 AND workspace_id = $2`,
			policy.OrganizationID, policy.WorkspaceID).Scan(&current)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if current != expectedVersion {
			return fmt.Errorf("%w: policy version is %d, expected %d", ErrConflict, current, expectedVersion)
		}
		next := current + 1
		l := policy.Limits
		if _, err := tx.Exec(ctx, `INSERT INTO collaboration_policy_versions (`+policyColumns+`)
            VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22)`,
			policy.OrganizationID, policy.WorkspaceID, next, policy.Enabled, l.MaxConcurrency, l.MaxTotalDelegations, l.MaxDepth,
			l.MaxReworkPerTask, l.MaxContinuations, l.MaxTotalTokens, l.MaxTotalCostMicros, l.Currency, int(l.RootTTL/time.Second),
			l.ReserveTokens, l.ReserveCostMicros, l.WindowMaxRoots, l.WindowMaxDelegations, l.WindowMaxTokens, l.WindowMaxCostMicros,
			policy.UpdatedBy, now, normalizedBudgetMode(l.BudgetMode)); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO collaboration_policy_heads (organization_id, workspace_id, version) VALUES ($1,$2,$3)
            ON CONFLICT (organization_id, workspace_id) DO UPDATE SET version = EXCLUDED.version`,
			policy.OrganizationID, policy.WorkspaceID, next); err != nil {
			return err
		}
		policy.Version = next
		policy.CreatedAt = now
		saved = policy
		return nil
	})
	return saved, err
}

// ---- root ----

const rootColumns = `id, organization_id, workspace_id, conversation_id, owner_user_id, root_request_key, proof_digest, source_kind,
    source_turn_id, source_message_id, coordinator_id, project_authority, project_id, audience_kind, audience_id, policy_version,
    max_concurrency, max_total_delegations, max_depth, max_rework_per_task, max_continuations, max_total_tokens,
    max_total_cost_micros, currency, root_ttl_seconds, reserve_tokens, reserve_cost_micros, window_max_roots,
    window_max_delegations, window_max_tokens, window_max_cost_micros, deadline_at, admitted_count, active_count,
    continuation_count, reserved_tokens, settled_tokens, overage_tokens, reserved_cost_micros, settled_cost_micros,
    overage_cost_micros, admission_blocked, block_reason, state, stop_kind, stop_reason, authority_checked_at, revision,
    created_at, updated_at, terminal_at, budget_mode, contract_version, requirement_revision, participant_set_revision, coordinator_session_id`

func scanRoot(row pgx.Row) (Root, error) {
	var root Root
	var source, projectAuthority, audienceKind, state, stop string
	var ttl int
	err := row.Scan(&root.ID, &root.OrganizationID, &root.WorkspaceID, &root.ConversationID, &root.OwnerUserID, &root.RootRequestKey,
		&root.ProofDigest, &source, &root.SourceTurnID, &root.SourceMessageID, &root.CoordinatorID, &projectAuthority,
		&root.Project.ID, &audienceKind, &root.Audience.ID, &root.PolicyVersion, &root.Limits.MaxConcurrency,
		&root.Limits.MaxTotalDelegations, &root.Limits.MaxDepth, &root.Limits.MaxReworkPerTask, &root.Limits.MaxContinuations,
		&root.Limits.MaxTotalTokens, &root.Limits.MaxTotalCostMicros, &root.Limits.Currency, &ttl, &root.Limits.ReserveTokens,
		&root.Limits.ReserveCostMicros, &root.Limits.WindowMaxRoots, &root.Limits.WindowMaxDelegations,
		&root.Limits.WindowMaxTokens, &root.Limits.WindowMaxCostMicros, &root.DeadlineAt, &root.AdmittedCount, &root.ActiveCount,
		&root.ContinuationCount, &root.ReservedTokens, &root.SettledTokens, &root.OverageTokens, &root.ReservedCostMicros,
		&root.SettledCostMicros, &root.OverageCostMicros, &root.AdmissionBlocked, &root.BlockReason, &state, &stop,
		&root.StopReason, &root.AuthorityCheckedAt, &root.Revision, &root.CreatedAt, &root.UpdatedAt, &root.TerminalAt, &root.Limits.BudgetMode,
		&root.ContractVersion, &root.RequirementRevision, &root.ParticipantSetRevision, &root.CoordinatorSessionID)
	if err != nil {
		return Root{}, err
	}
	root.Source = SourceKind(source)
	root.Project.Authority = ProjectAuthority(projectAuthority)
	root.Audience.Kind = AudienceKind(audienceKind)
	root.State = RootState(state)
	root.StopKind = StopKind(stop)
	root.Limits.RootTTL = time.Duration(ttl) * time.Second
	root.DeadlineAt = root.DeadlineAt.UTC()
	root.AuthorityCheckedAt = root.AuthorityCheckedAt.UTC()
	root.CreatedAt = root.CreatedAt.UTC()
	root.UpdatedAt = root.UpdatedAt.UTC()
	if root.TerminalAt != nil {
		t := root.TerminalAt.UTC()
		root.TerminalAt = &t
	}
	return root, nil
}

func getRoot(ctx context.Context, q queryer, id, lock string) (Root, error) {
	root, err := scanRoot(q.QueryRow(ctx, `SELECT `+rootColumns+` FROM collaboration_roots WHERE id = $1`+lock, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Root{}, ErrNotFound
	}
	return root, err
}

func (r *PostgresRepository) GetRoot(ctx context.Context, id string) (Root, error) {
	return getRoot(ctx, r.pool, id, "")
}

// FindSourceRoot 只按持久人类源定位，不用当前模型 turn 或输出正文重新造根。
func (r *PostgresRepository) FindSourceRoot(ctx context.Context, owner, workspace, conversation, turn string) (Root, error) {
	root, err := scanRoot(r.pool.QueryRow(ctx, `SELECT `+rootColumns+` FROM collaboration_roots WHERE owner_user_id=$1 AND workspace_id=$2 AND conversation_id=$3 AND source_turn_id=$4`, owner, workspace, conversation, turn))
	if errors.Is(err, pgx.ErrNoRows) {
		return Root{}, ErrNotFound
	}
	return root, err
}

// OpenRootInput carries a verified proof and the frozen participant set. Limits
// are not an input: they are read from the current policy inside the transaction.
type OpenRootInput struct {
	BudgetMode           BudgetMode
	Proof                RootProof
	Participants         []Participant
	ContractVersion      int
	CoordinatorSessionID string
}

func normalizedContract(in OpenRootInput) int {
	if in.ContractVersion == 0 {
		return ContractLegacy
	}
	return in.ContractVersion
}

// OpenRoot creates the root or replays an identical earlier open. A different
// proof for the same request key is an idempotency conflict, and a second live
// root for the conversation is refused. Window units are checked first: a
// different currency for the owner/conversation window is refused and audited.
func (r *PostgresRepository) OpenRoot(ctx context.Context, in OpenRootInput) (Root, bool, error) {
	contract := normalizedContract(in)
	if contract != ContractLegacy && contract != ContractFusionBot {
		return Root{}, false, ErrInvalid
	}
	if contract == ContractFusionBot && strings.TrimSpace(in.CoordinatorSessionID) == "" {
		return Root{}, false, ErrInvalid
	}
	var root Root
	var replayed bool
	for attempt := 0; attempt < 2; attempt++ {
		err := r.withTx(ctx, func(tx pgx.Tx) error {
			existing, err := scanRoot(tx.QueryRow(ctx, `SELECT `+rootColumns+` FROM collaboration_roots WHERE organization_id = $1 AND root_request_key = $2`,
				in.Proof.OrganizationID, in.Proof.RootRequestKey))
			if err == nil {
				if existing.ProofDigest != in.Proof.ProofDigest || existing.OwnerUserID != in.Proof.OwnerUserID ||
					existing.ContractVersion != contract || existing.CoordinatorSessionID != in.CoordinatorSessionID {
					return ErrIdempotencyConflict
				}
				root, replayed = existing, true
				return nil
			}
			if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			policy := Policy{Version: 1, Enabled: true, Limits: UnbudgetedLimits()}
			if in.BudgetMode != BudgetNone {
				policy, err = currentPolicy(ctx, tx, in.Proof.OrganizationID, in.Proof.WorkspaceID, " FOR SHARE")
				if err != nil {
					return err
				}
			}

			if !policy.Enabled {
				return ErrPolicyDisabled
			}
			id, err := newID()
			if err != nil {
				return err
			}
			l := policy.Limits
			scopes := scopesOf(Root{OrganizationID: in.Proof.OrganizationID, WorkspaceID: in.Proof.WorkspaceID, ConversationID: in.Proof.ConversationID, OwnerUserID: in.Proof.OwnerUserID})
			now, err := r.txNow(ctx, tx)
			if err != nil {
				return err
			}
			if l.BudgetMode != BudgetNone {
				if err := ensureWindowUnits(ctx, tx, scopes, l.Currency, now); err != nil {
					if errors.Is(err, ErrCurrencyMismatch) {
						if aerr := addEvent(ctx, tx, "window:"+scopes[0].id, "", "currency-mismatch:"+in.Proof.RootRequestKey, "window.currency_mismatch",
							windowCurrencyMismatchEvent{Currency: l.Currency, Workspace: in.Proof.WorkspaceID, PolicyVersion: policy.Version}, now); aerr != nil {
							return aerr
						}
						return &commitThen{err: ErrCurrencyMismatch}
					}
					return err
				}
				for _, scope := range scopes {
					tag, execErr := tx.Exec(ctx, `INSERT INTO collaboration_window_usage AS u (scope_kind, scope_id, window_start, roots)
                    VALUES ($1,$2,$3,1) ON CONFLICT (scope_kind, scope_id, window_start) DO UPDATE SET roots = u.roots + 1
                    WHERE u.roots + 1 <= $4`, scope.kind, scope.id, windowStart(now), l.WindowMaxRoots)
					if execErr != nil {
						return execErr
					}
					if tag.RowsAffected() == 0 {
						return ErrWindowLimit
					}
				}
			}
			// The window upserts can block on another root; stamp the root with
			// the time after every wait.
			now, err = r.txNow(ctx, tx)
			if err != nil {
				return err
			}
			_, err = tx.Exec(ctx, `INSERT INTO collaboration_roots (id, organization_id, workspace_id, conversation_id, owner_user_id, root_request_key,
                proof_digest, source_kind, source_turn_id, source_message_id, coordinator_id, project_authority, project_id, audience_kind,
                audience_id, policy_version, max_concurrency, max_total_delegations, max_depth, max_rework_per_task, max_continuations,
                max_total_tokens, max_total_cost_micros, currency, root_ttl_seconds, reserve_tokens, reserve_cost_micros, window_max_roots,
                window_max_delegations, window_max_tokens, window_max_cost_micros, deadline_at, state, authority_checked_at, created_at, updated_at, budget_mode,
                contract_version, requirement_revision, participant_set_revision, coordinator_session_id)
                VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,$26,$27,$28,$29,$30,$31,$32,'active',$33,$33,$33,$34,$35,1,1,$36)`,
				id, in.Proof.OrganizationID, in.Proof.WorkspaceID, in.Proof.ConversationID, in.Proof.OwnerUserID, in.Proof.RootRequestKey,
				in.Proof.ProofDigest, string(in.Proof.Source), in.Proof.TurnID, in.Proof.MessageID, in.Proof.CoordinatorID,
				string(in.Proof.Project.Authority), in.Proof.Project.ID, string(in.Proof.Audience.Kind), in.Proof.Audience.ID, policy.Version,
				l.MaxConcurrency, l.MaxTotalDelegations, l.MaxDepth, l.MaxReworkPerTask, l.MaxContinuations, l.MaxTotalTokens,
				l.MaxTotalCostMicros, l.Currency, int(l.RootTTL/time.Second), l.ReserveTokens, l.ReserveCostMicros, l.WindowMaxRoots,
				l.WindowMaxDelegations, l.WindowMaxTokens, l.WindowMaxCostMicros, budgetDeadline(now, l), now, normalizedBudgetMode(l.BudgetMode),
				contract, in.CoordinatorSessionID)
			if err != nil {
				_, constraint := constraintOf(err)
				switch constraint {
				case "collaboration_roots_one_active":
					return ErrRootExists
				case "collaboration_roots_request_key":
					return errRetryOpen
				}
				return err
			}
			for _, p := range in.Participants {
				if err := insertParticipant(ctx, tx, id, p); err != nil {
					return err
				}
			}
			if err := addEvent(ctx, tx, id, "", "root.opened", "root.opened", rootOpenedEvent{PolicyVersion: policy.Version, Source: string(in.Proof.Source)}, now); err != nil {
				return err
			}
			root, err = getRoot(ctx, tx, id, "")
			return err
		})
		if errors.Is(err, errRetryOpen) {
			continue
		}
		return root, replayed, err
	}
	return Root{}, false, ErrConflict
}

var errRetryOpen = errors.New("retry root open after concurrent create")

func (r *PostgresRepository) ListParticipants(ctx context.Context, rootID string) ([]Participant, error) {
	return listParticipants(ctx, r.pool, rootID)
}

const participantColumns = `session_id, agent_id, release_id, release_version, release_digest, owner_user_id, organization_id, workspace_id,
    project_authority, project_id, exec_kind, exec_id, exec_generation, audience_digest, binding_revision, membership_state, profile_digest, employee_id`

func scanParticipant(row pgx.Row) (Participant, error) {
	var p Participant
	var authority, kind string
	err := row.Scan(&p.SessionID, &p.AgentID, &p.ReleaseID, &p.ReleaseVersion, &p.ReleaseDigest, &p.OwnerUserID, &p.OrganizationID,
		&p.WorkspaceID, &authority, &p.Project.ID, &kind, &p.Execution.ID, &p.Execution.Generation, &p.AudienceDigest,
		&p.BindingRevision, &p.MembershipState, &p.ProfileDigest, &p.EmployeeID)
	p.Project.Authority = ProjectAuthority(authority)
	p.Execution.Kind = ExecutionTargetKind(kind)
	return p, err
}

func insertParticipant(ctx context.Context, tx pgx.Tx, rootID string, p Participant) error {
	if p.ProfileDigest != "" {
		var employeeID string
		err := tx.QueryRow(ctx, `SELECT employee_id FROM role_use_profiles WHERE owner_user_id=$1 AND workspace_id=$2 AND agent_id=$3 AND profile_digest=$4 AND (project_id='' OR project_id=$5) ORDER BY revision DESC LIMIT 1`, p.OwnerUserID, p.WorkspaceID, p.AgentID, p.ProfileDigest, p.Project.ID).Scan(&employeeID)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if p.EmployeeID != "" && p.EmployeeID != employeeID {
			return ErrTargetMismatch
		}
		p.EmployeeID = employeeID
	}
	bindingRevision := p.BindingRevision
	if bindingRevision == 0 {
		bindingRevision = 1
	}
	membership := p.MembershipState
	if membership == "" {
		membership = MembershipActive
	}
	if membership != MembershipActive && membership != MembershipRetiring && membership != MembershipRetired {
		return ErrInvalid
	}
	_, err := tx.Exec(ctx, `INSERT INTO collaboration_participants (root_id, session_id, agent_id, release_id, release_version,
        release_digest, owner_user_id, organization_id, workspace_id, project_authority, project_id, exec_kind, exec_id,
        exec_generation, audience_digest, binding_revision, membership_state, profile_digest, employee_id)
        VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19)`,
		rootID, p.SessionID, p.AgentID, p.ReleaseID, p.ReleaseVersion, p.ReleaseDigest, p.OwnerUserID, p.OrganizationID,
		p.WorkspaceID, string(p.Project.Authority), p.Project.ID, string(p.Execution.Kind), p.Execution.ID,
		p.Execution.Generation, p.AudienceDigest, bindingRevision, membership, p.ProfileDigest, p.EmployeeID)
	return err
}

func listParticipants(ctx context.Context, q queryer, rootID string) ([]Participant, error) {
	rows, err := q.Query(ctx, `SELECT `+participantColumns+` FROM collaboration_participants WHERE root_id = $1 ORDER BY session_id`, rootID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Participant
	for rows.Next() {
		p, err := scanParticipant(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func addEvent(ctx context.Context, q queryer, rootID, delegationID, key, eventType string, payload any, now time.Time) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = q.Exec(ctx, `INSERT INTO collaboration_outbox (root_id, delegation_id, event_key, event_type, payload, lease_until, created_at)
        VALUES ($1,$2,$3,$4,$5,$6,$6) ON CONFLICT (root_id, event_key) DO NOTHING`, rootID, delegationID, key, eventType, body, now.UTC())
	return err
}

// finalizeIfDrained turns a cancelling root into its terminal state once no
// delegation holds a slot any more. Only real slot releases reach it.
func finalizeIfDrained(ctx context.Context, tx pgx.Tx, rootID string, now time.Time) error {
	var state string
	err := tx.QueryRow(ctx, `UPDATE collaboration_roots SET state = CASE stop_kind WHEN 'expire' THEN 'expired' ELSE 'cancelled' END,
        terminal_at = $2, revision = revision + 1, updated_at = $2 WHERE id = $1 AND state = 'cancelling' AND active_count = 0 AND NOT EXISTS (SELECT 1 FROM collaboration_coordinator_activations a WHERE a.root_id=$1 AND a.state <> 'terminal') AND NOT EXISTS (SELECT 1 FROM collaboration_thread_member_waits w WHERE (w.parent_root_id=$1 OR w.member_root_id=$1) AND w.state IN ('waiting','resuming')) RETURNING state`, rootID, now).Scan(&state)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE collaboration_continuations SET state = 'suppressed', updated_at = $2 WHERE root_id = $1 AND state = 'submitting'`, rootID, now); err != nil {
		return err
	}
	return addEvent(ctx, tx, rootID, "", "root.terminal", "root.terminal", rootStateEvent{State: state}, now)
}

func (r *PostgresRepository) RequestStop(ctx context.Context, rootID string, kind StopKind, reason string) (Root, bool, error) {
	var out Root
	var changed bool
	err := r.withTx(ctx, func(tx pgx.Tx) error {
		root, err := getRoot(ctx, tx, rootID, " FOR UPDATE")
		if err != nil {
			return err
		}
		out = root
		if root.State != RootActive && root.State != RootPaused {
			return nil
		}
		now, err := r.txNow(ctx, tx)
		if err != nil {
			return err
		}
		if kind == StopExpire && !root.deadlineExpired(now) {
			return nil
		}
		var count int
		var tokens, cost int64
		if err := tx.QueryRow(ctx, `SELECT count(*), COALESCE(sum(reserved_tokens), 0)::bigint, COALESCE(sum(reserved_cost_micros), 0)::bigint
            FROM collaboration_delegations WHERE root_id = $1 AND state = 'admitted'`, rootID).Scan(&count, &tokens, &cost); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE collaboration_delegations SET state = 'abandoned', slot_held = false, reserved_tokens = 0, reserved_cost_micros = 0,
            terminal_at = $2, lease_owner = '', last_error = 'root_stopped', updated_at = $2 WHERE root_id = $1 AND state = 'admitted'`, rootID, now); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE collaboration_delegations SET cancel_requested_at = $2, lease_until = $2, next_observe_at = $2, updated_at = $2
            WHERE root_id = $1 AND slot_held AND cancel_requested_at IS NULL`, rootID, now); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE collaboration_continuations SET state = 'suppressed', updated_at = $2 WHERE root_id = $1 AND state = 'submitting'`, rootID, now); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE collaboration_enrollment_intents SET state = 'cancelled',
            dispatch_state = CASE WHEN dispatch_state = 'admitted' THEN dispatch_state ELSE 'rejected' END, updated_at = $2
            WHERE root_id = $1 AND state IN ('preparing','prepared','joined') AND dispatch_state <> 'admitted'`, rootID, now); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE collaboration_work_notices SET state = 'handled', updated_at = $2 WHERE root_id = $1 AND state = 'pending'`, rootID, now); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE collaboration_roots SET state = 'cancelling', stop_kind = $2, stop_reason = $3, active_count = active_count - $4,
            reserved_tokens = reserved_tokens - $5, reserved_cost_micros = reserved_cost_micros - $6, revision = revision + 1, updated_at = $7 WHERE id = $1`,
			rootID, string(kind), reason, count, tokens, cost, now); err != nil {
			return err
		}
		if err := requestThreadExecutionStops(ctx, tx, rootID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE collaboration_thread_member_waits SET state='cancelled',last_error='root_stopped',updated_at=$2 WHERE (parent_root_id=$1 OR member_root_id=$1) AND state='waiting'`, rootID, now); err != nil {
			return err
		}
		if err := addEvent(ctx, tx, rootID, "", "root.stopping", "root.stopping", rootStoppingEvent{Kind: string(kind), Reason: reason}, now); err != nil {
			return err
		}
		if err := finalizeIfDrained(ctx, tx, rootID, now); err != nil {
			return err
		}
		changed = true
		out, err = getRoot(ctx, tx, rootID, "")
		return err
	})
	return out, changed, err
}

func deliveryMatches(ctx context.Context, tx pgx.Tx, root Root) error {
	var requirement int64
	var digest, reviewID string
	var tested bool
	err := tx.QueryRow(ctx, `SELECT requirement_revision, artifact_digest, review_receipt_id, tested FROM collaboration_deliveries WHERE root_id=$1`, root.ID).Scan(&requirement, &digest, &reviewID, &tested)
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("%w: delivery judgment is missing", ErrDeliveryRequired)
	}
	if err != nil {
		return err
	}
	if requirement != root.RequirementRevision || digest == "" {
		return fmt.Errorf("%w: delivery requirement %d does not match current %d", ErrDeliveryRequired, requirement, root.RequirementRevision)
	}
	if reviewID == "" {
		if tested {
			return fmt.Errorf("%w: delivery claims tests without a review receipt", ErrDeliveryRequired)
		}
		return nil
	}
	var reviewRequirement int64
	var reviewDigest, validity string
	var reviewTested bool
	err = tx.QueryRow(ctx, `SELECT requirement_revision, artifact_digest, current_validity, tested FROM collaboration_review_receipts WHERE id=$1 AND root_id=$2`, reviewID, root.ID).Scan(&reviewRequirement, &reviewDigest, &validity, &reviewTested)
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("%w: review receipt is missing", ErrDeliveryRequired)
	}
	if err != nil {
		return err
	}
	if validity != ReviewCurrent || reviewRequirement != requirement || reviewDigest != digest {
		return fmt.Errorf("%w: review is not current for this delivery", ErrDeliveryRequired)
	}
	if tested && !reviewTested {
		return fmt.Errorf("%w: delivery claims tests that the review did not record", ErrDeliveryRequired)
	}
	return nil
}

// FinishRoot closes a root that has fully drained on its own.
func (r *PostgresRepository) FinishRoot(ctx context.Context, rootID string, outcome RootState) (Root, error) {
	if outcome != RootCompleted && outcome != RootFailed {
		return Root{}, ErrInvalid
	}
	var out Root
	err := r.withTx(ctx, func(tx pgx.Tx) error {
		root, err := getRoot(ctx, tx, rootID, " FOR UPDATE")
		if err != nil {
			return err
		}
		if root.State == outcome {
			out = root
			return nil
		}
		if root.State != RootActive || root.ActiveCount != 0 {
			return fmt.Errorf("%w: root is %s with %d active delegations", ErrConflict, root.State, root.ActiveCount)
		}
		var pending int
		if err := tx.QueryRow(ctx, `SELECT (SELECT count(*) FROM collaboration_continuations WHERE root_id = $1 AND state = 'submitting')
            + (SELECT count(*) FROM collaboration_coordinator_activations WHERE root_id=$1 AND state <> 'terminal')
            + (SELECT count(*) FROM collaboration_enrollment_intents WHERE root_id=$1 AND (state IN ('preparing','prepared') OR (state='joined' AND dispatch_state='pending')))
            + (SELECT count(*) FROM collaboration_work_notices WHERE root_id=$1 AND state='pending')
            + (SELECT count(*) FROM collaboration_thread_member_waits WHERE (parent_root_id=$1 OR member_root_id=$1) AND state IN ('waiting','resuming'))`, rootID).Scan(&pending); err != nil {
			return err
		}
		if pending > 0 {
			return fmt.Errorf("%w: continuation is still pending", ErrConflict)
		}
		if root.ContractVersion == ContractFusionBot {
			if err := deliveryMatches(ctx, tx, root); err != nil {
				return err
			}
		}
		now, err := r.txNow(ctx, tx)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE collaboration_roots SET state = $2, terminal_at = $3, revision = revision + 1, updated_at = $3 WHERE id = $1`, rootID, string(outcome), now); err != nil {
			return err
		}
		if err := addEvent(ctx, tx, rootID, "", "root.terminal", "root.terminal", rootStateEvent{State: string(outcome)}, now); err != nil {
			return err
		}
		out, err = getRoot(ctx, tx, rootID, "")
		return err
	})
	return out, err
}

// DueRoots lists active roots whose frozen deadline has passed by the trusted
// clock. RequestStop(expire) re-checks the deadline after its own lock.
func (r *PostgresRepository) DueRoots(ctx context.Context, limit int) ([]string, error) {
	now, err := r.Now(ctx)
	if err != nil {
		return nil, err
	}
	return scanIDs(ctx, r.pool, `SELECT id FROM collaboration_roots WHERE state IN ('active','paused') AND budget_mode <> 'none' AND deadline_at <= $1 ORDER BY deadline_at, id LIMIT $2`, now, limit)
}

// RootsForAuthorityCheck lists active roots not re-verified for interval.
func (r *PostgresRepository) RootsForAuthorityCheck(ctx context.Context, interval time.Duration, limit int) ([]Root, error) {
	now, err := r.Now(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := r.pool.Query(ctx, `SELECT `+rootColumns+` FROM collaboration_roots WHERE state IN ('active','paused') AND authority_checked_at <= $1 ORDER BY authority_checked_at, id LIMIT $2`, now.Add(-interval), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Root
	for rows.Next() {
		root, err := scanRoot(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, root)
	}
	return out, rows.Err()
}

func (r *PostgresRepository) TouchAuthority(ctx context.Context, rootID string) error {
	return r.withTx(ctx, func(tx pgx.Tx) error {
		now, err := r.txNow(ctx, tx)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE collaboration_roots SET authority_checked_at = $2 WHERE id = $1 AND state IN ('active','paused')`, rootID, now)
		return err
	})
}

func scanIDs(ctx context.Context, q queryer, sql string, args ...any) ([]string, error) {
	rows, err := q.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// ---- outbox ----

// ClaimEvents leases unpublished events (at-least-once delivery).
func (r *PostgresRepository) ClaimEvents(ctx context.Context, owner string, ttl time.Duration, limit int) ([]Event, error) {
	var out []Event
	err := r.withTx(ctx, func(tx pgx.Tx) error {
		out = nil
		now, err := r.txNow(ctx, tx)
		if err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `UPDATE collaboration_outbox SET lease_owner = $3, lease_until = $4, fence = fence + 1, attempts = attempts + 1
            WHERE id IN (SELECT id FROM collaboration_outbox WHERE published_at IS NULL AND lease_until <= $1 ORDER BY id LIMIT $2 FOR UPDATE SKIP LOCKED)
            RETURNING id, root_id, delegation_id, event_key, event_type, payload, fence, created_at`, now, limit, owner, now.Add(ttl))
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var e Event
			if err := rows.Scan(&e.ID, &e.RootID, &e.DelegationID, &e.Key, &e.Type, &e.Payload, &e.Fence, &e.CreatedAt); err != nil {
				return err
			}
			e.CreatedAt = e.CreatedAt.UTC()
			out = append(out, e)
		}
		return rows.Err()
	})
	return out, err
}

// MarkPublished confirms delivery. Like every leased write it needs the fence
// and an unexpired lease at the trusted time.
func (r *PostgresRepository) MarkPublished(ctx context.Context, id, fence int64) error {
	return r.withTx(ctx, func(tx pgx.Tx) error {
		var current int64
		var until time.Time
		var published *time.Time
		err := tx.QueryRow(ctx, `SELECT fence, lease_until, published_at FROM collaboration_outbox WHERE id = $1 FOR UPDATE`, id).Scan(&current, &until, &published)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if published != nil && current == fence {
			return nil
		}
		now, err := r.txNow(ctx, tx)
		if err != nil {
			return err
		}
		if current != fence || published != nil {
			return ErrFenceMismatch
		}
		if !now.Before(until.UTC()) {
			return ErrLeaseExpired
		}
		_, err = tx.Exec(ctx, `UPDATE collaboration_outbox SET published_at = $2 WHERE id = $1`, id, now)
		return err
	})
}

func normalizedBudgetMode(mode BudgetMode) BudgetMode {
	if mode == "" {
		return BudgetHard
	}
	return mode
}
func budgetDeadline(now time.Time, l Limits) time.Time {
	if l.BudgetMode == BudgetNone {
		return time.Time{}
	}
	return now.Add(l.RootTTL)
}
