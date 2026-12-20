package managed

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Cipher encrypts and authenticates serialized transient run secrets using AEAD.
type Cipher interface {
	Version() string
	Wrap(ctx context.Context, plaintext, aad []byte) (string, error)
	Unwrap(ctx context.Context, version, encoded string, aad []byte) ([]byte, error)
}

// SecretStore persists and hydrates transient credential fields stripped from spec_json
// so queued or waiting runs can execute on any control-plane replica.
type SecretStore interface {
	SaveRunSecrets(ctx context.Context, spec RunSpec) error
	HydrateRunSpec(ctx context.Context, spec *RunSpec) error
	DeleteRunSecrets(ctx context.Context, workspaceID, runID string) error
}

type pgSecretQuerier interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

type secretSkillPackage struct {
	Spec  SkillPackageSpec `json:"spec"`
	Token string           `json:"token,omitempty"`
}

type secretMCPServer struct {
	Spec    MCPServerSpec     `json:"spec"`
	Headers map[string]string `json:"headers,omitempty"`
}

type secretMaterialization struct {
	TaskRequirement string                         `json:"taskRequirement,omitempty"`
	MemorySnapshots []store.SnapshotFile           `json:"memorySnapshots,omitempty"`
	Packages        []secretSkillPackage           `json:"packages,omitempty"`
	MCPServers      []secretMCPServer              `json:"mcpServers,omitempty"`
	LarkCLI         []agentbotv1.LarkCLIConnection `json:"larkCli,omitempty"`
	GitCredentials  []agentbotv1.GitCredential     `json:"gitCredentials,omitempty"`
	PlatformCLI     *PlatformCLIAccess             `json:"platformCli,omitempty"`
}

type nodeSecretEnvelope struct {
	Env         map[string]string      `json:"env,omitempty"`
	ModelAPIKey string                 `json:"modelApiKey,omitempty"`
	Materialize *secretMaterialization `json:"materialize,omitempty"`
}

type runSecretEnvelope struct {
	GitAuthHeader string                        `json:"gitAuthHeader,omitempty"`
	Nodes         map[string]nodeSecretEnvelope `json:"nodes,omitempty"`
}

// PostgresSecretStore stores AEAD-encrypted transient run secrets in managed_run_secrets.
type PostgresSecretStore struct {
	query  pgSecretQuerier
	cipher Cipher
}

// NewPostgresSecretStore constructs a PostgreSQL-backed AEAD SecretStore.
func NewPostgresSecretStore(pool *pgxpool.Pool, cipher Cipher) (*PostgresSecretStore, error) {
	if cipher == nil {
		return nil, fmt.Errorf("%w: AEAD cipher is required", ErrInvalidSpec)
	}
	return &PostgresSecretStore{query: pool, cipher: cipher}, nil
}

// SaveRunSecrets encrypts transient credentials/materialization fields for cross-replica dispatch.
func (s *PostgresSecretStore) SaveRunSecrets(ctx context.Context, spec RunSpec) error {
	env, hasSecrets := extractRunSecrets(spec)
	if !hasSecrets {
		return nil
	}
	raw, err := json.Marshal(env)
	if err != nil {
		return err
	}
	wsID, runID := strings.TrimSpace(spec.WorkspaceID), strings.TrimSpace(spec.RunID)
	ciphertext, err := s.cipher.Wrap(ctx, raw, runSecretAAD(wsID, runID))
	if err != nil {
		return err
	}
	const stmt = `
INSERT INTO managed_run_secrets (workspace_id, run_id, key_version, ciphertext, updated_at)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (workspace_id, run_id)
DO UPDATE SET key_version = EXCLUDED.key_version,
              ciphertext = EXCLUDED.ciphertext,
              updated_at = EXCLUDED.updated_at`
	_, err = s.query.Exec(ctx, stmt, wsID, runID, s.cipher.Version(), ciphertext, time.Now().UTC())
	return err
}

// HydrateRunSpec loads and decrypts transient credentials onto spec if present in managed_run_secrets.
func (s *PostgresSecretStore) HydrateRunSpec(ctx context.Context, spec *RunSpec) error {
	if spec == nil {
		return nil
	}
	wsID, runID := strings.TrimSpace(spec.WorkspaceID), strings.TrimSpace(spec.RunID)
	if wsID == "" || runID == "" {
		return nil
	}
	const stmt = `
SELECT key_version, ciphertext
FROM managed_run_secrets
WHERE workspace_id = $1 AND run_id = $2`
	var version, ciphertext string
	err := s.query.QueryRow(ctx, stmt, wsID, runID).Scan(&version, &ciphertext)
	if errors.Is(err, pgx.ErrNoRows) {
		if spec.RequiresSecrets {
			return fmt.Errorf("%w: missing managed run material", ErrInvalidSpec)
		}
		return nil
	}
	if err != nil {
		return err
	}
	plaintext, err := s.cipher.Unwrap(ctx, version, ciphertext, runSecretAAD(wsID, runID))
	if err != nil {
		return err
	}
	var env runSecretEnvelope
	if err := json.Unmarshal(plaintext, &env); err != nil {
		return err
	}
	applyRunSecrets(spec, env)
	return nil
}

