package agentconversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentconversation/threadpolicy"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentconversation/threadwait"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func (s *Store) recordThreadDelivery(ctx context.Context, tx *sql.Tx, t api.Turn, text string) error {
	th, err := s.thread(ctx, tx, t.WorkspaceID, t.ConversationID)
	if errors.Is(err, ErrNotFound) || err == nil && th.Kind == "discussion" {
		return nil
	}
	if err != nil {
		return err
	}
	observed, err := turnVerificationEvidence(ctx, tx, t)
	if err != nil {
		return err
	}
	d := api.DeliveryRevision{ID: "delivery-" + t.ID, ThreadID: th.ID, TurnID: t.ID, WorkItemID: t.WorkItemID, RequirementsRevision: t.RequirementsRevision, ExecutionGeneration: t.ExecutionGeneration, ExecutionStatus: t.Status, CreatedAt: time.Now().UTC(), Verification: initialDeliveryVerification(th, t, observed)}
	d.EvidenceSource = "runner_turn"
	d.OutputRef, d.OutputDigest, err = threadMessageOutput(ctx, tx, t)
	if err != nil {
		return err
	}
	if t.Status == "succeeded" {
		d.Summary = threadDeliverySummary(text)
	}
	if d.OutputRef == "" {
		d.MissingEvidence = append(d.MissingEvidence, "final_output")
	}
	if len(th.Repositories) > 0 {
		d.MissingEvidence = append(d.MissingEvidence, "repository_snapshot")
	} else {
		noChanges := false
		d.HasRepositoryChanges = &noChanges
	}
	d.Digest = digest(d)
	_, err = tx.ExecContext(ctx, `INSERT INTO project_thread_deliveries(id,thread,document) VALUES(?,?,?) ON CONFLICT(id) DO NOTHING`, d.ID, th.ID, encode(d))
	return err
}

func initialDeliveryVerification(th api.Thread, t api.Turn, observed []api.DeliveryVerification) []api.DeliveryVerification {
	exec := api.DeliveryVerification{Name: "execution", Status: deliveryExecutionResult(t.Status), EvidenceRef: "turn:" + t.ID}
	if len(observed) > 0 {
		out := make([]api.DeliveryVerification, 0, len(observed)+1)
		out = append(out, observed...)
		return append(out, exec)
	}
	if len(th.Repositories) == 0 {
		return []api.DeliveryVerification{exec}
	}
	return []api.DeliveryVerification{{Name: "tests", Status: "not_run"}, exec}
}

func threadMessageOutput(ctx context.Context, tx *sql.Tx, turn api.Turn) (string, string, error) {
	if turn.Status != "succeeded" {
		return "", "", nil
	}
	var raw []byte
	err := tx.QueryRowContext(ctx, `SELECT document FROM messages WHERE conversation=? AND json_extract(document,'$.turnId')=? AND json_extract(document,'$.role')='assistant' ORDER BY ordinal DESC,id DESC LIMIT 1`, turn.ConversationID, turn.ID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", nil
	}
	if err != nil {
		return "", "", err
	}
	var message api.Message
	if err = json.Unmarshal(raw, &message); err != nil {
		return "", "", err
	}
	outputDigest := messageOutputDigest(message)
	if outputDigest == "" {
		return "", "", nil
	}
	return "message:" + message.ID, outputDigest, nil
}

func messageOutputDigest(message api.Message) string {
	if message.Content != nil && len(message.Content) == 0 || message.Text == "" && len(message.Content) == 0 {
		return ""
	}
	for _, part := range message.Content {
		if part.Type == "ui" {
			return digest(message.Content)
		}
	}
	return digest(message.Text)
}
func deliveryExecutionResult(status string) string {
	if status == "succeeded" {
		return "passed"
	}
	return "failed"
}

func threadDelivery(ctx context.Context, q queryer, th api.Thread, id string) (api.DeliveryRevision, error) {
	var raw []byte
	query := `SELECT document FROM project_thread_deliveries WHERE thread=?`
	args := []any{th.ID}
	if id != "" {
		query += ` AND id=?`
		args = append(args, id)
	}
	query += ` ORDER BY rowid DESC LIMIT 1`
	err := q.QueryRowContext(ctx, query, args...).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return api.DeliveryRevision{}, ErrNotFound
	}
	if err != nil {
		return api.DeliveryRevision{}, err
	}
	var d api.DeliveryRevision
	if json.Unmarshal(raw, &d) != nil {
		return d, ErrInvalid
	}
	return d, nil
}
func (s *Store) getThreadDelivery(ctx context.Context, q api.Request) (api.DeliveryRevision, error) {
	th, err := s.requestedThread(ctx, s.db, q)
	if err != nil {
		return api.DeliveryRevision{}, err
	}
	var in struct {
		DeliveryID string `json:"deliveryId"`
	}
	if len(q.Value) > 0 && json.Unmarshal(q.Value, &in) != nil {
		return api.DeliveryRevision{}, ErrInvalid
	}
	return threadDelivery(ctx, s.db, th, in.DeliveryID)
}
func validDeliveryReview(ctx context.Context, tx *sql.Tx, th api.Thread, in api.ThreadReview) error {
	if in.DeliveryID == "" || in.DeliveryDigest == "" || (in.Status == api.ThreadReviewRejected && strings.TrimSpace(in.Note) == "") {
		return ErrInvalid
	}
	d, err := threadDelivery(ctx, tx, th, in.DeliveryID)
	if err != nil {
		return err
	}
	if !matchingDeliveryReview(d, th, in) {
		return ErrConflict
	}
	if err = validateCurrentDelivery(ctx, tx, th, d, in); err != nil {
		return err
	}
	return nil
}

