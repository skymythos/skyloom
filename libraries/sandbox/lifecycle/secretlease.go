package sandbox

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	ErrSecretLeaseNotFound = errors.New("secret lease not found")
	ErrSecretLeaseAudience = errors.New("secret lease audience mismatch")
	ErrSecretLeaseExpired  = errors.New("secret lease expired")
	ErrSecretLeaseConsumed = errors.New("secret lease already consumed")
	ErrSecretLeaseRevoked  = errors.New("secret lease revoked")
)

// SecretMaterial is only returned to the exact recipient at exchange time. It
// must never be serialized into SandboxSpec, Handle, events, or logs.
type SecretMaterial map[string][]byte

// SecretLeaseBroker stores secret material behind opaque, short-lived lease
// references. Exchange is atomic so a one-time lease cannot be replayed.
type SecretLeaseBroker interface {
	Issue(context.Context, string, time.Duration, bool, SecretMaterial) (SecretLeaseRef, error)
	Exchange(context.Context, SecretLeaseRef, string) (SecretMaterial, error)
	PrepareBatch(context.Context, []SecretLeaseRef) (SecretLeasePreparation, error)
	CommitBatch(context.Context, string) error
	AbortBatch(context.Context, string) error
	Revoke(context.Context, string) error
}

type SecretLeasePreparation struct {
	ID        string
	Materials []SecretMaterial
}

type memorySecretLease struct {
	reference SecretLeaseRef
	material  SecretMaterial
	consumed  bool
	revoked   bool
	reserved  string
}

// MemorySecretLeaseBroker is a process-local reference implementation and
// test seam. Production multi-replica deployments must use a shared broker.
type MemorySecretLeaseBroker struct {
	mu     sync.Mutex
	now    func() time.Time
	leases map[string]*memorySecretLease
}

func NewMemorySecretLeaseBroker(now func() time.Time) *MemorySecretLeaseBroker {
	if now == nil {
		now = time.Now
	}
	return &MemorySecretLeaseBroker{now: now, leases: make(map[string]*memorySecretLease)}
}

func (b *MemorySecretLeaseBroker) Issue(ctx context.Context, audience string, ttl time.Duration, oneTime bool, material SecretMaterial) (SecretLeaseRef, error) {
	if err := ctx.Err(); err != nil {
		return SecretLeaseRef{}, err
	}
	audience = strings.TrimSpace(audience)
	if audience == "" {
		return SecretLeaseRef{}, errors.New("secret lease audience is required")
	}
	if ttl <= 0 {
		return SecretLeaseRef{}, errors.New("secret lease TTL must be positive")
	}
	cloned, err := cloneSecretMaterial(material)
	if err != nil {
		return SecretLeaseRef{}, err
	}
	idBytes := make([]byte, 24)
	if _, err := rand.Read(idBytes); err != nil {
		return SecretLeaseRef{}, errors.New("generate secret lease ID")
	}
	reference := SecretLeaseRef{
		LeaseID:   "lease_" + base64.RawURLEncoding.EncodeToString(idBytes),
		Audience:  audience,
		ExpiresAt: b.now().UTC().Add(ttl),
		OneTime:   oneTime,
		Bindings:  make([]string, 0, len(cloned)),
	}
	for name := range cloned {
		reference.Bindings = append(reference.Bindings, name)
	}
	sort.Strings(reference.Bindings)
	b.mu.Lock()
	b.leases[reference.LeaseID] = &memorySecretLease{reference: reference, material: cloned}
	b.mu.Unlock()
	return reference, nil
}

func (b *MemorySecretLeaseBroker) Exchange(ctx context.Context, reference SecretLeaseRef, audience string) (SecretMaterial, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	lease, ok := b.leases[reference.LeaseID]
	if !ok || reference.LeaseID == "" {
		return nil, ErrSecretLeaseNotFound
	}
	if lease.revoked {
		return nil, ErrSecretLeaseRevoked
	}
	if lease.reference.Audience != strings.TrimSpace(audience) || reference.Audience != lease.reference.Audience {
		return nil, ErrSecretLeaseAudience
	}
	if !sameLeaseExpiry(reference.ExpiresAt, lease.reference.ExpiresAt) || reference.OneTime != lease.reference.OneTime || !sameBindings(reference.Bindings, lease.reference.Bindings) {
		return nil, ErrSecretLeaseNotFound
	}
	if !b.now().Before(lease.reference.ExpiresAt) {
		return nil, ErrSecretLeaseExpired
	}
	if lease.consumed {
		return nil, ErrSecretLeaseConsumed
	}
	if lease.reserved != "" {
		return nil, ErrSecretLeaseConsumed
	}
	material, err := cloneSecretMaterial(lease.material)
	if err != nil {
		return nil, err
	}
	if lease.reference.OneTime {
		lease.consumed = true
		lease.material = nil
	}
	return material, nil
}