// DeleteRunSecrets removes persisted run secret ciphertexts once a run reaches terminal state.
func (s *PostgresSecretStore) DeleteRunSecrets(ctx context.Context, workspaceID, runID string) error {
	wsID, rID := strings.TrimSpace(workspaceID), strings.TrimSpace(runID)
	if wsID == "" || rID == "" {
		return nil
	}
	const stmt = `DELETE FROM managed_run_secrets WHERE workspace_id = $1 AND run_id = $2`
	_, err := s.query.Exec(ctx, stmt, wsID, rID)
	return err
}

// DeleteStaleSecrets purges secret ciphertexts older than updatedBefore.
func (s *PostgresSecretStore) DeleteStaleSecrets(ctx context.Context, updatedBefore time.Time) error {
	const stmt = `DELETE FROM managed_run_secrets WHERE updated_at < $1`
	_, err := s.query.Exec(ctx, stmt, updatedBefore.UTC())
	return err
}

type memorySecretRow struct {
	encrypted  bool
	version    string
	ciphertext string
	raw        []byte
}

// MemorySecretStore provides an in-memory SecretStore (using AEAD when cipher is non-nil).
type MemorySecretStore struct {
	mu     sync.Mutex
	cipher Cipher
	rows   map[string]memorySecretRow
}

// NewMemorySecretStore constructs an in-memory SecretStore, optionally backed by AEAD cipher.
func NewMemorySecretStore(cipher Cipher) *MemorySecretStore {
	return &MemorySecretStore{
		cipher: cipher,
		rows:   make(map[string]memorySecretRow),
	}
}

// SaveRunSecrets stores transient run secrets in memory (encrypted when cipher is configured).
func (s *MemorySecretStore) SaveRunSecrets(ctx context.Context, spec RunSpec) error {
	env, hasSecrets := extractRunSecrets(spec)
	if !hasSecrets {
		return nil
	}
	raw, err := json.Marshal(env)
	if err != nil {
		return err
	}
	wsID, runID := strings.TrimSpace(spec.WorkspaceID), strings.TrimSpace(spec.RunID)
	row := memorySecretRow{raw: raw}
	if s.cipher != nil {
		ct, wrapErr := s.cipher.Wrap(ctx, raw, runSecretAAD(wsID, runID))
		if wrapErr != nil {
			return wrapErr
		}
		row = memorySecretRow{encrypted: true, version: s.cipher.Version(), ciphertext: ct}
	}
	s.mu.Lock()
	s.rows[runMapKey(wsID, runID)] = row
	s.mu.Unlock()
	return nil
}

// HydrateRunSpec restores transient run secrets from memory onto spec.
func (s *MemorySecretStore) HydrateRunSpec(ctx context.Context, spec *RunSpec) error {
	if spec == nil {
		return nil
	}
	wsID, runID := strings.TrimSpace(spec.WorkspaceID), strings.TrimSpace(spec.RunID)
	s.mu.Lock()
	row, ok := s.rows[runMapKey(wsID, runID)]
	s.mu.Unlock()
	if !ok {
		if spec.RequiresSecrets {
			return fmt.Errorf("%w: missing required run secrets", ErrInvalidSpec)
		}
		return nil
	}
	plaintext := row.raw
	if row.encrypted {
		if s.cipher == nil {
			return fmt.Errorf("%w: AEAD cipher missing to unwrap run secrets", ErrInvalidSpec)
		}
		var err error
		plaintext, err = s.cipher.Unwrap(ctx, row.version, row.ciphertext, runSecretAAD(wsID, runID))
		if err != nil {
			return err
		}
	}
	var env runSecretEnvelope
	if err := json.Unmarshal(plaintext, &env); err != nil {
		return err
	}
	applyRunSecrets(spec, env)
	return nil
}