func recordDeliveryReview(ctx context.Context, tx *sql.Tx, th api.Thread, in api.ThreadReview) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO project_thread_reviews(id,thread,document) VALUES(?,?,?)`, "review-"+digest([]any{th.ID, th.Revision, in}), th.ID, encode(in))
	return err
}

func threadRequiredSettled(ctx context.Context, q queryer, th api.Thread) error {
	turns, err := threadGenerationTurns(ctx, q, th)
	if err != nil {
		return err
	}
	queued, running, failed, cancelled := threadTurnCounts(turns)
	if len(turns) == 0 || queued+running+failed+cancelled+unknownThreadTurns(turns) > 0 {
		return ErrConflict
	}
	if turns[len(turns)-1].Status == "yielded" {
		return ErrActive
	}
	openWait, err := threadwait.HasOpenForGenerationTx(ctx, q, th.ID, th.ExecutionGeneration)
	if err != nil {
		return err
	}
	if openWait {
		return ErrActive
	}
	o := &api.ThreadOverview{}
	if err = applyThreadWait(ctx, q, th, o); err != nil {
		return err
	}
	if o.ExecutionState != "" {
		return ErrActive
	}
	return nil
}

func matchingDeliveryReview(d api.DeliveryRevision, th api.Thread, in api.ThreadReview) bool {
	return d.Digest == in.DeliveryDigest && d.ExecutionGeneration == th.ExecutionGeneration && in.ExecutionGeneration == th.ExecutionGeneration && d.RequirementsRevision == th.RequirementsRevision && in.RequirementsRevision == th.RequirementsRevision
}

func validateCurrentDelivery(ctx context.Context, tx *sql.Tx, th api.Thread, d api.DeliveryRevision, in api.ThreadReview) error {
	latest, err := threadDelivery(ctx, tx, th, "")
	if err != nil {
		return err
	}
	if latest.ID != d.ID || latest.Digest != d.Digest {
		return ErrConflict
	}
	if in.Status == api.ThreadReviewAccepted && in.Source == "agent_tool" && deliveryRequiresUserReview(th, d) {
		return ErrForbidden
	}
	if in.Status == api.ThreadReviewAccepted && (d.ExecutionStatus != "succeeded" || len(d.MissingEvidence) > 0) {
		return ErrConflict
	}
	if in.Status == api.ThreadReviewAccepted {
		if err = threadRequiredSettled(ctx, tx, th); err != nil {
			return err
		}
	}
	return nil
}

func deliveryRequiresUserReview(th api.Thread, d api.DeliveryRevision) bool {
	if d.HasRepositoryChanges != nil {
		return *d.HasRepositoryChanges
	}
	return len(th.Repositories) > 0
}

func turnVerificationEvidence(ctx context.Context, tx *sql.Tx, t api.Turn) (_ []api.DeliveryVerification, err error) {
	rows, err := tx.QueryContext(ctx, `SELECT document FROM events WHERE turn=? AND json_extract(document,'$.type')='agent.acp' AND json_extract(document,'$.data.kind')='tool' ORDER BY sequence`, t.ID)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	records := map[string]*threadpolicy.ObservedTool{}
	order := make([]string, 0, 16)
	for rows.Next() {
		var raw []byte
		if err = rows.Scan(&raw); err != nil {
			return nil, err
		}
		var envelope api.Event
		if json.Unmarshal(raw, &envelope) != nil {
			continue
		}
		var ev native.Event
		if json.Unmarshal(envelope.Data, &ev) != nil || ev.ToolID == "" {
			continue
		}
		rec, exists := records[ev.ToolID]
		if !exists {
			rec = &threadpolicy.ObservedTool{ToolID: ev.ToolID}
			records[ev.ToolID] = rec
			order = append(order, ev.ToolID)
		}
		threadpolicy.MergeObservedToolEvent(rec, ev)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	return threadpolicy.SummarizeVerifications(t.ID, records, order), nil
}

func consecutiveNoDiffDelivery(ctx context.Context, q queryer, th api.Thread, deliveryID string) (_ bool, err error) {
	current, err := threadDelivery(ctx, q, th, deliveryID)
	if err != nil {
		return false, err
	}
	if !capturedRepositoryDelivery(current) {
		return false, nil
	}
	rows, err := q.QueryContext(ctx, `SELECT document FROM project_thread_deliveries WHERE thread=? ORDER BY rowid DESC`, th.ID)
	if err != nil {
		return false, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	curFP := deliveryRepositoryFingerprint(current.Repositories)
	for rows.Next() {
		var raw []byte
		if err = rows.Scan(&raw); err != nil {
			return false, err
		}
		var candidate api.DeliveryRevision
		if json.Unmarshal(raw, &candidate) != nil {
			return false, ErrInvalid
		}
		if candidate.ID == current.ID || candidate.ExecutionGeneration >= current.ExecutionGeneration || !capturedRepositoryDelivery(candidate) {
			continue
		}
		return deliveryRepositoryFingerprint(candidate.Repositories) == curFP, nil
	}
	return false, rows.Err()
}

func capturedRepositoryDelivery(d api.DeliveryRevision) bool {
	return len(d.Repositories) > 0 && !slices.Contains(d.MissingEvidence, "repository_snapshot")
}

func deliveryRepositoryFingerprint(repos []api.ThreadRepository) string {
	type repoKey struct {
		Path          string `json:"path"`
		Head          string `json:"head"`
		DiffDigest    string `json:"diffDigest"`
		ContentDigest string `json:"contentDigest"`
	}
	keys := make([]repoKey, 0, len(repos))
	for _, r := range repos {
		keys = append(keys, repoKey{Path: r.Path, Head: r.Head, DiffDigest: r.DiffDigest, ContentDigest: r.ContentDigest})
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i].Path < keys[j].Path })
	return digest(keys)
}
