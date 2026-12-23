package collaborationrun

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

func (r *PostgresRepository) BeginEnrollment(ctx context.Context, in EnrollmentInput) (Enrollment, error) {
	var out Enrollment
	err := r.withTx(ctx, func(tx pgx.Tx) error {
		root, err := getRoot(ctx, tx, in.RootID, " FOR UPDATE")
		if err != nil {
			return err
		}
		if root.ContractVersion != ContractFusionBot || root.State != RootActive {
			return ErrRootNotActive
		}
		existing, err := scanEnrollment(tx.QueryRow(ctx, `SELECT `+enrollmentColumns+` FROM collaboration_enrollment_intents WHERE root_id=$1 AND command_id=$2`, in.RootID, in.CommandID))
		if err == nil {
			if existing.ContentDigest != in.ContentDigest {
				return ErrIdempotencyConflict
			}
			out = existing
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		now, err := r.txNow(ctx, tx)
		if err != nil {
			return err
		}
		state, dispatch := EnrollmentPreparing, DispatchNone
		if in.Blocked {
			state, dispatch = EnrollmentBlocked, DispatchRejected
		} else if in.Assign {
			dispatch = DispatchPending
		}
		if _, err = tx.Exec(ctx, `INSERT INTO collaboration_enrollment_intents (root_id, command_id, agent_id, release_id, release_digest,
            profile_digest, session_id, state, dispatch_state, set_revision, content_digest, reason, created_at, updated_at,replacement_of)
            VALUES ($1,$2,$3,$4,$5,$6,'',$7,$8,$9,$10,$11,$12,$12,$13)`,
			in.RootID, in.CommandID, in.AgentID, in.ReleaseID, in.ReleaseDigest, in.ProfileDigest, state, dispatch, root.ParticipantSetRevision, in.ContentDigest, in.Reason, now, in.ReplacementOf); err != nil {
			return err
		}
		if err = addEvent(ctx, tx, in.RootID, "", "enrollment.opened:"+in.CommandID, "enrollment.opened", enrollmentEvent{AgentID: in.AgentID, State: string(state)}, now); err != nil {
			return err
		}
		out, err = scanEnrollment(tx.QueryRow(ctx, `SELECT `+enrollmentColumns+` FROM collaboration_enrollment_intents WHERE root_id=$1 AND command_id=$2`, in.RootID, in.CommandID))
		return err
	})
	return out, err
}

func (r *PostgresRepository) PrepareEnrollment(ctx context.Context, in PrepareEnrollmentInput) (Enrollment, error) {
	var out Enrollment
	err := r.withTx(ctx, func(tx pgx.Tx) error {
		root, err := getRoot(ctx, tx, in.RootID, " FOR UPDATE")
		if err != nil {
			return err
		}
		if root.State != RootActive {
			return ErrRootNotActive
		}
		existing, err := scanEnrollment(tx.QueryRow(ctx, `SELECT `+enrollmentColumns+` FROM collaboration_enrollment_intents WHERE root_id=$1 AND command_id=$2 FOR UPDATE`, in.RootID, in.CommandID))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if existing.State == EnrollmentPrepared || existing.State == EnrollmentJoined {
			if existing.SessionID != in.SessionID {
				return ErrIdempotencyConflict
			}
			out = existing
			return nil
		}
		if existing.State != EnrollmentPreparing {
			return ErrConflict
		}
		now, err := r.txNow(ctx, tx)
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE collaboration_enrollment_intents SET state=$3, session_id=$4, updated_at=$5 WHERE root_id=$1 AND command_id=$2`,
			in.RootID, in.CommandID, EnrollmentPrepared, in.SessionID, now); err != nil {
			return err
		}
		out, err = scanEnrollment(tx.QueryRow(ctx, `SELECT `+enrollmentColumns+` FROM collaboration_enrollment_intents WHERE root_id=$1 AND command_id=$2`, in.RootID, in.CommandID))
		return err
	})
	return out, err
}

func (r *PostgresRepository) JoinEnrollment(ctx context.Context, in JoinEnrollmentInput) (Enrollment, error) {
	var out Enrollment
	err := r.withTx(ctx, func(tx pgx.Tx) error {
		root, err := getRoot(ctx, tx, in.RootID, " FOR UPDATE")
		if err != nil {
			return err
		}
		if root.State != RootActive {
			return ErrRootNotActive
		}
		existing, err := scanEnrollment(tx.QueryRow(ctx, `SELECT `+enrollmentColumns+` FROM collaboration_enrollment_intents WHERE root_id=$1 AND command_id=$2 FOR UPDATE`, in.RootID, in.CommandID))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		p := in.Participant
		if p.AgentID != existing.AgentID || p.ReleaseID != existing.ReleaseID || p.ReleaseDigest != existing.ReleaseDigest {
			return ErrTargetMismatch
		}
		if existing.ProfileDigest != "" && p.ProfileDigest != existing.ProfileDigest {
			return ErrConflict
		}
		if existing.State == EnrollmentJoined {
			if existing.SessionID != p.SessionID {
				return ErrIdempotencyConflict
			}
			out = existing
			return nil
		}
		if existing.State != EnrollmentPrepared || existing.SessionID != p.SessionID {
			return ErrConflict
		}
		if root.ParticipantSetRevision != in.ExpectedSetRevision {
			return ErrConflict
		}
		now, err := r.txNow(ctx, tx)
		if err != nil {
			return err
		}
		p.MembershipState = MembershipActive
		if p.BindingRevision == 0 {
			p.BindingRevision = 1
		}
		currentBinding, lookupErr := scanParticipant(tx.QueryRow(ctx, `SELECT `+participantColumns+` FROM collaboration_participants WHERE root_id=$1 AND session_id=$2`, root.ID, p.SessionID))
		if lookupErr == nil {
			if !currentBinding.AcceptsNewDelegation() || !currentBinding.SameTarget(p) || currentBinding.ProfileDigest != p.ProfileDigest {
				return ErrTargetMismatch
			}
		} else if errors.Is(lookupErr, pgx.ErrNoRows) {
			if err = insertParticipant(ctx, tx, root.ID, p); err != nil {
				return err
			}
		} else {
			return lookupErr
		}
		dispatch := existing.DispatchState
		if dispatch != DispatchPending {
			dispatch = DispatchNone
		}
		if _, err = tx.Exec(ctx, `UPDATE collaboration_enrollment_intents SET state=$3, dispatch_state=$4, set_revision=$5, updated_at=$6 WHERE root_id=$1 AND command_id=$2`,
			root.ID, in.CommandID, EnrollmentJoined, dispatch, root.ParticipantSetRevision+1, now); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE collaboration_roots SET participant_set_revision = participant_set_revision + 1, revision = revision + 1, updated_at=$2 WHERE id=$1`, root.ID, now); err != nil {
			return err
		}
		if err = insertNotice(ctx, tx, root.ID, "enrollment:"+in.CommandID, "enrollment", root.RequirementRevision, now); err != nil {
			return err
		}
		if err = addEvent(ctx, tx, root.ID, "", "enrollment.joined:"+in.CommandID, "enrollment.joined", enrollmentEvent{AgentID: p.AgentID, SessionID: p.SessionID}, now); err != nil {
			return err
		}
		out, err = scanEnrollment(tx.QueryRow(ctx, `SELECT `+enrollmentColumns+` FROM collaboration_enrollment_intents WHERE root_id=$1 AND command_id=$2`, root.ID, in.CommandID))
		return err
	})
	return out, err
}