// DeleteRunSecrets discards stored transient secrets for (workspaceID, runID).
func (s *MemorySecretStore) DeleteRunSecrets(_ context.Context, workspaceID, runID string) error {
	s.mu.Lock()
	delete(s.rows, runMapKey(strings.TrimSpace(workspaceID), strings.TrimSpace(runID)))
	s.mu.Unlock()
	return nil
}

func runSecretAAD(workspaceID, runID string) []byte {
	return []byte("managed-run-secrets\x00" + workspaceID + "\x00" + runID)
}

func extractRunSecrets(spec RunSpec) (runSecretEnvelope, bool) {
	var env runSecretEnvelope
	has := false
	if spec.Git != nil && spec.Git.AuthHeader != "" {
		env.GitAuthHeader = spec.Git.AuthHeader
		has = true
	}
	for _, node := range spec.Nodes {
		ne, ok := extractNodeSecrets(node)
		if !ok {
			continue
		}
		if env.Nodes == nil {
			env.Nodes = make(map[string]nodeSecretEnvelope)
		}
		env.Nodes[node.ID] = ne
		has = true
	}
	return env, has
}

func extractNodeSecrets(node NodeSpec) (nodeSecretEnvelope, bool) {
	var ne nodeSecretEnvelope
	has := false
	if len(node.Env) > 0 {
		ne.Env = maps.Clone(node.Env)
		has = true
	}
	if node.Model.APIKey != "" {
		ne.ModelAPIKey = node.Model.APIKey
		has = true
	}
	if sm := toSecretMaterialization(node.Materialize); sm != nil {
		ne.Materialize = sm
		has = true
	}
	return ne, has
}

func toSecretMaterialization(mat *NodeMaterializationSpec) *secretMaterialization {
	if mat == nil {
		return nil
	}
	pkgs := make([]secretSkillPackage, len(mat.Packages))
	for i, p := range mat.Packages {
		tok := p.DownloadToken
		p.DownloadToken = ""
		pkgs[i] = secretSkillPackage{Spec: p, Token: tok}
	}
	srvs := make([]secretMCPServer, len(mat.MCPServers))
	for i, m := range mat.MCPServers {
		hdrs := maps.Clone(m.Headers)
		m.Headers = nil
		m.Args = slices.Clone(m.Args)
		srvs[i] = secretMCPServer{Spec: m, Headers: hdrs}
	}
	return &secretMaterialization{
		TaskRequirement: mat.TaskRequirement,
		Packages:        pkgs,
		MCPServers:      srvs,
		LarkCLI:         cloneLarkConnections(mat.LarkCLI),
		GitCredentials:  slices.Clone(mat.GitCredentials),
		PlatformCLI:     clonePlatformCLIAccess(mat.PlatformCLI),
		MemorySnapshots: slices.Clone(mat.MemorySnapshots),
	}
}

func fromSecretMaterialization(sm *secretMaterialization) *NodeMaterializationSpec {
	if sm == nil {
		return nil
	}
	out := &NodeMaterializationSpec{
		TaskRequirement: sm.TaskRequirement,
		Packages:        make([]SkillPackageSpec, len(sm.Packages)),
		MCPServers:      make([]MCPServerSpec, len(sm.MCPServers)),
		LarkCLI:         cloneLarkConnections(sm.LarkCLI),
		GitCredentials:  slices.Clone(sm.GitCredentials),
		PlatformCLI:     clonePlatformCLIAccess(sm.PlatformCLI),
		MemorySnapshots: slices.Clone(sm.MemorySnapshots),
	}
	for i, item := range sm.Packages {
		pkg := item.Spec
		pkg.DownloadToken = item.Token
		out.Packages[i] = pkg
	}
	for i, item := range sm.MCPServers {
		srv := item.Spec
		srv.Args = slices.Clone(srv.Args)
		srv.Headers = maps.Clone(item.Headers)
		out.MCPServers[i] = srv
	}
	return out
}

func clonePlatformCLIAccess(in *PlatformCLIAccess) *PlatformCLIAccess {
	if in == nil {
		return nil
	}
	cp := *in
	return &cp
}

func cloneLarkConnections(in []agentbotv1.LarkCLIConnection) []agentbotv1.LarkCLIConnection {
	if len(in) == 0 {
		return nil
	}
	out := make([]agentbotv1.LarkCLIConnection, len(in))
	for i, c := range in {
		c.GrantedScopes = slices.Clone(c.GrantedScopes)
		out[i] = c
	}
	return out
}

