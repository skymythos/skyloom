package sandboxprofiletest

import (
	"context"
	"maps"
	"sort"
	"strings"
	"sync"
	"time"

	ec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
)

const variableKind ec.ArtifactKind = "environment-variable"

type MemoryRepository struct {
	mu           sync.RWMutex
	environments map[string]ec.Environment
	values       map[string]ec.SecretValue
	templates    map[string]ec.Template
	releases     map[string]ec.Release
	snapshots    map[string]ec.UseSnapshot
}

func NewMemoryRepository() *MemoryRepository {
	now := time.Now().UTC()
	return &MemoryRepository{
		environments: map[string]ec.Environment{
			artifactruntime.DefaultEnvironmentID: {
				ID:          artifactruntime.DefaultEnvironmentID,
				Name:        "默认",
				Description: "个人开发机预装资产的默认配置",
				Revision:    1,
				CreatedBy:   "system",
				UpdatedBy:   "system",
				CreatedAt:   now,
				UpdatedAt:   now,
			},
		},
		values:    map[string]ec.SecretValue{},
		templates: map[string]ec.Template{},
		releases:  map[string]ec.Release{},
		snapshots: map[string]ec.UseSnapshot{},
	}
}

func valueID(e, u string, k ec.ArtifactKind, a, key string) string {
	return e + "\x00" + u + "\x00" + string(k) + "\x00" + a + "\x00" + key
}

func artifactID(a ec.ArtifactRef) string {
	return string(a.Kind) + "\x00" + a.ID + "\x00" + a.Version
}

func cloneEnvironment(v ec.Environment) ec.Environment {
	if v.Capabilities != nil {
		v.Capabilities = append([]ec.Capability{}, v.Capabilities...)
	}
	return v
}

func cloneTemplate(v ec.Template) ec.Template {
	v.Content = append([]byte(nil), v.Content...)
	v.PlatformKeys = append([]string(nil), v.PlatformKeys...)
	v.OwnKeys = append([]string(nil), v.OwnKeys...)
	return v
}

func cloneRelease(v ec.Release) ec.Release {
	v.Content = append([]byte(nil), v.Content...)
	v.PlatformKeys = append([]string(nil), v.PlatformKeys...)
	v.OwnKeys = append([]string(nil), v.OwnKeys...)
	return v
}

func cloneSnapshot(v ec.UseSnapshot) ec.UseSnapshot {
	v.RenderedContent = append([]byte(nil), v.RenderedContent...)
	v.MaskedRenderedContent = append([]byte(nil), v.MaskedRenderedContent...)
	v.Values = cloneValues(v.Values)
	v.FrozenValues = append([]ec.SecretValue(nil), v.FrozenValues...)
	return v
}

func cloneValues(v map[string]string) map[string]string {
	out := map[string]string{}
	maps.Copy(out, v)
	return out
}

func variableRow(row ec.SecretValue, id string) bool {
	return row.EnvironmentID == id && row.UserID == "" && row.ArtifactID == "" && (row.ArtifactKind == "" || row.ArtifactKind == variableKind)
}