func (r *PostgresRepository) NoteEnrollmentAdmitted(ctx context.Context, rootID, sessionID string) error {
	return r.withTx(ctx, func(tx pgx.Tx) error {
		if _, err := getRoot(ctx, tx, rootID, " FOR UPDATE"); err != nil {
			return err
		}
		now, err := r.txNow(ctx, tx)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE collaboration_enrollment_intents SET dispatch_state=$3, updated_at=$4
            WHERE root_id=$1 AND session_id=$2 AND state=$5 AND dispatch_state=$6`,
			rootID, sessionID, DispatchAdmitted, now, EnrollmentJoined, DispatchPending)
		return err
	})
}

func (r *PostgresRepository) ApplyWorkChange(ctx context.Context, in WorkChangeInput) (WorkChange, error) {
	var out WorkChange
	err := r.withTx(ctx, func(tx pgx.Tx) error {
		root, err := getRoot(ctx, tx, in.RootID, " FOR UPDATE")
		if err != nil {
			return err
		}
		if root.State != RootActive {
			return ErrRootNotActive
		}
		existing, err := scanWorkChange(tx.QueryRow(ctx, `SELECT `+workChangeColumns+` FROM collaboration_work_changes WHERE root_id=$1 AND command_id=$2`, in.RootID, in.CommandID))
		if err == nil {
			if existing.ContentDigest != in.ContentDigest {
				return ErrIdempotencyConflict
			}
			out = existing
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if root.RequirementRevision != in.ExpectedRequirementRevision {
			return ErrConflict
		}
		now, err := r.txNow(ctx, tx)
		if err != nil {
			return err
		}
		applied := root.RequirementRevision + 1
		tag, err := tx.Exec(ctx, `UPDATE collaboration_roots SET requirement_revision=$2, revision=revision+1, updated_at=$3 WHERE id=$1 AND requirement_revision=$4`,
			root.ID, applied, now, in.ExpectedRequirementRevision)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return ErrConflict
		}
		if _, err = tx.Exec(ctx, `UPDATE collaboration_review_receipts SET current_validity=$2 WHERE root_id=$1 AND current_validity=$3`, root.ID, ReviewStale, ReviewCurrent); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO collaboration_work_changes (root_id, command_id, source_kind, actor_user_id, target_session_id,
            expected_requirement_revision, applied_requirement_revision, content_digest, state, created_at, updated_at)
            VALUES ($1,$2,$3,$4,$5,$6,$7,$8,'applied',$9,$9)`,
			root.ID, in.CommandID, in.SourceKind, in.ActorUserID, in.TargetSessionID, in.ExpectedRequirementRevision, applied, in.ContentDigest, now); err != nil {
			return err
		}
		if err = insertNotice(ctx, tx, root.ID, "change:"+in.CommandID, "change", applied, now); err != nil {
			return err
		}
		if err = addEvent(ctx, tx, root.ID, "", "work.changed:"+in.CommandID, "work.changed", workChangedEvent{RequirementRevision: applied}, now); err != nil {
			return err
		}
		out, err = scanWorkChange(tx.QueryRow(ctx, `SELECT `+workChangeColumns+` FROM collaboration_work_changes WHERE root_id=$1 AND command_id=$2`, root.ID, in.CommandID))
		return err
	})
	return out, err
}

