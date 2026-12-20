// Package ratelimit 提供基于令牌桶与有界客户端状态表的高并发 HTTP 入口限流中间件。
package ratelimit

import (
	"math"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/resilience"
)

const (
	defaultMaxEntries = 4096
	defaultEntryTTL   = 10 * time.Minute
	overflowKey       = "__ratelimit_overflow__"
)

// Config 配置按客户端维度隔离的令牌桶限流策略。RatePerSec <= 0 时中间件直接透传。
type Config struct {
	RatePerSec float64
	Burst      int
	MaxEntries int
	EntryTTL   time.Duration
	KeyFunc    func(*http.Request) string
	Now        func() time.Time
}

type bucketEntry struct {
	bucket   *resilience.TokenBucket
	lastSeen time.Time
}

type store struct {
	mu         sync.Mutex
	cfg        Config
	buckets    map[string]*bucketEntry
	lastSweep  time.Time
	nowFn      func() time.Time
	keyFn      func(*http.Request) string
	maxEntries int
	entryTTL   time.Duration
}

// MiddlewareFromEnv 按环境变量 FUSION_API_RATE_LIMIT_RPS（与可选 FUSION_API_RATE_LIMIT_BURST）构造限流中间件。
// 未设置或非正数时返回直通处理器，避免影响高并发本地验证或已有默认吞吐行为。
func MiddlewareFromEnv(next http.Handler) http.Handler {
	rawRPS := strings.TrimSpace(os.Getenv("FUSION_API_RATE_LIMIT_RPS"))
	if rawRPS == "" {
		return next
	}
	rps, err := strconv.ParseFloat(rawRPS, 64)
	if err != nil || math.IsNaN(rps) || math.IsInf(rps, 0) || rps <= 0 {
		return next
	}
	burst := max(int(math.Ceil(rps*2)), 10)
	if rawBurst := strings.TrimSpace(os.Getenv("FUSION_API_RATE_LIMIT_BURST")); rawBurst != "" {
		if parsed, bErr := strconv.Atoi(rawBurst); bErr == nil && parsed > 0 {
			burst = parsed
		}
	}
	return Middleware(Config{RatePerSec: rps, Burst: burst}, next)
}

// Middleware 对满足条件的热点 HTTP 请求按客户端维度实施令牌桶限流。
func Middleware(cfg Config, next http.Handler) http.Handler {
	if next == nil {
		return http.NotFoundHandler()
	}
	if math.IsNaN(cfg.RatePerSec) || math.IsInf(cfg.RatePerSec, 0) || cfg.RatePerSec <= 0 {
		return next
	}
	st := newStore(cfg)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if shouldBypass(r) {
			next.ServeHTTP(w, r)
			return
		}
		if !st.allow(st.keyFn(r)) {
			w.Header().Set("Retry-After", "1")
			http.Error(w, "rate limit exceeded", http.StatusTooManyRequests)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func newStore(cfg Config) *store {
	if cfg.Burst <= 0 {
		cfg.Burst = max(int(math.Ceil(cfg.RatePerSec)), 1)
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	keyFn := cfg.KeyFunc
	if keyFn == nil {
		keyFn = defaultClientKey
	}
	maxEntries := cfg.MaxEntries
	if maxEntries <= 0 {
		maxEntries = defaultMaxEntries
	}
	entryTTL := cfg.EntryTTL
	if entryTTL <= 0 {
		entryTTL = defaultEntryTTL
	}
	return &store{
		cfg:        cfg,
		buckets:    make(map[string]*bucketEntry, min(maxEntries, 256)),
		lastSweep:  nowFn(),
		nowFn:      nowFn,
		keyFn:      keyFn,
		maxEntries: maxEntries,
		entryTTL:   entryTTL,
	}
}

func (s *store) allow(key string) bool {
	now := s.nowFn()
	s.mu.Lock()
	entry, ok := s.buckets[key]
	if !ok {
		if len(s.buckets) >= s.maxEntries || now.Sub(s.lastSweep) >= s.entryTTL {
			s.evictExpiredLocked(now)
		}
		if len(s.buckets) >= s.maxEntries {
			key = overflowKey
			entry, ok = s.buckets[key]
		}
		if !ok {
			entry = &bucketEntry{
				bucket:   resilience.NewTokenBucket(s.cfg.RatePerSec, s.cfg.Burst, s.nowFn),
				lastSeen: now,
			}
			s.buckets[key] = entry
		}
	}
	entry.lastSeen = now
	bucket := entry.bucket
	s.mu.Unlock()
	return bucket.Allow()
}

func (s *store) evictExpiredLocked(now time.Time) {
	cutoff := now.Add(-s.entryTTL)
	for k, entry := range s.buckets {
		if entry.lastSeen.Before(cutoff) {
			delete(s.buckets, k)
		}
	}
	s.lastSweep = now
}

func shouldBypass(r *http.Request) bool {
	if r == nil || r.Method == http.MethodOptions {
		return true
	}
	if r.Header.Get("Upgrade") != "" || strings.Contains(strings.ToLower(r.Header.Get("Connection")), "upgrade") {
		return true
	}
	switch r.URL.Path {
	case "/healthz", "/readyz", "/metrics":
		return true
	default:
		return false
	}
}

func defaultClientKey(r *http.Request) string {
	if r == nil {
		return "global"
	}
	if forwarded := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); forwarded != "" {
		first, _, _ := strings.Cut(forwarded, ",")
		if clientIP := strings.TrimSpace(first); clientIP != "" {
			return clientIP
		}
	}
	if host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr)); err == nil && host != "" {
		return host
	}
	if addr := strings.TrimSpace(r.RemoteAddr); addr != "" {
		return addr
	}
	return "global"
}
