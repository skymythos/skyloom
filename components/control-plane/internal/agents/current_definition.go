package agentsservice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library/mcpassetpolicy"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/jackc/pgx/v5"
)

type currentDefinitionStore interface {
	SaveCurrentDefinition(context.Context, automation.Revision, uint64) (automation.Definition, error)
}

// SaveCurrentFlow 在内容 CAS 中保存可运行快照；无需单独发布，原有 Run 的精确版本不变。
func (s *Service) SaveCurrentFlow(ctx context.Context, p iam.Principal, def automation.Definition, expected uint64, conversionSource ...string) (FlowRecord, error) {
	revision, err := s.currentRevision(ctx, p, def, expected, conversionDigest(conversionSource))
	if err != nil {
		return FlowRecord{}, err
	}
	store, ok := s.Store.(currentDefinitionStore)
	if !ok {
		return FlowRecord{}, ErrUnavailable
	}
	saved, err := store.SaveCurrentDefinition(ctx, revision, expected)
	if err != nil {
		return FlowRecord{}, err
	}
	if err = s.syncFlowTrigger(ctx, p, revision); err != nil {
		return FlowRecord{}, err
	}
	if revision.AuthorDefinition != nil {
		saved = *revision.AuthorDefinition
	}
	current := saved.Revision
	record := FlowRecord{Definition: saved, PublishedRevision: &current}
	if s.Lifecycle != nil {
		state, readErr := s.Lifecycle.GetFlow(ctx, saved.WorkspaceID, saved.ID)
		if readErr != nil {
			return FlowRecord{}, readErr
		}
		record.Paused = state.Paused
	}
	return record, nil
}

func (s *Service) currentRevision(ctx context.Context, p iam.Principal, def automation.Definition, expected uint64, sourceDigest string) (automation.Revision, error) {
	if !allowed(p, def.WorkspaceID, true) {
		return automation.Revision{}, ErrForbidden
	}
	if err := s.validateAuthoringVersion(def); err != nil {
		return automation.Revision{}, err
	}
	def, err := s.conversionDefinition(ctx, def, expected, sourceDigest, false)
	if err != nil {
		return automation.Revision{}, err
	}
	if err := validateDraft(def); err != nil {
		return automation.Revision{}, err
	}
	if err := s.checkManagedConversion(ctx, p, def); err != nil {
		return automation.Revision{}, err
	}
	if def.AuthoringVersion == 0 {
		if err := s.checkAuthoringAssignments(ctx, p, def); err != nil {
			return automation.Revision{}, err
		}
	}
	def.RunAs, def.UpdatedBy, def.Revision, def.UpdatedAt = p.SubjectID, p.SubjectID, expected+1, time.Now().UTC()
	createdBy, err := s.resolveCreatedBy(ctx, def, expected, p.SubjectID)
	if err != nil {
		return automation.Revision{}, err
	}
	def.CreatedBy = createdBy
	def = clearAgentExecution(def)
	def.Notifications = cloneNotificationRules(def.Notifications)
	if err := s.checkFlowTrigger(ctx, def); err != nil {
		return automation.Revision{}, err
	}
	revision, err := s.Check(ctx, p, def)
	if err != nil {
		return automation.Revision{}, err
	}
	revision.PublishedAt = time.Now().UTC()
	return revision, nil
}