func (r *PostgresRepository) HandleWorkNotices(ctx context.Context, rootID string) error {
	return r.withTx(ctx, func(tx pgx.Tx) error {
		if _, err := getRoot(ctx, tx, rootID, " FOR UPDATE"); err != nil {
			return err
		}
		now, err := r.txNow(ctx, tx)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE collaboration_work_notices SET state='handled', updated_at=$2 WHERE root_id=$1 AND state='pending'`, rootID, now)
		return err
	})
}

func (r *PostgresRepository) RecordReview(ctx context.Context, in ReviewInput) (ReviewReceipt, error) {
	var out ReviewReceipt
	err := r.withTx(ctx, func(tx pgx.Tx) error {
		root, err := getRoot(ctx, tx, in.RootID, " FOR UPDATE")
		if err != nil {
			return err
		}
		existing, err := scanReview(tx.QueryRow(ctx, `SELECT `+reviewColumns+` FROM collaboration_review_receipts
            WHERE root_id=$1 AND delegation_id=$2 AND requirement_revision=$3 AND artifact_digest=$4`,
			in.RootID, in.DelegationID, in.RequirementRevision, in.ArtifactDigest))
		if err == nil {
			if existing.Conclusion != in.Conclusion || existing.Tested != in.Tested || existing.CommitSHA != in.CommitSHA {
				return ErrIdempotencyConflict
			}
			out = existing
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		now, err := r.txNow(ctx, tx)
		if err != nil {
			return err
		}
		validity := ReviewStale
		if in.RequirementRevision == root.RequirementRevision {
			validity = ReviewCurrent
			if _, err = tx.Exec(ctx, `UPDATE collaboration_review_receipts SET current_validity=$2 WHERE root_id=$1 AND current_validity=$3
                AND (requirement_revision <> $4 OR artifact_digest <> $5)`, root.ID, ReviewStale, ReviewCurrent, in.RequirementRevision, in.ArtifactDigest); err != nil {
				return err
			}
		}
		id, err := newID()
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO collaboration_review_receipts (id, root_id, delegation_id, requirement_revision, artifact_digest,
            commit_sha, conclusion, evidence_ref, tested, current_validity, created_at)
            VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
			id, root.ID, in.DelegationID, in.RequirementRevision, in.ArtifactDigest, in.CommitSHA, in.Conclusion, in.EvidenceRef, in.Tested, validity, now); err != nil {
			return err
		}
		out, err = scanReview(tx.QueryRow(ctx, `SELECT `+reviewColumns+` FROM collaboration_review_receipts WHERE id=$1`, id))
		return err
	})
	return out, err
}

func (r *PostgresRepository) RecordDelivery(ctx context.Context, in DeliveryInput) (DeliveryJudgment, error) {
	var out DeliveryJudgment
	err := r.withTx(ctx, func(tx pgx.Tx) error {
		root, err := getRoot(ctx, tx, in.RootID, " FOR UPDATE")
		if err != nil {
			return err
		}
		if root.State != RootActive {
			return ErrRootNotActive
		}
		if in.ExpectedRequirementRevision > 0 && in.ExpectedRequirementRevision != root.RequirementRevision {
			return ErrConflict
		}
		if in.ReviewReceiptID != "" {
			review, err := scanReview(tx.QueryRow(ctx, `SELECT `+reviewColumns+` FROM collaboration_review_receipts WHERE id=$1 AND root_id=$2`, in.ReviewReceiptID, root.ID))
			if errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("%w: review receipt is missing", ErrDeliveryRequired)
			}
			if err != nil {
				return err
			}
			if review.CurrentValidity != ReviewCurrent || review.RequirementRevision != root.RequirementRevision || review.ArtifactDigest != in.ArtifactDigest {
				return fmt.Errorf("%w: review is not current for this delivery", ErrDeliveryRequired)
			}
			if in.Tested && !review.Tested {
				return fmt.Errorf("%w: delivery claims tests that the review did not record", ErrDeliveryRequired)
			}
		} else if in.Tested {
			return fmt.Errorf("%w: delivery claims tests without a review receipt", ErrDeliveryRequired)
		}
		now, err := r.txNow(ctx, tx)
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO collaboration_deliveries (root_id, requirement_revision, artifact_digest, review_receipt_id, tested, evidence_note, created_at, updated_at)
            VALUES ($1,$2,$3,$4,$5,$6,$7,$7)
            ON CONFLICT (root_id) DO UPDATE SET requirement_revision=EXCLUDED.requirement_revision, artifact_digest=EXCLUDED.artifact_digest,
                review_receipt_id=EXCLUDED.review_receipt_id, tested=EXCLUDED.tested, evidence_note=EXCLUDED.evidence_note, updated_at=EXCLUDED.updated_at`,
			root.ID, root.RequirementRevision, in.ArtifactDigest, in.ReviewReceiptID, in.Tested, in.EvidenceNote, now); err != nil {
			return err
		}
		out = DeliveryJudgment{RootID: root.ID, RequirementRevision: root.RequirementRevision, ArtifactDigest: in.ArtifactDigest, ReviewReceiptID: in.ReviewReceiptID, Tested: in.Tested, EvidenceNote: in.EvidenceNote}
		return nil
	})
	return out, err
}

func (r *PostgresRepository) RetireMember(ctx context.Context, rootID, sessionID string, expectedSetRevision int64) (Participant, error) {
	var out Participant
	err := r.withTx(ctx, func(tx pgx.Tx) error {
		root, err := getRoot(ctx, tx, rootID, " FOR UPDATE")
		if err != nil {
			return err
		}
		if root.State != RootActive {
			return ErrRootNotActive
		}
		if root.ParticipantSetRevision != expectedSetRevision {
			return ErrConflict
		}
		current, err := scanParticipant(tx.QueryRow(ctx, `SELECT `+participantColumns+` FROM collaboration_participants WHERE root_id=$1 AND session_id=$2 FOR UPDATE`, rootID, sessionID))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if current.MembershipState == MembershipRetiring || current.MembershipState == MembershipRetired {
			out = current
			return nil
		}
		now, err := r.txNow(ctx, tx)
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE collaboration_participants SET membership_state=$3 WHERE root_id=$1 AND session_id=$2`, rootID, sessionID, MembershipRetiring); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE collaboration_roots SET participant_set_revision=participant_set_revision+1, revision=revision+1, updated_at=$2 WHERE id=$1`, rootID, now); err != nil {
			return err
		}
		out, err = scanParticipant(tx.QueryRow(ctx, `SELECT `+participantColumns+` FROM collaboration_participants WHERE root_id=$1 AND session_id=$2`, rootID, sessionID))
		return err
	})
	return out, err
}