func applyRunSecrets(spec *RunSpec, env runSecretEnvelope) {
	if env.GitAuthHeader != "" && spec.Git != nil {
		g := *spec.Git
		g.AuthHeader = env.GitAuthHeader
		spec.Git = &g
	}
	if len(env.Nodes) == 0 {
		return
	}
	nodes := slices.Clone(spec.Nodes)
	for i := range nodes {
		if ne, ok := env.Nodes[nodes[i].ID]; ok {
			applyNodeSecrets(&nodes[i], ne)
		}
	}
	spec.Nodes = nodes
}

func applyNodeSecrets(node *NodeSpec, ne nodeSecretEnvelope) {
	if len(ne.Env) > 0 && len(node.Env) == 0 {
		node.Env = maps.Clone(ne.Env)
	}
	if ne.ModelAPIKey != "" && node.Model.APIKey == "" {
		node.Model.APIKey = ne.ModelAPIKey
	}
	if ne.Materialize != nil && node.Materialize == nil {
		node.Materialize = fromSecretMaterialization(ne.Materialize)
	}
}

type materialShape struct {
	Git   bool                `json:"git"`
	Nodes []materialNodeShape `json:"nodes,omitempty"`
}

type materialNodeShape struct {
	ID       string   `json:"id"`
	Env      []string `json:"env,omitempty"`
	Model    bool     `json:"model"`
	Material []string `json:"material,omitempty"`
}

func (spec RunSpec) materialDigest() string {
	shape := materialShape{Git: spec.Git != nil && spec.Git.AuthHeader != ""}
	for _, node := range spec.Nodes {
		n := materialNodeShape{ID: node.ID, Env: materialMapShape(node.Env), Model: node.Model.APIKey != "", Material: taskMaterialShape(node.Materialize)}
		if len(n.Env) != 0 || n.Model || len(n.Material) != 0 {
			shape.Nodes = append(shape.Nodes, n)
		}
	}
	if !shape.Git && len(shape.Nodes) == 0 {
		return ""
	}
	slices.SortFunc(shape.Nodes, func(a, b materialNodeShape) int { return strings.Compare(a.ID, b.ID) })
	encoded, _ := json.Marshal(shape)
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:])
}

func taskMaterialShape(mat *NodeMaterializationSpec) []string {
	if mat == nil {
		return nil
	}
	entries := []string{}
	if mat.TaskRequirement != "" {
		entries = append(entries, "task-requirement")
	}
	if mat.PlatformCLI != nil {
		entries = append(entries, fmt.Sprintf("platform:%t:%t", mat.PlatformCLI.Endpoint != "", mat.PlatformCLI.Token != ""))
	}
	for _, p := range mat.Packages {
		entries = append(entries, materialEntry("package", p.Kind, p.Name, strconv.FormatBool(p.Digest != ""), strconv.FormatBool(p.DownloadURL != ""), strconv.FormatBool(p.DownloadToken != "")))
	}
	for _, m := range mat.MCPServers {
		keys := materialMapShape(m.Headers)
		entry, _ := json.Marshal(struct {
			Name, Type   string
			URL, Command bool
			Args         int
			Headers      []string
		}{m.Name, m.Type, m.URL != "", m.Command != "", len(m.Args), keys})
		entries = append(entries, "mcp:"+string(entry))
	}
	for _, c := range mat.LarkCLI {
		entries = append(entries, materialEntry("lark", c.ID, strconv.FormatBool(c.URL != ""), strconv.FormatBool(c.Token != "")))
	}
	for _, c := range mat.GitCredentials {
		entries = append(entries, materialEntry("credential", c.ScopeURL, c.Provider, c.Identity, strconv.FormatBool(c.Username != ""), strconv.FormatBool(c.Token != "")))
	}
	for _, file := range mat.MemorySnapshots {
		entries = append(entries, materialEntry("memory", file.MountAlias, file.VirtualPath, strconv.FormatBool(file.Content != "")))
	}
	slices.Sort(entries)
	return entries
}

func materialEntry(parts ...string) string {
	encoded, _ := json.Marshal(parts)
	return string(encoded)
}

func materialMapShape(values map[string]string) []string {
	entries := make([]string, 0, len(values))
	for key, value := range values {
		entries = append(entries, materialEntry(key, strconv.FormatBool(value != "")))
	}
	slices.Sort(entries)
	return entries
}

func (spec RunSpec) validateMaterial() error {
	if spec.MaterialDigest == "" {
		return nil
	}
	if spec.materialDigest() != spec.MaterialDigest {
		return fmt.Errorf("%w: managed run material is incomplete", ErrInvalidSpec)
	}
	for _, node := range spec.Nodes {
		if err := validateTaskRequirement(node); err != nil {
			return err
		}
	}
	return nil
}
