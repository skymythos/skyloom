// Package projectide owns short-lived preview grants for one personal runtime.
package projectide

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"sync"
	"time"

	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

const Lifetime = 30 * time.Minute

type Scope struct{ Workspace, Conversation string }

type View struct {
	Mode      string                          `json:"mode,omitempty"`
	BasePath  string                          `json:"basePath,omitempty"`
	PathMode  runnerv1.ProjectPreviewPathMode `json:"pathMode,omitempty"`
	ID        string                          `json:"id"`
	Port      int                             `json:"port"`
	URL       string                          `json:"url"`
	ExpiresAt time.Time                       `json:"expiresAt"`
}

type Grant struct {
	View
	Owner      string
	Scope      Scope
	Generation uint64
	Context    context.Context
	cancel     context.CancelFunc
}

type Registry struct {
	registrationMu sync.Mutex
	closed         bool
	mu             sync.Mutex
	grants         map[string]*Grant
	now            func() time.Time
}

func NewRegistry() *Registry { return &Registry{grants: make(map[string]*Grant), now: time.Now} }

func (r *Registry) List(owner string, scope Scope, generation uint64) []View {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.pruneLocked()
	views := []View{}
	for _, grant := range r.grants {
		if grant.Owner == owner && grant.Scope == scope && grant.Generation == generation && r.now().Before(grant.ExpiresAt) {
			views = append(views, grant.View)
		}
	}
	return views
}

var ErrCapacity = errors.New("preview capacity exceeded")

func (r *Registry) Revoke(owner string, scope Scope, id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.pruneLocked()
	grant := r.grants[id]
	if grant == nil || grant.Owner != owner || grant.Scope != scope {
		return false
	}
	grant.cancel()
	delete(r.grants, id)
	return true
}

func (r *Registry) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closed = true
	for id, grant := range r.grants {
		grant.cancel()
		delete(r.grants, id)
	}
}

func (r *Registry) pruneLocked() {
	for id, grant := range r.grants {
		if !r.now().Before(grant.ExpiresAt) {
			grant.cancel()
			if !r.now().Before(grant.ExpiresAt.Add(Lifetime)) {
				delete(r.grants, id)
			}
		}
	}
}

func AllowedPort(port int) bool {
	return runnerv1.AllowedProjectPreviewPort(port)
}

func randomID() (string, error) {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(value[:]), nil
}

var (
	ErrBaseConflict = errors.New("preview base conflict")
	ErrNotFound     = errors.New("preview not found")
	ErrExpired      = errors.New("preview expired")
	ErrGeneration   = errors.New("preview generation changed")
	ErrRevoked      = errors.New("preview revoked during registration")
)

// IssueEmbedded 串行检查绑定和登记，避免失败或并发登记改变另一会话的 Runner 路径语义。
func (r *Registry) IssueEmbedded(owner string, scope Scope, generation uint64, port int, base string, mode runnerv1.ProjectPreviewPathMode, register func() error) (View, error) {
	r.registrationMu.Lock()
	defer r.registrationMu.Unlock()
	if owner == "" || generation == 0 || !AllowedPort(port) || base == "" || (mode != runnerv1.ProjectPreviewStripBase && mode != runnerv1.ProjectPreviewPreserveBase) {
		return View{}, errors.New("invalid preview grant")
	}
	r.mu.Lock()
	previous, err := r.checkEmbeddedLocked(owner, scope, generation, port, base, mode)
	if err != nil {
		r.mu.Unlock()
		return View{}, err
	}
	if previous != nil && previous.Generation == generation && previous.PathMode == mode {
		view := previous.View
		r.mu.Unlock()
		return view, nil
	}
	r.mu.Unlock()
	id, err := randomID()
	if err != nil {
		return View{}, err
	}
	// Runner I/O 不持授权表锁；慢环境不能阻塞其他请求的撤销、到期检查和断链。
	if err := register(); err != nil {
		return View{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || previous != nil && r.grants[previous.ID] != previous {
		return View{}, ErrRevoked
	}
	// 提交前复验容量和到期状态。
	if _, err := r.checkEmbeddedLocked(owner, scope, generation, port, base, mode); err != nil {
		return View{}, err
	}
	for oldID, old := range r.grants {
		if old.Owner == owner && old.Scope == scope && old.Port == port {
			old.cancel()
			delete(r.grants, oldID)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), Lifetime)
	g := &Grant{View: View{ID: id, Port: port, URL: base, BasePath: base, PathMode: mode, Mode: "embedded-trusted", ExpiresAt: r.now().Add(Lifetime)}, Owner: owner, Scope: scope, Generation: generation, Context: ctx, cancel: cancel}
	r.grants[id] = g
	return g.View, nil
}

func (r *Registry) checkEmbeddedLocked(owner string, scope Scope, generation uint64, port int, base string, mode runnerv1.ProjectPreviewPathMode) (*Grant, error) {
	r.pruneLocked()
	if r.closed {
		return nil, ErrRevoked
	}
	var previous *Grant
	count := 0
	for _, g := range r.grants {
		if g.Owner != owner || !r.now().Before(g.ExpiresAt) {
			continue
		}
		count++
		if g.Port != port {
			continue
		}
		if g.Scope == scope {
			if previous == nil || g.Generation > previous.Generation || g.Generation == previous.Generation && g.ExpiresAt.After(previous.ExpiresAt) {
				previous = g
			}
			continue
		}
		if g.Generation == generation && (g.PathMode != mode || mode == runnerv1.ProjectPreviewPreserveBase && g.BasePath != base) {
			return nil, ErrBaseConflict
		}
	}
	if previous == nil && (count >= 16 || len(r.grants) >= 1024) {
		return nil, ErrCapacity
	}
	return previous, nil
}

func (r *Registry) LookupEmbedded(owner string, scope Scope, port int, generation uint64) (Grant, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var found *Grant
	for _, g := range r.grants {
		if g.Mode == "embedded-trusted" && g.Owner == owner && g.Scope == scope && g.Port == port && (found == nil || g.ExpiresAt.After(found.ExpiresAt)) {
			found = g
		}
	}
	if found == nil {
		return Grant{}, ErrNotFound
	}
	if !r.now().Before(found.ExpiresAt) {
		found.cancel()
		return Grant{}, ErrExpired
	}
	if found.Generation != generation {
		found.cancel()
		return Grant{}, ErrGeneration
	}
	return *found, nil
}