func (r *PostgresRepository) CompleteReplacement(ctx context.Context, in ReplacementInput) (Participant, error) {
	var out Participant
	err := r.withTx(ctx, func(tx pgx.Tx) error {
		root, err := getRoot(ctx, tx, in.RootID, " FOR UPDATE")
		if err != nil {
			return err
		}
		if root.State != RootActive {
			return ErrRootNotActive
		}
		old, err := scanParticipant(tx.QueryRow(ctx, `SELECT `+participantColumns+` FROM collaboration_participants WHERE root_id=$1 AND session_id=$2 FOR UPDATE`, in.RootID, in.OldSessionID))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if old.AgentID != in.Replacement.AgentID || old.SessionID == in.Replacement.SessionID {
			return ErrTargetMismatch
		}
		if old.MembershipState == MembershipRetired {
			replay, err := scanParticipant(tx.QueryRow(ctx, `SELECT `+participantColumns+` FROM collaboration_participants WHERE root_id=$1 AND session_id=$2`, root.ID, in.Replacement.SessionID))
			if err != nil {
				return ErrIdempotencyConflict
			}
			if !replay.SameTarget(in.Replacement) {
				return ErrIdempotencyConflict
			}
			out = replay
			return nil
		}
		if root.ParticipantSetRevision != in.ExpectedSetRevision {
			return ErrConflict
		}
		if in.EnrollmentCommandID != "" {
			enrollment, err := scanEnrollment(tx.QueryRow(ctx, `SELECT `+enrollmentColumns+` FROM collaboration_enrollment_intents WHERE root_id=$1 AND command_id=$2 FOR UPDATE`, root.ID, in.EnrollmentCommandID))
			if err != nil {
				return err
			}
			p := in.Replacement
			if enrollment.State != EnrollmentPrepared || enrollment.ReplacementOf != old.SessionID || enrollment.SessionID != p.SessionID || enrollment.AgentID != p.AgentID || enrollment.ReleaseID != p.ReleaseID || enrollment.ReleaseDigest != p.ReleaseDigest || enrollment.ProfileDigest != p.ProfileDigest {
				return ErrTargetMismatch
			}
		}
		if old.MembershipState != MembershipRetiring {
			return ErrConflict
		}
		var running int
		if err = tx.QueryRow(ctx, `SELECT count(*) FROM collaboration_delegations WHERE root_id=$1 AND target_session_id=$2 AND slot_held`, in.RootID, in.OldSessionID).Scan(&running); err != nil {
			return err
		}
		if running > 0 {
			return fmt.Errorf("%w: retiring member still holds an execution slot", ErrConflict)
		}
		now, err := r.txNow(ctx, tx)
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE collaboration_participants SET membership_state=$3 WHERE root_id=$1 AND session_id=$2`, in.RootID, in.OldSessionID, MembershipRetired); err != nil {
			return err
		}
		replacement := in.Replacement
		replacement.MembershipState = MembershipActive
		replacement.BindingRevision = old.BindingRevision + 1
		if err = insertParticipant(ctx, tx, root.ID, replacement); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE collaboration_roots SET participant_set_revision=participant_set_revision+1, revision=revision+1, updated_at=$2 WHERE id=$1`, root.ID, now); err != nil {
			return err
		}
		if in.EnrollmentCommandID != "" {
			if _, err = tx.Exec(ctx, `UPDATE collaboration_enrollment_intents SET state='joined',set_revision=$3,updated_at=$4 WHERE root_id=$1 AND command_id=$2`, root.ID, in.EnrollmentCommandID, root.ParticipantSetRevision+1, now); err != nil {
				return err
			}
			if err = insertNotice(ctx, tx, root.ID, "enrollment:"+in.EnrollmentCommandID, "enrollment", root.RequirementRevision, now); err != nil {
				return err
			}
		}
		out, err = scanParticipant(tx.QueryRow(ctx, `SELECT `+participantColumns+` FROM collaboration_participants WHERE root_id=$1 AND session_id=$2`, root.ID, replacement.SessionID))
		return err
	})
	return out, err
}

func (r *PostgresRepository) SaveRoleProfile(ctx context.Context, in RoleUseProfile) (RoleUseProfile, error) {
	var out RoleUseProfile
	err := r.withTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, "role-profile:"+in.OwnerUserID+":"+in.WorkspaceID+":"+in.ProjectID+":"+in.AgentID+":"+in.EmployeeID); err != nil {
			return err
		}
		var current int64
		if err := tx.QueryRow(ctx, `SELECT COALESCE(MAX(revision), 0) FROM role_use_profiles
            WHERE owner_user_id=$1 AND workspace_id=$2 AND project_id=$3 AND agent_id=$4 AND employee_id=$5`,
			in.OwnerUserID, in.WorkspaceID, in.ProjectID, in.AgentID, in.EmployeeID).Scan(&current); err != nil {
			return err
		}
		if current != in.ExpectedRevision {
			return ErrIdempotencyConflict
		}
		revision := current + 1
		now, err := r.txNow(ctx, tx)
		if err != nil {
			return err
		}
		id, err := newID()
		if err != nil {
			return err
		}
		refs, err := json.Marshal(in.CapabilityRefs)
		if err != nil {
			return err
		}
		if in.CapabilityRefs == nil {
			refs = []byte("[]")
		}
		if _, err = tx.Exec(ctx, `INSERT INTO role_use_profiles (id, owner_user_id, organization_id, workspace_id, project_id, agent_id, release_id,
            revision, capability_digest, connection_ref, capability_refs, created_at, connection_revision, profile_digest, employee_id)
            VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11::jsonb,$12,$13,$14,$15)`,
			id, in.OwnerUserID, in.OrganizationID, in.WorkspaceID, in.ProjectID, in.AgentID, in.ReleaseID, revision, in.CapabilityDigest, in.ConnectionRef, refs, now, in.ConnectionRevision, in.ProfileDigest, in.EmployeeID); err != nil {
			return err
		}
		out, err = scanProfile(tx.QueryRow(ctx, `SELECT `+profileColumns+` FROM role_use_profiles WHERE id=$1`, id))
		return err
	})
	return out, err
}

