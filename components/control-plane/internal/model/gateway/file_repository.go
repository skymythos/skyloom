package llmgateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

// FileRepository is retained only as an isolated unit-test double for legacy
// registry behavior. Control Plane production composition must use
// PostgresRepository and may not fall back to this repository.
type FileRepository struct {
	path                      string
	mu                        sync.RWMutex
	gateways                  map[string]Gateway
	credentials               map[string]encryptedCredential
	platformCredentials       map[string][]encryptedPlatformCredential
	workspaceCredentials      map[string][]encryptedWorkspaceCredential
	platformAgentModel        *PlatformAgentModelSelection
	developerAgentCLIProfiles map[string]DeveloperAgentCLIProfile
}
type fileState struct {
	Version                   int                          `json:"version"`
	Gateways                  []fileGateway                `json:"gateways"`
	Credentials               []fileCredential             `json:"credentials,omitempty"`
	PlatformCredentials       []filePlatformCredential     `json:"platformCredentials,omitempty"`
	WorkspaceCredentials      []fileWorkspaceCredential    `json:"workspaceCredentials,omitempty"`
	PlatformAgentModel        *PlatformAgentModelSelection `json:"platformAgentModel,omitempty"`
	DeveloperAgentCLIProfiles []DeveloperAgentCLIProfile   `json:"developerAgentCLIProfiles,omitempty"`
}
type fileGateway struct {
	Deleted                bool                     `json:"deleted,omitempty"`
	Enabled                *bool                    `json:"enabled,omitempty"`
	Source                 GatewaySource            `json:"source,omitempty"`
	SourceGatewayID        string                   `json:"sourceGatewayId,omitempty"`
	ID                     string                   `json:"id"`
	Kind                   GatewayKind              `json:"kind,omitempty"`
	Name                   string                   `json:"name"`
	BaseURL                string                   `json:"baseUrl"`
	Protocols              []runnerv1.ModelProtocol `json:"protocols,omitempty"`
	LegacySecretEnv        string                   `json:"secretEnv,omitempty"`
	Models                 map[string]Model         `json:"models"`
	Revision               uint64                   `json:"revision"`
	LegacyAPIKeyCiphertext string                   `json:"apiKeyCiphertext,omitempty"`
}
type fileCredential struct {
	UserID     string    `json:"userId"`
	GatewayID  string    `json:"gatewayId"`
	Ciphertext string    `json:"ciphertext,omitempty"`
	WrappedDEK string    `json:"wrappedDek,omitempty"`
	KeyVersion string    `json:"keyVersion,omitempty"`
	Configured bool      `json:"configured"`
	Revision   uint64    `json:"revision"`
	UpdatedAt  time.Time `json:"updatedAt"`
}
type filePlatformCredential struct {
	AuthMode   string    `json:"authMode,omitempty"`
	HeaderKey  string    `json:"headerKey,omitempty"`
	GatewayID  string    `json:"gatewayId"`
	Ciphertext string    `json:"ciphertext,omitempty"`
	WrappedDEK string    `json:"wrappedDek,omitempty"`
	KeyVersion string    `json:"keyVersion,omitempty"`
	Configured bool      `json:"configured"`
	Revision   uint64    `json:"revision"`
	UpdatedAt  time.Time `json:"updatedAt"`
}
type fileWorkspaceCredential struct {
	WorkspaceID string    `json:"workspaceId"`
	GatewayID   string    `json:"gatewayId"`
	Ciphertext  string    `json:"ciphertext,omitempty"`
	WrappedDEK  string    `json:"wrappedDek,omitempty"`
	KeyVersion  string    `json:"keyVersion,omitempty"`
	Configured  bool      `json:"configured"`
	Revision    uint64    `json:"revision"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

// Deprecated: use NewPostgresRepository in the Control Plane production path.
func NewFileRepository(path string) (*FileRepository, error) {
	if !filepath.IsAbs(path) {
		return nil, ErrInvalid
	}
	r := &FileRepository{path: filepath.Clean(path), gateways: map[string]Gateway{}, credentials: map[string]encryptedCredential{}, platformCredentials: map[string][]encryptedPlatformCredential{}, workspaceCredentials: map[string][]encryptedWorkspaceCredential{}, developerAgentCLIProfiles: map[string]DeveloperAgentCLIProfile{}}
	if err := r.load(); err != nil {
		return nil, err
	}
	return r, nil
}
func credentialKey(userID, gatewayID string) string { return userID + "\x00" + gatewayID }
func workspaceCredentialKey(workspaceID, gatewayID string) string {
	return workspaceID + "\x00" + gatewayID
}
func (r *FileRepository) ListGateways(ctx context.Context) ([]Gateway, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	v := make([]Gateway, 0, len(r.gateways))
	for _, g := range r.gateways {
		if !g.Deleted {
			v = append(v, cloneGateway(g))
		}
	}
	sortGateways(v)
	return v, nil
}
func (r *FileRepository) GetGateway(ctx context.Context, id string) (Gateway, error) {
	if err := ctx.Err(); err != nil {
		return Gateway{}, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	g, ok := r.gateways[id]
	if !ok || g.Deleted {
		return Gateway{}, ErrNotFound
	}
	return cloneGateway(g), nil
}
func (r *FileRepository) SaveGateway(ctx context.Context, g Gateway, expected uint64) (Gateway, error) {
	if err := validatePersonalProviderGatewayWrite(g, expected); err != nil {
		return Gateway{}, err
	}
	if g.Source == "" {
		g.Source = GatewaySourceCustom
	}
	if err := ctx.Err(); err != nil {
		return Gateway{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	current, ok := r.gateways[g.ID]
	if current.Deleted {
		return Gateway{}, ErrNotFound
	}
	if !ok && g.Kind == GatewayKindEmbedding {
		for _, existing := range r.gateways {
			if existing.Kind == g.Kind && existing.Source == g.Source {
				return Gateway{}, ErrGatewayAlreadyConfigured
			}
		}
	}
	if (ok && (current.Revision != expected || current.Kind != g.Kind || current.Source != g.Source)) || (!ok && expected != 0) {
		return Gateway{}, ErrRevisionConflict
	}
	g = cloneGateway(g)
	g.Revision = expected + 1
	next := r.cloneGateways()
	next[g.ID] = g
	if err := persistFile(r.path, next, r.credentials, r.platformCredentials, r.workspaceCredentials, r.platformAgentModel, r.developerAgentCLIProfiles); err != nil {
		return Gateway{}, err
	}
	r.gateways = next
	return cloneGateway(g), nil
}

func (r *FileRepository) ListCredentials(ctx context.Context, userID string) ([]encryptedCredential, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	v := []encryptedCredential{}
	for key, c := range r.credentials {
		if c.UserID == userID && key == credentialKey(c.UserID, c.GatewayID) {
			v = append(v, c)
		}
	}
	sort.Slice(v, func(i, j int) bool { return v[i].GatewayID < v[j].GatewayID })
	return v, nil
}
func (r *FileRepository) GetCredential(ctx context.Context, userID, gatewayID string) (encryptedCredential, error) {
	if err := ctx.Err(); err != nil {
		return encryptedCredential{}, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	c, ok := r.credentials[credentialKey(userID, gatewayID)]
	if !ok {
		return encryptedCredential{}, ErrNotFound
	}
	return c, nil
}
func (r *FileRepository) SaveCredential(ctx context.Context, c encryptedCredential, expected uint64) (encryptedCredential, error) {
	if err := ctx.Err(); err != nil {
		return encryptedCredential{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.gateways[c.GatewayID].Deleted {
		return encryptedCredential{}, ErrNotFound
	}
	key := credentialKey(c.UserID, c.GatewayID)
	current, ok := r.credentials[key]
	if (ok && current.Revision != expected) || (!ok && expected != 0) {
		return encryptedCredential{}, ErrRevisionConflict
	}
	if c.Revision != expected+1 {
		return encryptedCredential{}, ErrInvalid
	}
	next := r.cloneCredentials()
	next[key] = c
	next[credentialRevisionKey(c.UserID, c.GatewayID, c.Revision)] = c
	if err := persistFile(r.path, r.gateways, next, r.platformCredentials, r.workspaceCredentials, r.platformAgentModel, r.developerAgentCLIProfiles); err != nil {
		return encryptedCredential{}, err
	}
	r.credentials = next
	return c, nil
}
func (r *FileRepository) DeleteCredential(ctx context.Context, userID, gatewayID string, expected uint64, now time.Time) (encryptedCredential, error) {
	if err := ctx.Err(); err != nil {
		return encryptedCredential{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	key := credentialKey(userID, gatewayID)
	current, ok := r.credentials[key]
	if !ok {
		return encryptedCredential{}, ErrNotFound
	}
	if current.Revision != expected {
		return encryptedCredential{}, ErrRevisionConflict
	}
	current.Configured = false
	current.Ciphertext = ""
	current.WrappedDEK = ""
	current.KeyVersion = ""
	current.Revision++
	current.UpdatedAt = now
	next := r.cloneCredentials()
	next[key] = current
	next[credentialRevisionKey(userID, gatewayID, current.Revision)] = current
	if err := persistFile(r.path, r.gateways, next, r.platformCredentials, r.workspaceCredentials, r.platformAgentModel, r.developerAgentCLIProfiles); err != nil {
		return encryptedCredential{}, err
	}
	r.credentials = next
	return current, nil
}
func (r *FileRepository) ListPlatformCredentials(ctx context.Context) ([]encryptedPlatformCredential, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	values := make([]encryptedPlatformCredential, 0, len(r.platformCredentials))
	for _, revisions := range r.platformCredentials {
		if len(revisions) > 0 {
			values = append(values, revisions[len(revisions)-1])
		}
	}
	sort.Slice(values, func(i, j int) bool { return values[i].GatewayID < values[j].GatewayID })
	return values, nil
}
func (r *FileRepository) GetPlatformCredential(ctx context.Context, gatewayID string, revision uint64) (encryptedPlatformCredential, error) {
	if err := ctx.Err(); err != nil {
		return encryptedPlatformCredential{}, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	revisions := r.platformCredentials[gatewayID]
	if revision == 0 && len(revisions) > 0 {
		return revisions[len(revisions)-1], nil
	}
	for _, value := range revisions {
		if value.Revision > revision && !value.Configured {
			return encryptedPlatformCredential{}, ErrNotFound
		}
	}
	for _, value := range revisions {
		if value.Revision == revision && value.Configured {
			return value, nil
		}
	}
	return encryptedPlatformCredential{}, ErrNotFound
}
func (r *FileRepository) SavePlatformCredential(ctx context.Context, value encryptedPlatformCredential, expected uint64) (encryptedPlatformCredential, error) {
	if err := ctx.Err(); err != nil {
		return encryptedPlatformCredential{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.gateways[value.GatewayID].Deleted {
		return encryptedPlatformCredential{}, ErrNotFound
	}
	revisions := r.platformCredentials[value.GatewayID]
	current := uint64(0)
	if len(revisions) > 0 {
		current = revisions[len(revisions)-1].Revision
	}
	if current != expected || value.Revision != expected+1 {
		return encryptedPlatformCredential{}, ErrRevisionConflict
	}
	next := r.clonePlatformCredentials()
	next[value.GatewayID] = append(next[value.GatewayID], value)
	if err := persistFile(r.path, r.gateways, r.credentials, next, r.workspaceCredentials, r.platformAgentModel, r.developerAgentCLIProfiles); err != nil {
		return encryptedPlatformCredential{}, err
	}
	r.platformCredentials = next
	return value, nil
}
func (r *FileRepository) DeletePlatformCredential(ctx context.Context, gatewayID string, expected uint64, now time.Time) (encryptedPlatformCredential, error) {
	if err := ctx.Err(); err != nil {
		return encryptedPlatformCredential{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	revisions := r.platformCredentials[gatewayID]
	if len(revisions) == 0 {
		return encryptedPlatformCredential{}, ErrNotFound
	}
	if revisions[len(revisions)-1].Revision != expected {
		return encryptedPlatformCredential{}, ErrRevisionConflict
	}
	value := encryptedPlatformCredential{GatewayID: gatewayID, Configured: false, Revision: expected + 1, UpdatedAt: now}
	next := r.clonePlatformCredentials()
	next[gatewayID] = append(next[gatewayID], value)
	if err := persistFile(r.path, r.gateways, r.credentials, next, r.workspaceCredentials, r.platformAgentModel, r.developerAgentCLIProfiles); err != nil {
		return encryptedPlatformCredential{}, err
	}
	r.platformCredentials = next
	return value, nil
}

func (r *FileRepository) ListWorkspaceCredentials(ctx context.Context, workspaceID string) ([]encryptedWorkspaceCredential, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	values := []encryptedWorkspaceCredential{}
	for _, revisions := range r.workspaceCredentials {
		if len(revisions) > 0 && revisions[len(revisions)-1].WorkspaceID == workspaceID {
			values = append(values, revisions[len(revisions)-1])
		}
	}
	sort.Slice(values, func(i, j int) bool { return values[i].GatewayID < values[j].GatewayID })
	return values, nil
}

func (r *FileRepository) GetWorkspaceCredential(ctx context.Context, workspaceID, gatewayID string, revision uint64) (encryptedWorkspaceCredential, error) {
	if err := ctx.Err(); err != nil {
		return encryptedWorkspaceCredential{}, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	revisions := r.workspaceCredentials[workspaceCredentialKey(workspaceID, gatewayID)]
	if revision == 0 && len(revisions) > 0 {
		return revisions[len(revisions)-1], nil
	}
	for _, value := range revisions {
		if value.Revision > revision && !value.Configured {
			return encryptedWorkspaceCredential{}, ErrNotFound
		}
	}
	for _, value := range revisions {
		if value.Revision == revision && value.Configured {
			return value, nil
		}
	}
	return encryptedWorkspaceCredential{}, ErrNotFound
}

func (r *FileRepository) SaveWorkspaceCredential(ctx context.Context, value encryptedWorkspaceCredential, expected uint64) (encryptedWorkspaceCredential, error) {
	if err := ctx.Err(); err != nil {
		return encryptedWorkspaceCredential{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.gateways[value.GatewayID].Deleted {
		return encryptedWorkspaceCredential{}, ErrNotFound
	}
	key := workspaceCredentialKey(value.WorkspaceID, value.GatewayID)
	revisions := r.workspaceCredentials[key]
	current := uint64(0)
	if len(revisions) > 0 {
		current = revisions[len(revisions)-1].Revision
	}
	if current != expected || value.Revision != expected+1 {
		return encryptedWorkspaceCredential{}, ErrRevisionConflict
	}
	next := r.cloneWorkspaceCredentials()
	next[key] = append(next[key], value)
	if err := persistFile(r.path, r.gateways, r.credentials, r.platformCredentials, next, r.platformAgentModel, r.developerAgentCLIProfiles); err != nil {
		return encryptedWorkspaceCredential{}, err
	}
	r.workspaceCredentials = next
	return value, nil
}

func (r *FileRepository) DeleteWorkspaceCredential(ctx context.Context, workspaceID, gatewayID string, expected uint64, now time.Time) (encryptedWorkspaceCredential, error) {
	if err := ctx.Err(); err != nil {
		return encryptedWorkspaceCredential{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	key := workspaceCredentialKey(workspaceID, gatewayID)
	revisions := r.workspaceCredentials[key]
	if len(revisions) == 0 {
		return encryptedWorkspaceCredential{}, ErrNotFound
	}
	if revisions[len(revisions)-1].Revision != expected {
		return encryptedWorkspaceCredential{}, ErrRevisionConflict
	}
	value := encryptedWorkspaceCredential{WorkspaceID: workspaceID, GatewayID: gatewayID, Configured: false, Revision: expected + 1, UpdatedAt: now}
	next := r.cloneWorkspaceCredentials()
	next[key] = append(next[key], value)
	if err := persistFile(r.path, r.gateways, r.credentials, r.platformCredentials, next, r.platformAgentModel, r.developerAgentCLIProfiles); err != nil {
		return encryptedWorkspaceCredential{}, err
	}
	r.workspaceCredentials = next
	return value, nil
}

func (r *FileRepository) GetPlatformAgentModel(ctx context.Context) (PlatformAgentModelSelection, error) {
	if err := ctx.Err(); err != nil {
		return PlatformAgentModelSelection{}, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.platformAgentModel == nil {
		return PlatformAgentModelSelection{}, ErrNotFound
	}
	return *r.platformAgentModel, nil
}

func (r *FileRepository) SavePlatformAgentModel(ctx context.Context, value PlatformAgentModelSelection, expected uint64) (PlatformAgentModelSelection, error) {
	if err := ctx.Err(); err != nil {
		return PlatformAgentModelSelection{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.gateways[value.GatewayID].Deleted {
		return PlatformAgentModelSelection{}, ErrNotFound
	}
	current := uint64(0)
	if r.platformAgentModel != nil {
		current = r.platformAgentModel.Revision
	}
	if current != expected || value.Revision != expected+1 {
		return PlatformAgentModelSelection{}, ErrRevisionConflict
	}
	if err := persistFile(r.path, r.gateways, r.credentials, r.platformCredentials, r.workspaceCredentials, &value, r.developerAgentCLIProfiles); err != nil {
		return PlatformAgentModelSelection{}, err
	}
	r.platformAgentModel = &value
	return value, nil
}

func (r *FileRepository) ListDeveloperAgentCLIProfiles(ctx context.Context) ([]DeveloperAgentCLIProfile, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	values := make([]DeveloperAgentCLIProfile, 0, len(r.developerAgentCLIProfiles))
	for _, value := range r.developerAgentCLIProfiles {
		values = append(values, value)
	}
	sort.Slice(values, func(i, j int) bool { return values[i].CLIID < values[j].CLIID })
	return values, nil
}

func (r *FileRepository) SaveDeveloperAgentCLIProfile(ctx context.Context, value DeveloperAgentCLIProfile, expected uint64) (DeveloperAgentCLIProfile, error) {
	if err := ctx.Err(); err != nil {
		return DeveloperAgentCLIProfile{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if value.Enabled && r.gateways[value.GatewayID].Deleted {
		return DeveloperAgentCLIProfile{}, ErrNotFound
	}
	current := r.developerAgentCLIProfiles[value.CLIID].Revision
	if current != expected || value.Revision != expected+1 {
		return DeveloperAgentCLIProfile{}, ErrRevisionConflict
	}
	next := make(map[string]DeveloperAgentCLIProfile, len(r.developerAgentCLIProfiles)+1)
	for cliID, profile := range r.developerAgentCLIProfiles {
		next[cliID] = profile
	}
	next[value.CLIID] = value
	if err := persistFile(r.path, r.gateways, r.credentials, r.platformCredentials, r.workspaceCredentials, r.platformAgentModel, next); err != nil {
		return DeveloperAgentCLIProfile{}, err
	}
	r.developerAgentCLIProfiles = next
	return value, nil
}
func (r *FileRepository) cloneGateways() map[string]Gateway {
	v := map[string]Gateway{}
	for k, g := range r.gateways {
		v[k] = cloneGateway(g)
	}
	return v
}
func (r *FileRepository) cloneCredentials() map[string]encryptedCredential {
	v := map[string]encryptedCredential{}
	for k, c := range r.credentials {
		v[k] = c
	}
	return v
}
func (r *FileRepository) clonePlatformCredentials() map[string][]encryptedPlatformCredential {
	values := make(map[string][]encryptedPlatformCredential, len(r.platformCredentials))
	for gatewayID, revisions := range r.platformCredentials {
		values[gatewayID] = append([]encryptedPlatformCredential(nil), revisions...)
	}
	return values
}
func (r *FileRepository) cloneWorkspaceCredentials() map[string][]encryptedWorkspaceCredential {
	values := make(map[string][]encryptedWorkspaceCredential, len(r.workspaceCredentials))
	for key, revisions := range r.workspaceCredentials {
		values[key] = append([]encryptedWorkspaceCredential(nil), revisions...)
	}
	return values
}
func (r *FileRepository) load() error {
	file, err := os.Open(r.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer file.Close()
	if info, e := file.Stat(); e != nil {
		return e
	} else if !info.Mode().IsRegular() {
		return ErrInvalid
	} else if info.Mode().Perm() != 0o600 {
		if e = os.Chmod(r.path, 0o600); e != nil {
			return e
		}
	}
	decoder := json.NewDecoder(io.LimitReader(file, 4<<20))
	decoder.DisallowUnknownFields()
	var state fileState
	if err = decoder.Decode(&state); err != nil {
		return fmt.Errorf("decode LLM gateway registry: %w", err)
	}
	if state.Version < 1 || state.Version > 9 {
		return ErrInvalid
	}
	for _, p := range state.Gateways {
		g, normalizeErr := normalizeGateway(Gateway{Deleted: p.Deleted, Enabled: p.Enabled, ID: p.ID, Source: p.Source, SourceGatewayID: p.SourceGatewayID, Kind: p.Kind, Name: p.Name, BaseURL: p.BaseURL, Protocols: p.Protocols, Models: p.Models, Revision: p.Revision})
		if normalizeErr != nil {
			return normalizeErr
		}
		if validateGateway(g) != nil || g.Revision == 0 {
			return ErrInvalid
		}
		if _, ok := r.gateways[g.ID]; ok {
			return ErrInvalid
		}
		r.gateways[g.ID] = cloneGateway(g)
	}
	if state.Version >= 3 {
		for _, p := range state.Credentials {
			c := encryptedCredential{UserID: p.UserID, GatewayID: p.GatewayID, Ciphertext: p.Ciphertext, WrappedDEK: p.WrappedDEK, KeyVersion: p.KeyVersion, Configured: p.Configured, Revision: p.Revision, UpdatedAt: p.UpdatedAt}
			if c.UserID == "" || c.GatewayID == "" || c.Revision == 0 {
				return ErrInvalid
			}
			key := credentialKey(c.UserID, c.GatewayID)
			if current := r.credentials[key]; current.Revision < c.Revision {
				r.credentials[key] = c
			}
			if c.Configured {
				r.credentials[credentialRevisionKey(c.UserID, c.GatewayID, c.Revision)] = c
			}
		}
	}
	if state.Version >= 5 {
		for _, persisted := range state.PlatformCredentials {
			value := encryptedPlatformCredential(persisted)
			if value.GatewayID == "" || value.Revision == 0 {
				return ErrInvalid
			}
			r.platformCredentials[value.GatewayID] = append(r.platformCredentials[value.GatewayID], value)
		}
		for gatewayID := range r.platformCredentials {
			sort.Slice(r.platformCredentials[gatewayID], func(i, j int) bool {
				return r.platformCredentials[gatewayID][i].Revision < r.platformCredentials[gatewayID][j].Revision
			})
		}
	}
	if state.Version >= 6 && state.PlatformAgentModel != nil {
		value := *state.PlatformAgentModel
		if value.GatewayID == "" || value.Model == "" || value.Revision == 0 || value.UpdatedBy == "" {
			return ErrInvalid
		}
		r.platformAgentModel = &value
	}
	if state.Version >= 7 {
		for _, persisted := range state.WorkspaceCredentials {
			value := encryptedWorkspaceCredential{WorkspaceID: persisted.WorkspaceID, GatewayID: persisted.GatewayID, Ciphertext: persisted.Ciphertext, WrappedDEK: persisted.WrappedDEK, KeyVersion: persisted.KeyVersion, Configured: persisted.Configured, Revision: persisted.Revision, UpdatedAt: persisted.UpdatedAt}
			if !validWorkspaceID(value.WorkspaceID) || value.GatewayID == "" || value.Revision == 0 {
				return ErrInvalid
			}
			key := workspaceCredentialKey(value.WorkspaceID, value.GatewayID)
			r.workspaceCredentials[key] = append(r.workspaceCredentials[key], value)
		}
		for key := range r.workspaceCredentials {
			sort.Slice(r.workspaceCredentials[key], func(i, j int) bool {
				return r.workspaceCredentials[key][i].Revision < r.workspaceCredentials[key][j].Revision
			})
		}
	}
	if state.Version >= 9 {
		for _, value := range state.DeveloperAgentCLIProfiles {
			if value.CLIID == "" || value.Revision == 0 || value.UpdatedBy == "" || !developerCLIProfileBindingValid(value.Enabled, ModelRef{GatewayID: value.GatewayID, Model: value.Model}) {
				return ErrInvalid
			}
			if _, exists := r.developerAgentCLIProfiles[value.CLIID]; exists {
				return ErrInvalid
			}
			r.developerAgentCLIProfiles[value.CLIID] = value
		}
	}
	return nil
}
func persistFile(path string, gateways map[string]Gateway, credentials map[string]encryptedCredential, platformCredentials map[string][]encryptedPlatformCredential, workspaceCredentials map[string][]encryptedWorkspaceCredential, platformAgentModel *PlatformAgentModelSelection, developerAgentCLIProfiles map[string]DeveloperAgentCLIProfile) error {
	directory := filepath.Dir(path)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return err
	}
	gs := make([]fileGateway, 0, len(gateways))
	for _, g := range gateways {
		gs = append(gs, fileGateway{Deleted: g.Deleted, Enabled: g.Enabled, ID: g.ID, Source: g.Source, SourceGatewayID: g.SourceGatewayID, Kind: g.Kind, Name: g.Name, BaseURL: g.BaseURL, Protocols: append([]runnerv1.ModelProtocol(nil), g.Protocols...), Models: cloneModels(g.Models), Revision: g.Revision})
	}
	sort.Slice(gs, func(i, j int) bool { return gs[i].ID < gs[j].ID })
	cs := make([]fileCredential, 0, len(credentials))
	for key, c := range credentials {
		if key != credentialKey(c.UserID, c.GatewayID) && c.Revision == credentials[credentialKey(c.UserID, c.GatewayID)].Revision {
			continue
		}
		cs = append(cs, fileCredential{UserID: c.UserID, GatewayID: c.GatewayID, Ciphertext: c.Ciphertext, WrappedDEK: c.WrappedDEK, KeyVersion: c.KeyVersion, Configured: c.Configured, Revision: c.Revision, UpdatedAt: c.UpdatedAt})
	}
	sort.Slice(cs, func(i, j int) bool {
		if cs[i].UserID == cs[j].UserID {
			if cs[i].GatewayID == cs[j].GatewayID {
				return cs[i].Revision < cs[j].Revision
			}
			return cs[i].GatewayID < cs[j].GatewayID
		}
		return cs[i].UserID < cs[j].UserID
	})
	pcs := []filePlatformCredential{}
	for _, revisions := range platformCredentials {
		for _, value := range revisions {
			pcs = append(pcs, filePlatformCredential(value))
		}
	}
	sort.Slice(pcs, func(i, j int) bool {
		if pcs[i].GatewayID == pcs[j].GatewayID {
			return pcs[i].Revision < pcs[j].Revision
		}
		return pcs[i].GatewayID < pcs[j].GatewayID
	})
	wcs := []fileWorkspaceCredential{}
	for _, revisions := range workspaceCredentials {
		for _, value := range revisions {
			wcs = append(wcs, fileWorkspaceCredential{WorkspaceID: value.WorkspaceID, GatewayID: value.GatewayID, Ciphertext: value.Ciphertext, WrappedDEK: value.WrappedDEK, KeyVersion: value.KeyVersion, Configured: value.Configured, Revision: value.Revision, UpdatedAt: value.UpdatedAt})
		}
	}
	sort.Slice(wcs, func(i, j int) bool {
		if wcs[i].WorkspaceID != wcs[j].WorkspaceID {
			return wcs[i].WorkspaceID < wcs[j].WorkspaceID
		}
		if wcs[i].GatewayID != wcs[j].GatewayID {
			return wcs[i].GatewayID < wcs[j].GatewayID
		}
		return wcs[i].Revision < wcs[j].Revision
	})
	profiles := make([]DeveloperAgentCLIProfile, 0, len(developerAgentCLIProfiles))
	for _, profile := range developerAgentCLIProfiles {
		profiles = append(profiles, profile)
	}
	sort.Slice(profiles, func(i, j int) bool { return profiles[i].CLIID < profiles[j].CLIID })
	payload, err := json.MarshalIndent(fileState{Version: 9, Gateways: gs, Credentials: cs, PlatformCredentials: pcs, WorkspaceCredentials: wcs, PlatformAgentModel: platformAgentModel, DeveloperAgentCLIProfiles: profiles}, "", "  ")
	if err != nil {
		return err
	}
	payload = append(payload, '\n')
	temporary, err := os.CreateTemp(directory, ".llm-gateways-*")
	if err != nil {
		return err
	}
	name := temporary.Name()
	defer os.Remove(name)
	if err = temporary.Chmod(0o600); err != nil {
		temporary.Close()
		return err
	}
	if _, err = temporary.Write(payload); err != nil {
		temporary.Close()
		return err
	}
	if err = temporary.Sync(); err != nil {
		temporary.Close()
		return err
	}
	if err = temporary.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}
