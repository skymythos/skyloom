package agentsservice

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/jackc/pgx/v5"
)

// Assignment 是一次节点雇佣分配命令，不创建长期员工实体。
type Assignment struct {
	WorkspaceID      string                    `json:"workspaceId"`
	DefinitionID     string                    `json:"definitionId"`
	NodeID           string                    `json:"nodeId"`
	AgentRef         automation.AgentReference `json:"agentRef"`
	ExpectedRevision uint64                    `json:"expectedRevision"`
}

type assignmentStore interface {
	AssignAgent(context.Context, string, string, string, automation.Definition, uint64) (automation.Definition, error)
}

// AssignHubAgent 只接受 Employee 新分配；旧发布仍可读取和执行，不再作为新分配来源。
// 当前授权通过后，以幂等键原子保存节点绑定与命令回执。
func (s *Service) AssignHubAgent(ctx context.Context, p iam.Principal, key string, q Assignment) (automation.Definition, error) {
	if !allowed(p, q.WorkspaceID, true) {
		return automation.Definition{}, ErrForbidden
	}
	if s.requiresManagedAuthoring() {
		return automation.Definition{}, managedRefusal("managed_agent_conversion_required", q.NodeID, ErrInvalid)
	}
	if key == "" || len(key) > 200 || q.AgentRef.EmployeeID == "" || !validAgentReference(&q.AgentRef) {
		return automation.Definition{}, ErrInvalid
	}
	if s.Agents == nil {
		return automation.Definition{}, ErrUnavailable
	}
	if _, err := s.Agents.Resolve(ctx, p, q.WorkspaceID, q.AgentRef, ""); err != nil {
		return automation.Definition{}, err
	}
	store, ok := s.Store.(assignmentStore)
	if !ok {
		return automation.Definition{}, ErrUnavailable
	}
	def, err := s.Store.GetDefinition(ctx, q.WorkspaceID, q.DefinitionID)
	if err != nil {
		return automation.Definition{}, err
	}
	def, err = assignedDefinition(p, def, q)
	if err != nil {
		return automation.Definition{}, err
	}
	return store.AssignAgent(ctx, p.SubjectID, key, hashValue(q), def, q.ExpectedRevision)
}

func (s PostgresStore) AssignAgent(ctx context.Context, owner, key, digest string, def automation.Definition, expected uint64) (automation.Definition, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return automation.Definition{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err = lockManagedAgentReferences(ctx, tx, def); err != nil {
		return automation.Definition{}, err
	}
	// 同一调用者的幂等键跨流程串行，避免不同流程并发复用键时丢失回执语义。
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, hashValue([]string{def.WorkspaceID, owner, key})); err != nil {
		return automation.Definition{}, err
	}
	// 先序列化同一流程的写入，防止并发重试在首次提交前检查到空回执。
	var revision uint64
	if err = tx.QueryRow(ctx, `SELECT revision FROM cowork_dag_definitions WHERE workspace_id=$1 AND id=$2 AND deleted_at IS NULL FOR UPDATE`, def.WorkspaceID, def.ID).Scan(&revision); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return automation.Definition{}, ErrNotFound
		}
		return automation.Definition{}, err
	}
	prior, found, err := assignmentReceipt(ctx, tx, def.WorkspaceID, owner, key, digest)
	if err != nil {
		return automation.Definition{}, err
	}
	if found {
		return prior, tx.Commit(ctx)
	}
	if revision != expected {
		return automation.Definition{}, ErrConflict
	}
	if err = writeAssignedDefinition(ctx, tx, def, owner, key, digest); err != nil {
		return automation.Definition{}, err
	}
	return def, tx.Commit(ctx)
}

func assignedDefinition(p iam.Principal, def automation.Definition, q Assignment) (automation.Definition, error) {
	def = clearAgentExecution(def)
	found := false
	for index := range def.Graph.WorkNodes {
		if def.Graph.WorkNodes[index].ID == q.NodeID {
			ref := q.AgentRef
			def.Graph.WorkNodes[index].AgentRef = &ref
			found = true
		}
	}
	if !found {
		return automation.Definition{}, ErrNotFound
	}
	def.RunAs, def.UpdatedBy, def.UpdatedAt = p.SubjectID, p.SubjectID, time.Now().UTC()
	def.Revision = q.ExpectedRevision + 1

	return def, nil
}