func (r *PostgresRepository) ResolveRoleProfile(ctx context.Context, q ProfileQuery) (ProfileResolution, error) {
	if q.FrozenDigest != "" {
		profile, err := scanProfile(r.pool.QueryRow(ctx, `SELECT `+profileColumns+` FROM role_use_profiles WHERE owner_user_id=$1 AND workspace_id=$2 AND agent_id=$3 AND (profile_digest=$4 OR (profile_digest='' AND capability_digest=$4)) AND (project_id='' OR project_id=$5) AND employee_id=$6 ORDER BY (project_id=$5) DESC, revision ASC LIMIT 1`, q.OwnerUserID, q.WorkspaceID, q.AgentID, q.FrozenDigest, q.ProjectID, q.EmployeeID))
		if errors.Is(err, pgx.ErrNoRows) {
			return ProfileResolution{Status: "blocked", Source: "missing"}, nil
		}
		if err != nil {
			return ProfileResolution{}, err
		}
		return ProfileResolution{Status: "ready", Profile: profile, Source: "frozen"}, nil
	}
	if q.CapabilityDigest != "" {
		profile, err := scanProfile(r.pool.QueryRow(ctx, `SELECT `+profileColumns+` FROM role_use_profiles
            WHERE owner_user_id=$1 AND workspace_id=$2 AND agent_id=$3 AND capability_digest=$4 AND employee_id=$5 AND (project_id='' OR project_id=$6)
            ORDER BY (project_id=$6) DESC, revision ASC LIMIT 1`, q.OwnerUserID, q.WorkspaceID, q.AgentID, q.CapabilityDigest, q.EmployeeID, q.ProjectID))
		if errors.Is(err, pgx.ErrNoRows) {
			return ProfileResolution{Status: "blocked", Source: "missing"}, nil
		}
		if err != nil {
			return ProfileResolution{}, err
		}
		return ProfileResolution{Status: "ready", Profile: profile, Source: "frozen"}, nil
	}
	if q.ExplicitRevision > 0 {
		profile, err := scanProfile(r.pool.QueryRow(ctx, `SELECT `+profileColumns+` FROM role_use_profiles
            WHERE owner_user_id=$1 AND workspace_id=$2 AND agent_id=$3 AND revision=$4 AND employee_id=$5 AND (project_id='' OR project_id=$6) ORDER BY (project_id=$6) DESC LIMIT 1`, q.OwnerUserID, q.WorkspaceID, q.AgentID, q.ExplicitRevision, q.EmployeeID, q.ProjectID))
		if errors.Is(err, pgx.ErrNoRows) {
			return ProfileResolution{Status: "blocked", Source: "missing"}, nil
		}
		if err != nil {
			return ProfileResolution{}, err
		}
		return ProfileResolution{Status: "ready", Profile: profile, Source: "explicit"}, nil
	}
	projectID := q.ProjectID
	profile, err := scanProfile(r.pool.QueryRow(ctx, `SELECT `+profileColumns+` FROM role_use_profiles
        WHERE owner_user_id=$1 AND workspace_id=$2 AND project_id=$3 AND agent_id=$4 AND employee_id=$5
        ORDER BY revision DESC LIMIT 1`, q.OwnerUserID, q.WorkspaceID, projectID, q.AgentID, q.EmployeeID))
	if err == nil {
		source := "workspace"
		if projectID != "" {
			source = "project"
		}
		return ProfileResolution{Status: "ready", Profile: profile, Source: source}, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return ProfileResolution{}, err
	}
	if projectID != "" {
		profile, err = scanProfile(r.pool.QueryRow(ctx, `SELECT `+profileColumns+` FROM role_use_profiles
            WHERE owner_user_id=$1 AND workspace_id=$2 AND project_id='' AND agent_id=$3 AND employee_id=$4
            ORDER BY revision DESC LIMIT 1`, q.OwnerUserID, q.WorkspaceID, q.AgentID, q.EmployeeID))
		if err == nil {
			return ProfileResolution{Status: "ready", Profile: profile, Source: "workspace"}, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return ProfileResolution{}, err
		}
	}
	if q.ReleaseDefaultDigest == "" || q.EmployeeID != "" {
		return ProfileResolution{Status: "blocked", Source: "missing"}, nil
	}
	return ProfileResolution{Status: "ready", Source: "release-default", Profile: RoleUseProfile{OwnerUserID: q.OwnerUserID, WorkspaceID: q.WorkspaceID, AgentID: q.AgentID, CapabilityDigest: q.ReleaseDefaultDigest}}, nil
}

func (r *PostgresRepository) ResolveOwnerWork(ctx context.Context, q WorkRouteQuery) (Root, error) {
	if q.RootID != "" {
		root, err := r.GetRoot(ctx, q.RootID)
		if err != nil {
			return Root{}, err
		}
		if root.OwnerUserID != q.OwnerUserID {
			return Root{}, ErrForbidden
		}
		if root.WorkspaceID != q.WorkspaceID || root.ConversationID != q.ConversationID {
			return Root{}, ErrTargetMismatch
		}
		return root, nil
	}
	ids, err := scanIDs(ctx, r.pool, `SELECT id FROM collaboration_roots
        WHERE owner_user_id=$1 AND workspace_id=$2 AND conversation_id=$3 AND state='active' ORDER BY created_at, id`,
		q.OwnerUserID, q.WorkspaceID, q.ConversationID)
	if err != nil {
		return Root{}, err
	}
	switch len(ids) {
	case 0:
		return Root{}, ErrNotFound
	case 1:
		return r.GetRoot(ctx, ids[0])
	default:
		return Root{}, ErrAmbiguousWork
	}
}

func (r *PostgresRepository) ClaimBusinessReceipt(ctx context.Context, in BusinessReceiptInput) (BusinessReceipt, bool, error) {
	var out BusinessReceipt
	var replayed bool
	err := r.withTx(ctx, func(tx pgx.Tx) error {
		now, err := r.txNow(ctx, tx)
		if err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `INSERT INTO collaboration_business_receipts (connection_id, external_event_id, owner_user_id, root_id, command_digest, created_at)
            VALUES ($1,$2,$3,$4,$5,$6) ON CONFLICT DO NOTHING`, in.ConnectionID, in.ExternalEventID, in.OwnerUserID, in.RootID, in.CommandDigest, now)
		if err != nil {
			return err
		}
		out, err = scanBusiness(tx.QueryRow(ctx, `SELECT connection_id, external_event_id, owner_user_id, root_id, command_digest, created_at
            FROM collaboration_business_receipts WHERE connection_id=$1 AND external_event_id=$2`, in.ConnectionID, in.ExternalEventID))
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			replayed = true
			if out.CommandDigest != in.CommandDigest || out.OwnerUserID != in.OwnerUserID || out.RootID != in.RootID {
				return ErrIdempotencyConflict
			}
		}
		return nil
	})
	return out, replayed, err
}