// SaveCurrentDefinition 将定义和运行快照在同一事务内保存。
func (s PostgresStore) SaveCurrentDefinition(ctx context.Context, revision automation.Revision, expected uint64) (automation.Definition, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return automation.Definition{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	def := revision.AuthorView().Definition
	if def.Revision != expected+1 {
		return automation.Definition{}, ErrConflict
	}
	if err = lockManagedAgentReferences(ctx, tx, def); err != nil {
		return automation.Definition{}, err
	}
	if err = saveCurrentBody(ctx, tx, def, expected); err != nil {
		return automation.Definition{}, err
	}
	if err = checkConversionLocked(ctx, tx, def); err != nil {
		return automation.Definition{}, err
	}
	if err = insertFrozenRevision(ctx, tx, revision); err != nil {
		return automation.Definition{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return automation.Definition{}, err
	}
	return def, nil
}

func insertFrozenRevision(ctx context.Context, tx pgx.Tx, revision automation.Revision) error {
	raw, err := json.Marshal(revision)
	if err != nil {
		return err
	}
	def := revision.Definition
	_, err = tx.Exec(ctx, `INSERT INTO cowork_dag_revisions(workspace_id,definition_id,revision,digest,body) VALUES($1,$2,$3,$4,$5)`,
		def.WorkspaceID, def.ID, def.Revision, revision.Digest, raw)
	return err
}

func saveCurrentBody(ctx context.Context, tx pgx.Tx, def automation.Definition, expected uint64) error {
	if expected != 0 && def.AuthoringVersion == automation.ManagedAgentAuthoring {
		if err := archiveLegacyDraft(ctx, tx, def, expected); err != nil {
			return err
		}
	}
	raw, err := json.Marshal(def)
	if err != nil {
		return err
	}
	query := `INSERT INTO cowork_dag_definitions(workspace_id,id,revision,body) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`
	args := []any{def.WorkspaceID, def.ID, def.Revision, raw}
	if expected != 0 {
		query = `UPDATE cowork_dag_definitions SET revision=$3,body=$4 WHERE workspace_id=$1 AND id=$2 AND revision=$5 AND deleted_at IS NULL`
		args = append(args, expected)
	}
	result, err := tx.Exec(ctx, query, args...)
	if err != nil {
		return err
	}
	if result.RowsAffected() != 1 {
		return ErrConflict
	}
	return nil
}

// Check compiles an unsaved graph and resolves only the caller's capabilities.
func (s *Service) Check(ctx context.Context, p iam.Principal, def automation.Definition) (automation.Revision, error) {
	if !allowed(p, def.WorkspaceID, true) {
		return automation.Revision{}, ErrForbidden
	}
	if err := s.validateAuthoringVersion(def); err != nil {
		return automation.Revision{}, err
	}
	return s.compileDefinition(ctx, p, def)
}

func (s *Service) compileDefinition(ctx context.Context, p iam.Principal, def automation.Definition) (automation.Revision, error) {
	def.RunAs = p.SubjectID
	if def.Revision == 0 {
		def.Revision = 1
	}
	author := def
	var resolved automation.Definition
	var resolveErr error
	if def.AuthoringVersion == automation.ManagedAgentAuthoring {
		resolved, resolveErr = s.resolveManagedAuthoring(ctx, p, def)
	} else {
		resolved, resolveErr = s.resolveHubAgents(ctx, p, def)
	}
	if resolveErr != nil {
		return automation.Revision{}, resolveErr
	}
	locks, err := s.checkedDefinitionLocks(ctx, p, resolved)
	if err != nil {
		return automation.Revision{}, err
	}
	var revision automation.Revision
	if def.AuthoringVersion == automation.ManagedAgentAuthoring {
		revision, err = automation.FreezeManaged(resolved, author, locks)
	} else {
		revision, err = automation.Freeze(resolved, locks)
	}
	if err != nil {
		return automation.Revision{}, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	return revision, nil
}

func (s *Service) checkedDefinitionLocks(ctx context.Context, p iam.Principal, def automation.Definition) ([]automation.Capability, error) {
	if _, err := automation.ValidateGraph(def.Graph); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	if s.Resolve == nil {
		return nil, ErrUnavailable
	}
	if err := requireEnvironment(nodesUsing(def, "")); err != nil {
		return nil, err
	}
	if err := s.checkEnvironmentScope(ctx, p, def); err != nil {
		return nil, err
	}
	if err := s.validateDeliverTo(ctx, def); err != nil {
		return nil, err
	}
	locks, err := s.checkLocks(ctx, p, def)
	if err != nil {
		return nil, err
	}
	if err := s.checkDefinitionRuntime(ctx, p, def); err != nil {
		return nil, err
	}
	return locks, nil
}

func (s *Service) checkDefinitionRuntime(ctx context.Context, p iam.Principal, def automation.Definition) error {
	for _, id := range automation.EnvironmentIDs(def) {
		if err := s.checkEnvironmentConfiguration(ctx, p, def.WorkspaceID, id, nodesUsing(def, id)); err != nil {
			return err
		}
	}
	if _, err := s.notificationSnapshots(ctx, p, def); err != nil {
		return err
	}
	return s.checkBudget(ctx, def)
}

type managedImageSelection struct{ digest, template string }

func compileManagedNodes(author automation.Definition, specs map[string]PublishedAgentSpec) (automation.Definition, error) {
	def := author
	def.Graph.WorkNodes = slices.Clone(author.Graph.WorkNodes)
	var imageSelection managedImageSelection
	var imageNode string
	for i, node := range def.Graph.WorkNodes {
		compiled, err := compileManagedNode(def, node, specs[node.ID])
		if err != nil {
			return automation.Definition{}, err
		}
		image := managedImageSelection{digest: compiled.ManagedImageDigest, template: compiled.ManagedImageTemplateID}
		if image != (managedImageSelection{}) {
			if imageNode != "" && image != imageSelection {
				return automation.Definition{}, refuse("managed_agent_image_conflict", node.ID, "node="+imageNode)
			}
			imageSelection, imageNode = image, node.ID
		}
		def.Graph.WorkNodes[i] = compiled
	}
	return def, nil
}

func compileManagedNode(def automation.Definition, node automation.Node, spec PublishedAgentSpec) (automation.Node, error) {
	if spec.Model == "" || spec.RuntimeID == "" || spec.Protocol == "" || spec.ExecutionDigest == "" {
		return automation.Node{}, managedRefusal("managed_agent_not_usable", node.ID, ErrInvalid)
	}
	node.RolePrompt, node.Prompt = spec.RolePrompt, node.Task
	node.Model, node.RuntimeID, node.ModelMode = spec.Model, spec.RuntimeID, "fixed"
	node.ExecutionDigest, node.ManagedImageDigest = spec.ExecutionDigest, spec.ImageDigest
	node.ManagedImageTemplateID, node.ManagedProtocol = spec.ImageTemplateID, spec.Protocol
	node.AgentCapabilities = slices.Clone(spec.Capabilities)
	for _, capability := range spec.Capabilities {
		node.Capabilities = append(node.Capabilities, capability.Ref)
	}
	node.MCPAllowedTools = cloneMCPAllowedTools(spec.MCPAllowedTools)
	node.MCPToolPolicies = mcpassetpolicy.CloneBindings(spec.MCPToolPolicies)
	if automation.EffectiveEnvironmentID(def, node) == "" {
		node.EnvironmentID = spec.EnvironmentID
	}
	if spec.RequireEnvironment && automation.EffectiveEnvironmentID(def, node) == "" {
		return automation.Node{}, refuse(CodeEnvironmentRequired, node.ID, "")
	}
	return node, nil
}

func (s *Service) resolveManagedAuthoring(ctx context.Context, p iam.Principal, author automation.Definition) (automation.Definition, error) {
	if err := validateManagedAuthoring(author, true); err != nil {
		return automation.Definition{}, err
	}
	prior, err := s.publishedLocks(ctx, author)
	if err != nil {
		return automation.Definition{}, err
	}
	specs, err := s.resolveManagedBindings(ctx, p, author, prior)
	if err != nil {
		return automation.Definition{}, err
	}
	return compileManagedNodes(author, specs)
}

func (s *Service) verifyManagedPlan(ctx context.Context, p iam.Principal, revision automation.Revision) error {
	prior := make(map[string]automation.ManagedAgentReference, len(revision.Definition.Graph.WorkNodes))
	for _, node := range revision.Definition.Graph.WorkNodes {
		prior[node.ID] = *node.ManagedAgentRef
	}
	specs, err := s.resolveManagedBindings(ctx, p, *revision.AuthorDefinition, prior)
	if err != nil {
		return err
	}
	frozen, err := compileManagedNodes(*revision.AuthorDefinition, specs)
	if err != nil {
		return err
	}
	if err = s.checkEnvironmentScope(ctx, p, frozen); err != nil {
		return err
	}
	locks, err := s.checkLocks(ctx, p, frozen)
	if err != nil {
		return err
	}
	checked, err := automation.FreezeManaged(frozen, *revision.AuthorDefinition, locks)
	if err != nil || checked.Digest != revision.Digest {
		return fmt.Errorf("%w: managed agent execution snapshot changed", ErrConflict)
	}
	return nil
}

const conversionArchiveSchema = `CREATE TABLE IF NOT EXISTS cowork_dag_draft_archive(
	workspace_id text NOT NULL, definition_id text NOT NULL, revision bigint NOT NULL, body jsonb NOT NULL,
	PRIMARY KEY(workspace_id,definition_id,revision));`

func archiveLegacyDraft(ctx context.Context, tx pgx.Tx, def automation.Definition, expected uint64) error {
	_, err := tx.Exec(ctx, `INSERT INTO cowork_dag_draft_archive(workspace_id,definition_id,revision,body)
		SELECT workspace_id,id,revision,body FROM cowork_dag_definitions
		WHERE workspace_id=$1 AND id=$2 AND revision=$3 AND deleted_at IS NULL AND (body->>'authoringVersion') IS NULL
		ON CONFLICT DO NOTHING`, def.WorkspaceID, def.ID, expected)
	return err
}

func (s PostgresStore) GetArchivedDraft(ctx context.Context, workspace, id string, sourceRevision uint64) (automation.Definition, error) {
	return getArchivedDraft(ctx, s.Pool, workspace, id, sourceRevision)
}

func getArchivedDraft(ctx context.Context, db rowQuerier, workspace, id string, sourceRevision uint64) (automation.Definition, error) {
	return readJSON[automation.Definition](db.QueryRow(ctx, `SELECT body FROM cowork_dag_draft_archive WHERE workspace_id=$1 AND definition_id=$2 AND revision=$3`, workspace, id, sourceRevision))
}

func (s PostgresStore) restoreArchivedDraft(ctx context.Context, q flowRestoreRequest, draft automation.Definition) (automation.Definition, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return automation.Definition{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var current uint64
	err = tx.QueryRow(ctx, `SELECT revision FROM cowork_dag_definitions
		WHERE workspace_id=$1 AND id=$2 AND deleted_at IS NULL FOR UPDATE`, q.workspace, q.definition).Scan(&current)
	if errors.Is(err, pgx.ErrNoRows) {
		return automation.Definition{}, ErrNotFound
	}
	if err != nil {
		return automation.Definition{}, err
	}
	restored, found, err := restoreReceiptVersion(ctx, tx, q)
	if err != nil {
		return automation.Definition{}, err
	}
	if found {
		return getArchivedDraft(ctx, tx, q.workspace, q.definition, restored)
	}
	if current != q.expected {
		return automation.Definition{}, ErrConflict
	}
	draft.Revision, draft.UpdatedAt, draft.UpdatedBy = current+1, time.Now().UTC(), q.actor
	if err := writeRestoredDraft(ctx, tx, q, draft); err != nil {
		return automation.Definition{}, err
	}
	return draft, tx.Commit(ctx)
}

func writeRestoredDraft(ctx context.Context, tx pgx.Tx, q flowRestoreRequest, draft automation.Definition) error {
	if err := saveCurrentBody(ctx, tx, draft, q.expected); err != nil {
		return err
	}
	if err := archiveLegacyDraft(ctx, tx, draft, draft.Revision); err != nil {
		return err
	}
	return saveRestoreReceipt(ctx, tx, q, draft.Revision)
}

func conversionDigest(values []string) string {
	if len(values) == 1 {
		return values[0]
	}
	return ""
}

func checkConversionLocked(ctx context.Context, tx pgx.Tx, def automation.Definition) error {
	if def.AuthoringVersion != automation.ManagedAgentAuthoring {
		return nil
	}
	prior, err := latestFlowRevisionInTx(ctx, tx, def.WorkspaceID, def.ID)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if prior.Schema != automation.Version {
		return nil
	}
	return checkManualCutoverLocked(ctx, tx, prior.Definition, def.RunAs)
}

func latestFlowRevisionInTx(ctx context.Context, tx pgx.Tx, workspace, definition string) (automation.Revision, error) {
	return readJSON[automation.Revision](tx.QueryRow(ctx, `SELECT body FROM cowork_dag_revisions
		WHERE workspace_id=$1 AND definition_id=$2 ORDER BY revision DESC LIMIT 1`, workspace, definition))
}

func checkManualCutoverLocked(ctx context.Context, tx pgx.Tx, prior automation.Definition, actor string) error {
	if prior.RunAs != actor {
		return ErrForbidden
	}
	if !manualFlowTrigger(prior) {
		return managedRefusal("managed_agent_conversion_requires_route_cutover", "", ErrConflict)
	}
	found, err := hasAutomaticFlowRoutes(ctx, tx, prior.WorkspaceID, prior.ID)
	if err != nil {
		return err
	}
	if found {
		return managedRefusal("managed_agent_conversion_requires_route_cutover", "", ErrConflict)
	}
	return nil
}
