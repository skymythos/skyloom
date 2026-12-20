// Package grpcpool provides a lightweight concurrency-safe gRPC ClientConn pool
// keyed by (scheme, host) with idle expiration, explicit host eviction, and
// clean component shutdown.
package grpcpool

import (
	"errors"
	"net/url"
	"strings"
	"sync"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/connectivity"
)

const (
	defaultIdleTimeout = 5 * time.Minute
	maxSweepInterval   = time.Minute
	minSweepInterval   = 10 * time.Millisecond
)

var (
	// ErrInvalidTarget indicates an empty scheme or host when acquiring a connection.
	ErrInvalidTarget = errors.New("grpcpool: invalid scheme or host")
	// ErrPoolClosed indicates the connection pool has already been closed.
	ErrPoolClosed = errors.New("grpcpool: pool is closed")
)

// Key uniquely identifies a pooled gRPC endpoint by scheme and host.
type Key struct {
	Scheme string
	Host   string
}

// Config configures idle eviction and clock behavior for a Pool.
type Config struct {
	IdleTimeout   time.Duration
	SweepInterval time.Duration
	Now           func() time.Time
}

type entry struct {
	conn     *grpc.ClientConn
	lastUsed time.Time
	inUse    int
	evicted  bool
}

// Pool caches and reuses *grpc.ClientConn instances by (scheme, host).
type Pool struct {
	mu            sync.Mutex
	idleTimeout   time.Duration
	sweepInterval time.Duration
	now           func() time.Time
	entries       map[Key]*entry
	closed        bool
	sweeping      bool
	stopCh        chan struct{}
}

// New constructs a Pool with a 5-minute default idle timeout.
func New(cfg Config) *Pool {
	idle := cfg.IdleTimeout
	if idle <= 0 {
		idle = defaultIdleTimeout
	}
	sweep := cfg.SweepInterval
	if sweep <= 0 {
		sweep = min(max(idle/2, minSweepInterval), maxSweepInterval)
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	return &Pool{
		idleTimeout:   idle,
		sweepInterval: sweep,
		now:           nowFn,
		entries:       make(map[Key]*entry),
	}
}

// Acquire returns a pooled *grpc.ClientConn for (scheme, host) and a release
// callback that must be invoked when the caller finishes using the connection.
func (p *Pool) Acquire(scheme, host, target string, dialOpts ...grpc.DialOption) (*grpc.ClientConn, func(), error) {
	key := Key{
		Scheme: strings.ToLower(strings.TrimSpace(scheme)),
		Host:   strings.TrimSpace(host),
	}
	if key.Scheme == "" || key.Host == "" {
		return nil, nil, ErrInvalidTarget
	}
	if strings.TrimSpace(target) == "" {
		target = "passthrough:///" + key.Host
	}

	if conn, release, stale, err := p.tryReuse(key); err != nil || conn != nil {
		closeIdleConns(stale)
		return conn, release, err
	}

	conn, err := grpc.NewClient(target, dialOpts...)
	if err != nil {
		return nil, nil, err
	}
	return p.commitDialed(key, conn)
}

func (p *Pool) tryReuse(key Key) (*grpc.ClientConn, func(), []*grpc.ClientConn, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil, nil, nil, ErrPoolClosed
	}
	ent := p.entries[key]
	if ent == nil {
		return nil, nil, nil, nil
	}
	if ent.conn.GetState() == connectivity.Shutdown {
		delete(p.entries, key)
		return nil, nil, markEvictedLocked(ent), nil
	}
	ent.inUse++
	ent.lastUsed = p.now()
	return ent.conn, p.makeRelease(key, ent), nil, nil
}

func (p *Pool) commitDialed(key Key, conn *grpc.ClientConn) (*grpc.ClientConn, func(), error) {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		_ = conn.Close()
		return nil, nil, ErrPoolClosed
	}
	var toClose []*grpc.ClientConn
	if existing := p.entries[key]; existing != nil {
		if existing.conn.GetState() != connectivity.Shutdown {
			existing.inUse++
			existing.lastUsed = p.now()
			release := p.makeRelease(key, existing)
			p.mu.Unlock()
			_ = conn.Close()
			return existing.conn, release, nil
		}
		delete(p.entries, key)
		toClose = markEvictedLocked(existing)
	}
	ent := &entry{conn: conn, lastUsed: p.now(), inUse: 1}
	p.entries[key] = ent
	p.startSweeperLocked()
	release := p.makeRelease(key, ent)
	p.mu.Unlock()

	closeIdleConns(toClose)
	return conn, release, nil
}