func (r *PostgresRepository) SaveParticipation(ctx context.Context, in ChannelParticipation) (ChannelParticipation, error) {
	var out ChannelParticipation
	err := r.withTx(ctx, func(tx pgx.Tx) error {
		if _, err := getRoot(ctx, tx, in.RootID, " FOR UPDATE"); err != nil {
			return err
		}
		now, err := r.txNow(ctx, tx)
		if err != nil {
			return err
		}
		existing, err := scanParticipation(tx.QueryRow(ctx, `SELECT `+participationColumns+` FROM collaboration_channel_participations
            WHERE root_id=$1 AND connection_id=$2 AND external_chat_id=$3 AND external_thread_id=$4`,
			in.RootID, in.ConnectionID, in.ExternalChatID, in.ExternalThreadID))
		if err == nil {
			if in.BindingGeneration < existing.BindingGeneration {
				return ErrConflict
			}
			if _, err = tx.Exec(ctx, `UPDATE collaboration_channel_participations SET state=$5, binding_generation=$6, external_bot_id=$7, updated_at=$8
                WHERE id=$1 AND root_id=$2 AND connection_id=$3 AND external_chat_id=$4`,
				existing.ID, in.RootID, in.ConnectionID, in.ExternalChatID, in.State, in.BindingGeneration, in.ExternalBotID, now); err != nil {
				return err
			}
			out, err = scanParticipation(tx.QueryRow(ctx, `SELECT `+participationColumns+` FROM collaboration_channel_participations WHERE id=$1`, existing.ID))
			return err
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		id, err := newID()
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO collaboration_channel_participations (id, root_id, owner_user_id, provider, installation_key, connection_id,
            external_bot_id, external_chat_id, external_thread_id, binding_generation, state, created_at, updated_at)
            VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$12)`,
			id, in.RootID, in.OwnerUserID, in.Provider, in.InstallationKey, in.ConnectionID, in.ExternalBotID, in.ExternalChatID, in.ExternalThreadID, in.BindingGeneration, in.State, now); err != nil {
			return err
		}
		out, err = scanParticipation(tx.QueryRow(ctx, `SELECT `+participationColumns+` FROM collaboration_channel_participations WHERE id=$1`, id))
		return err
	})
	return out, err
}

func (r *PostgresRepository) ResolveChannelWork(ctx context.Context, q ChannelRouteQuery) (Root, error) {
	ids, err := scanIDs(ctx, r.pool, `SELECT p.root_id FROM collaboration_channel_participations p JOIN collaboration_roots r ON r.id=p.root_id
        WHERE p.owner_user_id=$1 AND p.provider=$2 AND p.installation_key=$3 AND p.connection_id=$4 AND p.external_chat_id=$5 AND p.external_thread_id=$6
        AND p.state='joined' AND r.state IN ('active','paused','cancelling')
        ORDER BY p.created_at, p.id`, q.OwnerUserID, q.Provider, q.InstallationKey, q.ConnectionID, q.ExternalChatID, q.ExternalThreadID)
	if err != nil {
		return Root{}, err
	}
	switch len(ids) {
	case 0:
		return Root{}, ErrNotFound
	case 1:
		root, err := r.GetRoot(ctx, ids[0])
		if err != nil {
			return Root{}, err
		}
		if root.OwnerUserID != q.OwnerUserID {
			return Root{}, ErrForbidden
		}
		return root, nil
	default:
		return Root{}, ErrAmbiguousWork
	}
}

func (r *PostgresRepository) ChannelBindingIdentity(ctx context.Context, root, connection, chat, thread string) (bot string, generation int64, err error) {
	err = r.pool.QueryRow(ctx, `SELECT external_bot_id,binding_generation FROM collaboration_channel_participations WHERE root_id=$1 AND connection_id=$2 AND external_chat_id=$3 AND external_thread_id=$4 AND state='joined'`, root, connection, chat, thread).Scan(&bot, &generation)
	return
}

const enrollmentColumns = `root_id, command_id, agent_id, release_id, release_digest, profile_digest, session_id, state, dispatch_state, set_revision, content_digest, reason, created_at, updated_at,replacement_of`

func scanEnrollment(row pgx.Row) (Enrollment, error) {
	var item Enrollment
	err := row.Scan(&item.RootID, &item.CommandID, &item.AgentID, &item.ReleaseID, &item.ReleaseDigest, &item.ProfileDigest, &item.SessionID,
		&item.State, &item.DispatchState, &item.SetRevision, &item.ContentDigest, &item.Reason, &item.CreatedAt, &item.UpdatedAt, &item.ReplacementOf)
	item.CreatedAt, item.UpdatedAt = item.CreatedAt.UTC(), item.UpdatedAt.UTC()
	return item, err
}

const workChangeColumns = `root_id, command_id, source_kind, actor_user_id, target_session_id, expected_requirement_revision, applied_requirement_revision, content_digest, state, created_at, updated_at`

func scanWorkChange(row pgx.Row) (WorkChange, error) {
	var item WorkChange
	err := row.Scan(&item.RootID, &item.CommandID, &item.SourceKind, &item.ActorUserID, &item.TargetSessionID, &item.ExpectedRequirementRevision,
		&item.AppliedRequirementRevision, &item.ContentDigest, &item.State, &item.CreatedAt, &item.UpdatedAt)
	return item, err
}

const reviewColumns = `id, root_id, delegation_id, requirement_revision, artifact_digest, commit_sha, conclusion, evidence_ref, tested, current_validity, created_at`

func scanReview(row pgx.Row) (ReviewReceipt, error) {
	var item ReviewReceipt
	err := row.Scan(&item.ID, &item.RootID, &item.DelegationID, &item.RequirementRevision, &item.ArtifactDigest, &item.CommitSHA, &item.Conclusion,
		&item.EvidenceRef, &item.Tested, &item.CurrentValidity, &item.CreatedAt)
	return item, err
}

const profileColumns = `id, owner_user_id, organization_id, workspace_id, project_id, agent_id, release_id, revision, capability_digest, connection_ref, capability_refs, created_at, connection_revision, profile_digest, employee_id`

func scanProfile(row pgx.Row) (RoleUseProfile, error) {
	var item RoleUseProfile
	var refs []byte
	err := row.Scan(&item.ID, &item.OwnerUserID, &item.OrganizationID, &item.WorkspaceID, &item.ProjectID, &item.AgentID, &item.ReleaseID,
		&item.Revision, &item.CapabilityDigest, &item.ConnectionRef, &refs, &item.CreatedAt, &item.ConnectionRevision, &item.ProfileDigest, &item.EmployeeID)
	if err != nil {
		return item, err
	}
	if len(refs) > 0 && string(refs) != "null" && json.Unmarshal(refs, &item.CapabilityRefs) != nil {
		return RoleUseProfile{}, ErrInvalid
	}
	return item, nil
}

func scanBusiness(row pgx.Row) (BusinessReceipt, error) {
	var item BusinessReceipt
	err := row.Scan(&item.ConnectionID, &item.ExternalEventID, &item.OwnerUserID, &item.RootID, &item.CommandDigest, &item.CreatedAt)
	return item, err
}

const participationColumns = `id, root_id, owner_user_id, provider, installation_key, connection_id, external_bot_id, external_chat_id, external_thread_id, binding_generation, state, created_at, updated_at`

func scanParticipation(row pgx.Row) (ChannelParticipation, error) {
	var item ChannelParticipation
	err := row.Scan(&item.ID, &item.RootID, &item.OwnerUserID, &item.Provider, &item.InstallationKey, &item.ConnectionID, &item.ExternalBotID,
		&item.ExternalChatID, &item.ExternalThreadID, &item.BindingGeneration, &item.State, &item.CreatedAt, &item.UpdatedAt)
	return item, err
}

// GroupShareRef 只读旧分享关联，供存量群 Root 校验原 Runner 消息；新分享不再写入。
func (r *PostgresRepository) GroupShareRef(ctx context.Context, groupRootID string) (conversationID, messageID, version, digest string, err error) {
	if !validID(groupRootID) {
		return "", "", "", "", ErrInvalid
	}
	rows, err := r.pool.Query(ctx, `SELECT target_conversation_id, content_ref, content_version, content_digest FROM collaboration_share_snapshots WHERE group_root_id=$1`, groupRootID)
	if err != nil {
		return "", "", "", "", err
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		count++
		if count > 1 {
			return "", "", "", "", ErrConflict
		}
		if err = rows.Scan(&conversationID, &messageID, &version, &digest); err != nil {
			return "", "", "", "", err
		}
	}
	if err = rows.Err(); err != nil {
		return "", "", "", "", err
	}
	if count == 0 {
		return "", "", "", "", nil
	}
	return conversationID, messageID, version, digest, nil
}

// HistoricalShareAuthorized 只核对存量 share_continuation Root 的旧授权事实。
// 新 Root 不再以分享准入；旧记录必须仍指向同一 owner、群受众、会话和 Root，且意图为 continue。
func (r *PostgresRepository) HistoricalShareAuthorized(ctx context.Context, root Root) (bool, error) {
	if root.Source != SourceShareContinuation || !validID(root.ID) || !validID(root.SourceTurnID) || !validID(root.OwnerUserID) || !validID(root.Audience.ID) || !validID(root.ConversationID) {
		return false, ErrInvalid
	}
	var authorized bool
	err := r.pool.QueryRow(ctx, `SELECT EXISTS (
		SELECT 1 FROM collaboration_share_snapshots
		WHERE id=$1 AND group_root_id=$2 AND owner_user_id=$3 AND target_audience_id=$4
		AND target_conversation_id=$5 AND intent='continue'
	)`, root.SourceTurnID, root.ID, root.OwnerUserID, root.Audience.ID, root.ConversationID).Scan(&authorized)
	return authorized, err
}

func (r *PostgresRepository) GetEnrollment(ctx context.Context, rootID, commandID string) (Enrollment, error) {
	if !validID(rootID) || !validID(commandID) {
		return Enrollment{}, ErrInvalid
	}
	item, err := scanEnrollment(r.pool.QueryRow(ctx, `SELECT `+enrollmentColumns+` FROM collaboration_enrollment_intents WHERE root_id=$1 AND command_id=$2`, rootID, commandID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Enrollment{}, ErrNotFound
	}
	return item, err
}

func (r *PostgresRepository) BlockEnrollment(ctx context.Context, rootID, commandID, reason string) error {
	if !validID(rootID) || !validID(commandID) || reason == "" {
		return ErrInvalid
	}
	return r.withTx(ctx, func(tx pgx.Tx) error {
		existing, err := scanEnrollment(tx.QueryRow(ctx, `SELECT `+enrollmentColumns+` FROM collaboration_enrollment_intents WHERE root_id=$1 AND command_id=$2 FOR UPDATE`, rootID, commandID))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if existing.State == EnrollmentBlocked {
			return nil
		}
		if existing.State != EnrollmentPreparing && existing.State != EnrollmentPrepared {
			return ErrConflict
		}
		now, err := r.txNow(ctx, tx)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE collaboration_enrollment_intents SET state=$3, dispatch_state=$4, reason=$5, updated_at=$6 WHERE root_id=$1 AND command_id=$2`, rootID, commandID, EnrollmentBlocked, DispatchRejected, reason, now)
		return err
	})
}

