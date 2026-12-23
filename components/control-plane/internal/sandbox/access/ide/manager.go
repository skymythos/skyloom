package ideaccess

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"sync"
	"time"
)

var (
	ErrInvalid       = errors.New("invalid IDE access request")
	ErrLeaseNotFound = errors.New("IDE access lease not found")
	ErrControlHeld   = errors.New("IDE control lease is held by another user")
	ErrForbidden     = errors.New("IDE access lease is forbidden")
)

const DefaultControlTTL = 30 * time.Second

type Scope struct {
	WorkspaceID       string `json:"workspaceId"`
	TaskID            string `json:"taskId"`
	RuntimeGeneration int    `json:"runtimeGeneration"`
	WorkNodeID        string `json:"workNodeId"`
	Attempt           int    `json:"attempt"`
}

func (s Scope) key() string {
	return s.WorkspaceID + "\x00" + s.TaskID + "\x00" + itoa(s.RuntimeGeneration) + "\x00" + s.WorkNodeID + "\x00" + itoa(s.Attempt)
}

func (s Scope) valid() bool {
	return s.WorkspaceID != "" && s.TaskID != "" && s.WorkNodeID != "" && s.RuntimeGeneration > 0 && s.Attempt > 0
}

func LaunchPath(scope Scope) string {
	return fmt.Sprintf("/runtime-ide/w/%s/tasks/%s/g/%d/worknodes/%s/attempts/%d/", url.PathEscape(scope.WorkspaceID), url.PathEscape(scope.TaskID), scope.RuntimeGeneration, url.PathEscape(scope.WorkNodeID), scope.Attempt)
}

func CookieName(scope Scope) string {
	digest := sha256.Sum256([]byte(LaunchPath(scope)))
	return fmt.Sprintf("fusion_ide_%x", digest[:8])
}

type Lease struct {
	ID          string    `json:"leaseId"`
	UserID      string    `json:"userId"`
	Scope       Scope     `json:"scope"`
	Mode        string    `json:"mode"`
	ExpiresAt   time.Time `json:"expiresAt"`
	ControlUser string    `json:"controlUserId,omitempty"`
}

type Manager struct {
	mu       sync.Mutex
	ttl      time.Duration
	now      func() time.Time
	leases   map[string]Lease
	controls map[string]string
}

func New(ttl time.Duration) *Manager {
	if ttl <= 0 {
		ttl = DefaultControlTTL
	}
	return &Manager{ttl: ttl, now: time.Now, leases: make(map[string]Lease), controls: make(map[string]string)}
}

func (m *Manager) Acquire(scope Scope, userID string) (Lease, error) {
	if !scope.valid() || userID == "" {
		return Lease{}, ErrInvalid
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.expireLocked()
	lease := Lease{ID: token(), UserID: userID, Scope: scope, Mode: "observe", ExpiresAt: m.now().Add(m.ttl)}
	if control := m.leases[m.controls[scope.key()]]; control.ID != "" {
		lease.ControlUser = control.UserID
	}
	m.leases[lease.ID] = lease
	return lease, nil
}

func (m *Manager) AcquireControl(leaseID, userID string, takeover bool) (Lease, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.expireLocked()
	lease, ok := m.leases[leaseID]
	if !ok {
		return Lease{}, ErrLeaseNotFound
	}
	if lease.UserID != userID {
		return Lease{}, ErrForbidden
	}
	scopeKey := lease.Scope.key()
	currentID := m.controls[scopeKey]
	if currentID != "" && currentID != leaseID {
		current := m.leases[currentID]
		if current.UserID != userID && !takeover {
			return Lease{}, ErrControlHeld
		}
		current.Mode = "observe"
		current.ControlUser = userID
		m.leases[currentID] = current
	}
	lease.Mode = "control"
	lease.ControlUser = userID
	lease.ExpiresAt = m.now().Add(m.ttl)
	m.leases[leaseID] = lease
	m.controls[scopeKey] = leaseID
	return lease, nil
}

func (m *Manager) ReleaseControl(leaseID, userID string) (Lease, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.expireLocked()
	lease, ok := m.leases[leaseID]
	if !ok {
		return Lease{}, ErrLeaseNotFound
	}
	if lease.UserID != userID {
		return Lease{}, ErrForbidden
	}
	if m.controls[lease.Scope.key()] == leaseID {
		delete(m.controls, lease.Scope.key())
	}
	lease.Mode = "observe"
	lease.ControlUser = ""
	m.leases[leaseID] = lease
	return lease, nil
}

func (m *Manager) Validate(scope Scope, leaseID, userID string, requireControl bool) (Lease, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.expireLocked()
	lease, ok := m.leases[leaseID]
	if !ok {
		return Lease{}, ErrLeaseNotFound
	}
	if lease.UserID != userID || lease.Scope != scope {
		return Lease{}, ErrForbidden
	}
	if requireControl && m.controls[scope.key()] != leaseID {
		return Lease{}, ErrForbidden
	}
	lease.ExpiresAt = m.now().Add(m.ttl)
	if control := m.leases[m.controls[scope.key()]]; control.ID != "" {
		lease.ControlUser = control.UserID
	} else {
		lease.ControlUser = ""
	}
	m.leases[leaseID] = lease
	return lease, nil
}

func (m *Manager) expireLocked() {
	now := m.now()
	for id, lease := range m.leases {
		if !lease.ExpiresAt.After(now) {
			delete(m.leases, id)
			if m.controls[lease.Scope.key()] == id {
				delete(m.controls, lease.Scope.key())
			}
		}
	}
}

func token() string {
	value := make([]byte, 24)
	if _, err := rand.Read(value); err != nil {
		panic("crypto/rand unavailable: " + err.Error())
	}
	return base64.RawURLEncoding.EncodeToString(value)
}

func itoa(value int) string {
	if value == 0 {
		return "0"
	}
	buffer := [24]byte{}
	index := len(buffer)
	for value > 0 {
		index--
		buffer[index] = byte('0' + value%10)
		value /= 10
	}
	return string(buffer[index:])
}