func (p *Pool) makeRelease(key Key, ent *entry) func() {
	var once sync.Once
	return func() {
		once.Do(func() {
			p.releaseEntry(key, ent)
		})
	}
}

func (p *Pool) releaseEntry(key Key, ent *entry) {
	p.mu.Lock()
	if ent.inUse > 0 {
		ent.inUse--
	}
	ent.lastUsed = p.now()
	var toClose *grpc.ClientConn
	if ent.inUse == 0 && (ent.evicted || p.closed) {
		toClose = ent.conn
		if p.entries != nil && p.entries[key] == ent {
			delete(p.entries, key)
		}
	}
	p.mu.Unlock()
	if toClose != nil {
		_ = toClose.Close()
	}
}

// Evict removes all pooled connections matching host and closes idle ones immediately;
// active connections are closed once their final holder releases them.
func (p *Pool) Evict(host string) {
	if p == nil {
		return
	}
	normalized := normalizeHost(host)
	if normalized == "" {
		return
	}
	p.mu.Lock()
	var toClose []*grpc.ClientConn
	for k, ent := range p.entries {
		if k.Host == normalized {
			delete(p.entries, k)
			toClose = append(toClose, markEvictedLocked(ent)...)
		}
	}
	p.mu.Unlock()
	closeIdleConns(toClose)
}

// Close closes the pool and all idle connections; active connections are closed on release.
func (p *Pool) Close() error {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil
	}
	p.closed = true
	if p.stopCh != nil {
		close(p.stopCh)
		p.stopCh = nil
	}
	var toClose []*grpc.ClientConn
	for _, ent := range p.entries {
		toClose = append(toClose, markEvictedLocked(ent)...)
	}
	p.entries = nil
	p.mu.Unlock()
	return closeConns(toClose)
}

// Len returns the number of currently tracked endpoints in the pool.
func (p *Pool) Len() int {
	if p == nil {
		return 0
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.entries)
}

func (p *Pool) startSweeperLocked() {
	if p.sweeping || p.closed {
		return
	}
	p.sweeping = true
	p.stopCh = make(chan struct{})
	go p.sweepLoop(p.stopCh)
}

func (p *Pool) sweepLoop(stopCh <-chan struct{}) {
	ticker := time.NewTicker(p.sweepInterval)
	defer ticker.Stop()
	for {
		select {
		case <-stopCh:
			return
		case <-ticker.C:
			if p.sweepOnce() {
				return
			}
		}
	}
}

func (p *Pool) sweepOnce() bool {
	p.mu.Lock()
	if p.closed {
		p.sweeping = false
		p.mu.Unlock()
		return true
	}
	now := p.now()
	var toClose []*grpc.ClientConn
	for k, ent := range p.entries {
		if ent.inUse == 0 && !ent.lastUsed.IsZero() && now.Sub(ent.lastUsed) >= p.idleTimeout {
			delete(p.entries, k)
			toClose = append(toClose, ent.conn)
		}
	}
	stop := len(p.entries) == 0
	if stop {
		p.sweeping = false
		if p.stopCh != nil {
			close(p.stopCh)
			p.stopCh = nil
		}
	}
	p.mu.Unlock()

	closeIdleConns(toClose)
	return stop
}

func markEvictedLocked(ent *entry) []*grpc.ClientConn {
	ent.evicted = true
	if ent.inUse == 0 {
		return []*grpc.ClientConn{ent.conn}
	}
	return nil
}

func normalizeHost(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if strings.Contains(trimmed, "://") {
		if u, err := url.Parse(trimmed); err == nil && u.Host != "" {
			return u.Host
		}
	}
	return trimmed
}

func closeIdleConns(conns []*grpc.ClientConn) {
	for _, conn := range conns {
		if conn == nil {
			continue
		}
		_ = conn.Close()
	}
}

func closeConns(conns []*grpc.ClientConn) error {
	var errs []error
	for _, conn := range conns {
		if conn == nil {
			continue
		}
		if err := conn.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