// GroupContext 只读旧版直接落 PG 的正文；无关联时返回空正文与摘要。
func (r *PostgresRepository) GroupContext(ctx context.Context, groupRootID string) (string, string, error) {
	rows, err := r.pool.Query(ctx, `SELECT content_text, content_digest FROM collaboration_share_snapshots WHERE group_root_id=$1`, groupRootID)
	if err != nil {
		return "", "", err
	}
	defer rows.Close()
	var text, digest string
	count := 0
	for rows.Next() {
		count++
		if count > 1 {
			return "", "", ErrConflict
		}
		if err = rows.Scan(&text, &digest); err != nil {
			return "", "", err
		}
	}
	return text, digest, rows.Err()
}

func (r *PostgresRepository) DeliveryArtifact(ctx context.Context, rootID string) (string, error) {
	var digest string
	err := r.pool.QueryRow(ctx, `SELECT artifact_digest FROM collaboration_deliveries WHERE root_id=$1`, rootID).Scan(&digest)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return digest, err
}

func (r *PostgresRepository) ListOpenEnrollments(ctx context.Context, limit int) ([]Enrollment, error) {
	if limit < 1 {
		return nil, ErrInvalid
	}
	rows, err := r.pool.Query(ctx, `SELECT `+enrollmentColumns+` FROM collaboration_enrollment_intents
        WHERE state IN ('preparing','prepared') OR (state='joined' AND dispatch_state='pending')
        ORDER BY updated_at, root_id, command_id LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Enrollment
	for rows.Next() {
		item, err := scanEnrollment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (r *PostgresRepository) NudgeOpenEnrollments(ctx context.Context, minAge time.Duration, limit int) (int, error) {
	if minAge <= 0 || limit < 1 {
		return 0, ErrInvalid
	}
	var nudged int
	err := r.withTx(ctx, func(tx pgx.Tx) error {
		now, err := r.txNow(ctx, tx)
		if err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT `+enrollmentColumns+` FROM collaboration_enrollment_intents
            WHERE (state IN ('preparing','prepared') OR (state='joined' AND dispatch_state='pending')) AND updated_at <= $1
            ORDER BY updated_at, root_id, command_id LIMIT $2 FOR UPDATE SKIP LOCKED`, now.Add(-minAge), limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		var items []Enrollment
		for rows.Next() {
			item, err := scanEnrollment(rows)
			if err != nil {
				return err
			}
			items = append(items, item)
		}
		if err = rows.Err(); err != nil {
			return err
		}
		rows.Close()
		for _, item := range items {
			if _, err = tx.Exec(ctx, `UPDATE collaboration_enrollment_intents SET updated_at=$3 WHERE root_id=$1 AND command_id=$2`, item.RootID, item.CommandID, now); err != nil {
				return err
			}
			if err = addEvent(ctx, tx, item.RootID, "", "enrollment.nudge:"+item.CommandID+":"+now.UTC().Format(time.RFC3339Nano), "enrollment.nudge", enrollmentEvent{AgentID: item.AgentID, State: item.State, DispatchState: item.DispatchState}, now); err != nil {
				return err
			}
			nudged++
		}
		return nil
	})
	return nudged, err
}