func assignmentReceipt(ctx context.Context, tx pgx.Tx, workspace, owner, key, digest string) (automation.Definition, bool, error) {
	var savedDigest string
	var receipt []byte
	err := tx.QueryRow(ctx, `SELECT digest,body FROM automation_node_assignments WHERE workspace_id=$1 AND owner_id=$2 AND command_key=$3`, workspace, owner, key).Scan(&savedDigest, &receipt)
	if err == nil {
		if savedDigest != digest {
			return automation.Definition{}, false, ErrConflict
		}
		var prior automation.Definition
		if err = json.Unmarshal(receipt, &prior); err != nil {
			return prior, false, err
		}
		return prior, true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return automation.Definition{}, false, err
	}

	return automation.Definition{}, false, nil
}

func writeAssignedDefinition(ctx context.Context, tx pgx.Tx, def automation.Definition, owner, key, digest string) error {
	body, err := json.Marshal(def)
	if err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `UPDATE cowork_dag_definitions SET revision=$3,body=$4 WHERE workspace_id=$1 AND id=$2`, def.WorkspaceID, def.ID, def.Revision, body); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO automation_node_assignments(workspace_id,owner_id,command_key,digest,body) VALUES($1,$2,$3,$4,$5)`, def.WorkspaceID, owner, key, digest, body)
	if err != nil {
		return err
	}

	return nil
}

type ManagedAssignment struct {
	WorkspaceID      string                           `json:"workspaceId"`
	DefinitionID     string                           `json:"definitionId"`
	NodeID           string                           `json:"nodeId"`
	ManagedAgentRef  automation.ManagedAgentReference `json:"managedAgentRef"`
	ExpectedRevision uint64                           `json:"expectedRevision"`
}

func (s *Service) AssignManagedAgent(ctx context.Context, p iam.Principal, key string, q ManagedAssignment) (automation.Definition, error) {
	if !allowed(p, q.WorkspaceID, true) {
		return automation.Definition{}, ErrForbidden
	}
	if !validManagedAssignment(key, q) {
		return automation.Definition{}, ErrInvalid
	}
	store, ok := s.Store.(assignmentStore)
	if !ok {
		return automation.Definition{}, ErrUnavailable
	}
	def, err := s.managedAssignmentDefinition(ctx, p, q)
	if err != nil {
		return automation.Definition{}, err
	}
	locks, err := s.publishedLocks(ctx, def)
	if err != nil {
		return automation.Definition{}, err
	}
	if _, err := s.resolvePublishedAgent(ctx, p, q.WorkspaceID, automation.Node{ID: q.NodeID, ManagedAgentRef: &q.ManagedAgentRef}, locks[q.NodeID] != q.ManagedAgentRef); err != nil {
		return automation.Definition{}, err
	}
	return store.AssignAgent(ctx, p.SubjectID, key, hashValue(q), def, q.ExpectedRevision)
}

func validManagedAssignment(key string, q ManagedAssignment) bool {
	return key != "" && len(key) <= 200 && q.ExpectedRevision > 0 && q.ManagedAgentRef.Valid() && q.NodeID != "" && q.DefinitionID != ""
}

func (s *Service) managedAssignmentDefinition(ctx context.Context, p iam.Principal, q ManagedAssignment) (automation.Definition, error) {
	def, err := s.Store.GetDefinition(ctx, q.WorkspaceID, q.DefinitionID)
	if err != nil {
		return automation.Definition{}, err
	}
	if def.AuthoringVersion != automation.ManagedAgentAuthoring {
		return automation.Definition{}, managedRefusal("managed_agent_conversion_required", q.NodeID, ErrInvalid)
	}
	i := slices.IndexFunc(def.Graph.WorkNodes, func(node automation.Node) bool { return node.ID == q.NodeID })
	if i < 0 {
		return automation.Definition{}, ErrNotFound
	}
	def.Graph.WorkNodes = slices.Clone(def.Graph.WorkNodes)
	def.Graph.WorkNodes[i].ManagedAgentRef = &q.ManagedAgentRef
	def.RunAs, def.UpdatedBy, def.UpdatedAt = p.SubjectID, p.SubjectID, time.Now().UTC()
	def.Revision = q.ExpectedRevision + 1
	return def, nil
}

type ManagedAgentUsage struct {
	DefinitionID string `json:"definitionId"`
	Revision     uint64 `json:"revision"`
	NodeID       string `json:"nodeId"`
	AgentVersion uint64 `json:"agentVersion"`
	Kind         string `json:"kind"`
	RunID        string `json:"runId,omitempty"`
}

const ManagedAgentUsageQuery = `
WITH current_revisions AS (
	SELECT DISTINCT ON (r.definition_id) r.definition_id, r.revision, r.body
	FROM cowork_dag_revisions r
	JOIN cowork_dag_definitions d ON d.workspace_id=r.workspace_id AND d.id=r.definition_id AND d.deleted_at IS NULL
	WHERE r.workspace_id=$1
	ORDER BY r.definition_id,r.revision DESC
), active_revisions AS (
	SELECT d.id AS definition_id,d.revision,d.body->'workGraph'->'workNodes' AS nodes,'draft' AS kind,'' AS run_id
	FROM cowork_dag_definitions d WHERE d.workspace_id=$1 AND d.deleted_at IS NULL
	UNION ALL
	SELECT definition_id,revision,body#>'{definition,workGraph,workNodes}','published','' FROM current_revisions
	UNION ALL
	SELECT r.body->>'definitionId',(r.body->>'revision')::bigint,
	       r.body->'nodes', CASE WHEN r.body->>'trial' = 'true' THEN 'trial' ELSE 'run' END,r.id
	FROM cowork_dag_runs r
	WHERE r.workspace_id=$1 AND r.status IN ('queued','running','waiting','canceling','recovering','starting')
	UNION ALL
	SELECT r.definition_id,r.revision,r.body#>'{definition,workGraph,workNodes}','pending_trigger',''
	FROM cowork_event_routes e JOIN cowork_dag_revisions r ON r.workspace_id=e.workspace_id
	  AND r.definition_id=e.target->>'definitionId' AND r.revision::text=e.target->>'revision'
	WHERE e.workspace_id=$1 AND e.status='pending'
	UNION ALL
	SELECT r.definition_id,r.revision,r.body#>'{definition,workGraph,workNodes}','subscription',''
	FROM cowork_event_subscriptions s JOIN cowork_dag_revisions r ON r.workspace_id=s.workspace_id
	  AND r.definition_id=s.body->>'definitionId' AND r.revision::text=s.body->>'revision'
	WHERE s.workspace_id=$1 AND s.body->>'enabled'='true'
)
SELECT DISTINCT a.definition_id,a.revision,n->>'id',(n#>>'{managedAgentRef,version}')::bigint,a.kind,a.run_id
FROM active_revisions a CROSS JOIN LATERAL jsonb_array_elements(
	CASE WHEN jsonb_typeof(a.nodes)='array' THEN a.nodes ELSE '[]'::jsonb END
) n
WHERE n#>>'{managedAgentRef,agentId}'=$2
ORDER BY a.definition_id,a.revision,a.kind,a.run_id,n->>'id'
`

func (s PostgresStore) ListManagedAgentUsage(ctx context.Context, workspaceID, agentID string) ([]ManagedAgentUsage, error) {
	rows, err := s.Pool.Query(ctx, ManagedAgentUsageQuery, workspaceID, agentID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[ManagedAgentUsage])
}

type managedVersionBinding struct {
	node string
	ref  automation.ManagedAgentReference
}

func lockManagedAgentReferences(ctx context.Context, tx pgx.Tx, def automation.Definition) error {
	bindings := make([]managedVersionBinding, 0)
	for _, node := range def.Graph.WorkNodes {
		if node.ManagedAgentRef != nil {
			bindings = append(bindings, managedVersionBinding{node: node.ID, ref: *node.ManagedAgentRef})
		}
	}
	if len(bindings) == 0 {
		return nil
	}
	prior, err := readJSON[automation.Revision](tx.QueryRow(ctx, `SELECT body FROM cowork_dag_revisions
		WHERE workspace_id=$1 AND definition_id=$2 ORDER BY revision DESC LIMIT 1`, def.WorkspaceID, def.ID))
	if err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	locked := map[string]automation.ManagedAgentReference{}
	if prior.Definition.RunAs == def.RunAs {
		for _, node := range prior.Definition.Graph.WorkNodes {
			if node.ManagedAgentRef != nil {
				locked[node.ID] = *node.ManagedAgentRef
			}
		}
	}
	return lockManagedAgents(ctx, tx, def.WorkspaceID, bindings, locked)
}

func lockRunManagedAgents(ctx context.Context, tx pgx.Tx, run automation.Run) error {
	bindings := make([]managedVersionBinding, 0)
	locked := map[string]automation.ManagedAgentReference{}
	for _, node := range run.Nodes {
		if node.ManagedAgentRef != nil {
			bindings = append(bindings, managedVersionBinding{node: node.ID, ref: *node.ManagedAgentRef})
			locked[node.ID] = *node.ManagedAgentRef
		}
	}
	return lockManagedAgents(ctx, tx, run.WorkspaceID, bindings, locked)
}

func lockManagedAgents(ctx context.Context, tx pgx.Tx, workspace string, bindings []managedVersionBinding, locked map[string]automation.ManagedAgentReference) error {
	slices.SortFunc(bindings, func(a, b managedVersionBinding) int { return strings.Compare(a.ref.AgentID, b.ref.AgentID) })
	lockedAgent := ""
	for _, binding := range bindings {
		ref := binding.ref
		if lockedAgent != ref.AgentID {
			if err := lockManagedAgent(ctx, tx, workspace, binding); err != nil {
				return err
			}
			lockedAgent = ref.AgentID
		}
		if err := checkManagedVersionLocked(ctx, tx, workspace, binding, locked[binding.node] == ref); err != nil {
			return err
		}
	}
	return nil
}

func lockManagedAgent(ctx context.Context, tx pgx.Tx, workspace string, binding managedVersionBinding) error {
	var n int
	err := tx.QueryRow(ctx, `SELECT 1 FROM autopilot_managed_agents WHERE workspace_id=$1 AND id=$2 AND deleted_at IS NULL FOR KEY SHARE`, workspace, binding.ref.AgentID).Scan(&n)
	if errors.Is(err, pgx.ErrNoRows) {
		return managedRefusal("managed_agent_version_not_found", binding.node, ErrNotFound)
	}
	return err
}

func checkManagedVersionLocked(ctx context.Context, tx pgx.Tx, workspace string, binding managedVersionBinding, existing bool) error {
	var availability string
	err := tx.QueryRow(ctx, `SELECT COALESCE(a.availability, 'available') FROM autopilot_managed_agent_versions v
		LEFT JOIN autopilot_managed_agent_release_availability a USING (workspace_id, agent_id, version)
		WHERE v.workspace_id=$1 AND v.agent_id=$2 AND v.version=$3`, workspace, binding.ref.AgentID, binding.ref.Version).Scan(&availability)
	if errors.Is(err, pgx.ErrNoRows) {
		return managedRefusal("managed_agent_version_not_found", binding.node, ErrNotFound)
	}
	if err != nil {
		return err
	}
	if availability != "available" && (availability != "draining" || !existing) {
		return managedRefusal("managed_agent_version_conflict", binding.node, ErrConflict)
	}
	return nil
}

func hasAutomaticFlowRoutes(ctx context.Context, db rowQuerier, workspace, definition string) (bool, error) {
	var exists bool
	err := db.QueryRow(ctx, `SELECT
		EXISTS (SELECT 1 FROM cowork_event_subscriptions WHERE workspace_id=$1 AND body->>'definitionId'=$2 AND body->>'enabled'='true')
		OR EXISTS (SELECT 1 FROM cowork_event_routes WHERE workspace_id=$1 AND target->>'definitionId'=$2 AND status='pending' AND event_source NOT LIKE 'manual:%')`,
		workspace, definition).Scan(&exists)
	return exists, err
}