func (b *MemorySecretLeaseBroker) PrepareBatch(ctx context.Context, references []SecretLeaseRef) (SecretLeasePreparation, error) {
	if err := ctx.Err(); err != nil {
		return SecretLeasePreparation{}, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	idBytes := make([]byte, 24)
	if _, err := rand.Read(idBytes); err != nil {
		return SecretLeasePreparation{}, errors.New("generate secret lease reservation ID")
	}
	reservationID := "reservation_" + base64.RawURLEncoding.EncodeToString(idBytes)
	leases := make([]*memorySecretLease, len(references))
	for index, reference := range references {
		lease, err := b.exchangeable(reference, reference.Audience)
		if err != nil {
			return SecretLeasePreparation{}, err
		}
		if lease.reserved != "" {
			return SecretLeasePreparation{}, ErrSecretLeaseConsumed
		}
		leases[index] = lease
	}
	materials := make([]SecretMaterial, len(leases))
	for index, lease := range leases {
		material, err := cloneSecretMaterial(lease.material)
		if err != nil {
			return SecretLeasePreparation{}, err
		}
		materials[index] = material
	}
	for _, lease := range leases {
		lease.reserved = reservationID
	}
	return SecretLeasePreparation{ID: reservationID, Materials: materials}, nil
}

func (b *MemorySecretLeaseBroker) CommitBatch(ctx context.Context, reservationID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	var leases []*memorySecretLease
	for _, lease := range b.leases {
		if lease.reserved == reservationID {
			leases = append(leases, lease)
		}
	}
	if reservationID == "" || len(leases) == 0 {
		return ErrSecretLeaseNotFound
	}
	for _, lease := range leases {
		if lease.reference.OneTime {
			lease.consumed = true
			lease.material = nil
		}
		lease.reserved = ""
	}
	return nil
}

func (b *MemorySecretLeaseBroker) AbortBatch(ctx context.Context, reservationID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, lease := range b.leases {
		if lease.reserved == reservationID {
			lease.reserved = ""
		}
	}
	return nil
}

func (b *MemorySecretLeaseBroker) exchangeable(reference SecretLeaseRef, audience string) (*memorySecretLease, error) {
	lease, ok := b.leases[reference.LeaseID]
	if !ok || reference.LeaseID == "" {
		return nil, ErrSecretLeaseNotFound
	}
	if lease.revoked {
		return nil, ErrSecretLeaseRevoked
	}
	if lease.reference.Audience != strings.TrimSpace(audience) || reference.Audience != lease.reference.Audience {
		return nil, ErrSecretLeaseAudience
	}
	if !sameLeaseExpiry(reference.ExpiresAt, lease.reference.ExpiresAt) || reference.OneTime != lease.reference.OneTime || !sameBindings(reference.Bindings, lease.reference.Bindings) {
		return nil, ErrSecretLeaseNotFound
	}
	if !b.now().Before(lease.reference.ExpiresAt) {
		return nil, ErrSecretLeaseExpired
	}
	if lease.consumed {
		return nil, ErrSecretLeaseConsumed
	}
	if lease.reserved != "" {
		return nil, ErrSecretLeaseConsumed
	}
	return lease, nil
}

// The legacy Sandbox provider V1 API serializes lease expiry as Unix
// milliseconds. Compare at the
// public protocol precision so a valid in-process reference survives a gRPC
// round trip without weakening the remaining audience, replay, and binding
// fences.
func sameLeaseExpiry(left, right time.Time) bool {
	return left.UnixMilli() == right.UnixMilli()
}

func sameBindings(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	values := make(map[string]int, len(left))
	for _, value := range left {
		values[value]++
	}
	for _, value := range right {
		values[value]--
		if values[value] < 0 {
			return false
		}
	}
	return true
}

func (b *MemorySecretLeaseBroker) Revoke(ctx context.Context, leaseID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if lease, ok := b.leases[strings.TrimSpace(leaseID)]; ok {
		lease.revoked = true
	}
	return nil
}

func cloneSecretMaterial(material SecretMaterial) (SecretMaterial, error) {
	if len(material) == 0 {
		return nil, errors.New("secret lease material is required")
	}
	cloned := make(SecretMaterial, len(material))
	for key, value := range material {
		if strings.TrimSpace(key) == "" || len(value) == 0 {
			return nil, errors.New("secret lease material contains an empty name or value")
		}
		cloned[key] = append([]byte(nil), value...)
	}
	return cloned, nil
}