func (m *MemoryRepository) ListEnvironments(context.Context) ([]ec.Environment, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]ec.Environment, 0, len(m.environments))
	for _, v := range m.environments {
		out = append(out, cloneEnvironment(v))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (m *MemoryRepository) GetEnvironment(_ context.Context, id string) (ec.Environment, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	v, ok := m.environments[id]
	if !ok {
		return ec.Environment{}, ec.ErrNotFound
	}
	return cloneEnvironment(v), nil
}

func (m *MemoryRepository) SaveEnvironment(_ context.Context, v ec.Environment, expected uint64) (ec.Environment, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	old, ok := m.environments[v.ID]
	if (!ok && expected != 0) || (ok && old.Revision != expected) {
		return ec.Environment{}, ec.ErrRevisionConflict
	}
	m.environments[v.ID] = cloneEnvironment(v)
	return v, nil
}

func (m *MemoryRepository) DeleteEnvironment(_ context.Context, id string, expected uint64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	old, ok := m.environments[id]
	if !ok {
		return ec.ErrNotFound
	}
	if old.Revision != expected {
		return ec.ErrRevisionConflict
	}
	delete(m.environments, id)
	for key, value := range m.values {
		if value.EnvironmentID == id {
			delete(m.values, key)
		}
	}
	return nil
}

func (m *MemoryRepository) ListValues(_ context.Context, e, u string, k ec.ArtifactKind, a string) ([]ec.SecretValue, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := []ec.SecretValue{}
	for _, v := range m.values {
		if v.EnvironmentID == e && v.UserID == u && v.ArtifactKind == k && v.ArtifactID == a {
			out = append(out, v)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out, nil
}

func (m *MemoryRepository) LoadValues(_ context.Context, e, u string, a ec.ArtifactRef, pk, ok []string) ([]ec.SecretValue, []string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if _, exists := m.environments[e]; !exists {
		return nil, nil, ec.ErrNotFound
	}
	out := []ec.SecretValue{}
	missing := []string{}
	for _, set := range []struct {
		keys       []string
		k          ec.ArtifactKind
		id, prefix string
		userID     string
	}{{pk, "", "", "platform.", ""}, {ok, a.Kind, a.ID, "artifact.", u}} {
		for _, key := range set.keys {
			v, exists := m.values[valueID(e, set.userID, set.k, set.id, key)]
			if !exists {
				missing = append(missing, set.prefix+key)
			} else {
				out = append(out, v)
			}
		}
	}
	sort.Strings(missing)
	return out, missing, nil
}

func (m *MemoryRepository) GetValue(_ context.Context, e, u string, k ec.ArtifactKind, a, key string) (ec.SecretValue, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	v, ok := m.values[valueID(e, u, k, a, key)]
	if !ok {
		return ec.SecretValue{}, ec.ErrNotFound
	}
	return v, nil
}

func (m *MemoryRepository) SaveValue(_ context.Context, v ec.SecretValue, expected uint64) (ec.SecretValue, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id := valueID(v.EnvironmentID, v.UserID, v.ArtifactKind, v.ArtifactID, v.Key)
	old, ok := m.values[id]
	if (!ok && expected != 0) || (ok && old.Revision != expected) {
		return ec.SecretValue{}, ec.ErrRevisionConflict
	}
	m.values[id] = v
	return v, nil
}

func (m *MemoryRepository) GetTemplate(_ context.Context, a ec.ArtifactRef) (ec.Template, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	v, ok := m.templates[artifactID(a)]
	if !ok {
		return ec.Template{}, ec.ErrNotFound
	}
	return cloneTemplate(v), nil
}

func (m *MemoryRepository) SaveTemplate(_ context.Context, v ec.Template, expected uint64) (ec.Template, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id := artifactID(v.Artifact)
	old, ok := m.templates[id]
	if (!ok && expected != 0) || (ok && old.Revision != expected) {
		return ec.Template{}, ec.ErrRevisionConflict
	}
	m.templates[id] = cloneTemplate(v)
	return cloneTemplate(v), nil
}

func (m *MemoryRepository) GetRelease(_ context.Context, a ec.ArtifactRef, version string) (ec.Release, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	v, ok := m.releases[artifactID(a)+"\x00"+version]
	if !ok {
		return ec.Release{}, ec.ErrNotFound
	}
	return cloneRelease(v), nil
}

func (m *MemoryRepository) ListReleases(_ context.Context, a ec.ArtifactRef) ([]ec.Release, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	prefix := artifactID(a) + "\x00"
	out := []ec.Release{}
	for id, v := range m.releases {
		if strings.HasPrefix(id, prefix) {
			out = append(out, cloneRelease(v))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PublishedAt.After(out[j].PublishedAt) })
	return out, nil
}

func (m *MemoryRepository) SaveRelease(_ context.Context, v ec.Release) (ec.Release, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id := artifactID(v.Artifact) + "\x00" + v.Version
	if _, ok := m.releases[id]; ok {
		return ec.Release{}, ec.ErrVersionExists
	}
	m.releases[id] = cloneRelease(v)
	return cloneRelease(v), nil
}

func (m *MemoryRepository) GetSnapshotByUseID(_ context.Context, subject, use string) (ec.UseSnapshot, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	v, ok := m.snapshots[subject+"\x00"+use]
	if !ok {
		return ec.UseSnapshot{}, ec.ErrNotFound
	}
	return cloneSnapshot(v), nil
}

func (m *MemoryRepository) SaveSnapshot(_ context.Context, v ec.UseSnapshot) (ec.UseSnapshot, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id := v.CreatedBy + "\x00" + v.UseID
	if old, ok := m.snapshots[id]; ok {
		return cloneSnapshot(old), nil
	}
	stored := cloneSnapshot(v)
	stored.RenderedContent = nil
	stored.MaskedRenderedContent = nil
	stored.Values = nil
	m.snapshots[id] = stored
	return cloneSnapshot(stored), nil
}

func (m *MemoryRepository) MutateVariables(ctx context.Context, id string, apply func([]ec.SecretValue) (ec.VariableMutation, error)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.environments[id]; !ok {
		return ec.ErrNotFound
	}
	rows := []ec.SecretValue{}
	for _, row := range m.values {
		if variableRow(row, id) {
			rows = append(rows, row)
		}
	}
	mutation, err := apply(rows)
	if err != nil {
		return err
	}
	m.applyVariableMutation(id, mutation)
	return nil
}

func (m *MemoryRepository) applyVariableMutation(id string, mutation ec.VariableMutation) {
	if mutation.DeleteKey != "" {
		for key, row := range m.values {
			if variableRow(row, id) && row.Key == mutation.DeleteKey {
				delete(m.values, key)
			}
		}
	}
	if row := mutation.Put; row != nil {
		m.values[valueID(id, "", variableKind, "", row.Key)] = *row
	}
}

func (m *MemoryRepository) MutateValuesForTest(apply func(ec.SecretValue) ec.SecretValue) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, row := range m.values {
		m.values[id] = apply(row)
	}
}

func (m *MemoryRepository) ValueCount() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.values)
}

func (m *MemoryRepository) DeleteValue(e, u string, k ec.ArtifactKind, a, key string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.values, valueID(e, u, k, a, key))
}

func (m *MemoryRepository) PutReleaseForTest(v ec.Release) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.releases[artifactID(v.Artifact)+"\x00"+v.Version] = cloneRelease(v)
}