func insertNotice(ctx context.Context, tx pgx.Tx, rootID, commandID, kind string, requirement int64, now time.Time) error {
	_, err := tx.Exec(ctx, `INSERT INTO collaboration_work_notices (root_id, command_id, kind, state, requirement_revision, created_at, updated_at)
        VALUES ($1,$2,$3,'pending',$4,$5,$5) ON CONFLICT (root_id, command_id) DO NOTHING`, rootID, commandID, kind, requirement, now)
	return err
}

func (r *PostgresRepository) HandleWorkNoticesAtRevision(ctx context.Context, rootID string, revision int64) error {
	return r.withTx(ctx, func(tx pgx.Tx) error {
		root, err := getRoot(ctx, tx, rootID, " FOR UPDATE")
		if err != nil {
			return err
		}
		if root.RequirementRevision != revision || root.State != RootActive {
			return ErrConflict
		}
		_, err = tx.Exec(ctx, `UPDATE collaboration_work_notices SET state='handled' WHERE root_id=$1 AND state='pending'`, rootID)
		return err
	})
}

func (r *PostgresRepository) CurrentDelivery(ctx context.Context, rootID string) (DeliveryJudgment, error) {
	var value DeliveryJudgment
	err := r.pool.QueryRow(ctx, `SELECT root_id,requirement_revision,artifact_digest,review_receipt_id,tested,evidence_note FROM collaboration_deliveries WHERE root_id=$1`, rootID).Scan(&value.RootID, &value.RequirementRevision, &value.ArtifactDigest, &value.ReviewReceiptID, &value.Tested, &value.EvidenceNote)
	if errors.Is(err, pgx.ErrNoRows) {
		return value, ErrNotFound
	}
	return value, err
}

// RecordMemberHelp 使用原委派与 Root 锁，只保存摘要，正文随原生结果返回 Main。
func (r *PostgresRepository) RecordMemberHelp(ctx context.Context, rootID, delegationID, memberID, commandID, digest string) error {
	if !validID(commandID) || digest == "" {
		return ErrInvalid
	}
	return r.withTx(ctx, func(tx pgx.Tx) error {
		root, err := getRoot(ctx, tx, rootID, " FOR UPDATE")
		if err != nil {
			return err
		}
		if root.State != RootActive || root.ContractVersion != ContractFusionBot {
			return ErrRootNotActive
		}
		d, err := getDelegation(ctx, tx, delegationID, " FOR UPDATE")
		if err != nil {
			return err
		}
		if d.RootID != root.ID || d.TargetSessionID != memberID || !d.SlotHeld {
			return ErrTargetMismatch
		}
		key := "help:" + delegationID + ":" + commandID
		var existing string
		err = tx.QueryRow(ctx, `SELECT content_digest FROM collaboration_work_notices WHERE root_id=$1 AND command_id=$2`, root.ID, key).Scan(&existing)
		if err == nil {
			if existing != digest {
				return ErrIdempotencyConflict
			}
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		now, err := r.txNow(ctx, tx)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO collaboration_work_notices(root_id,command_id,kind,state,requirement_revision,created_at,updated_at,content_digest) VALUES($1,$2,'help','pending',$3,$4,$4,$5)`, root.ID, key, root.RequirementRevision, now, digest)
		return err
	})
}
