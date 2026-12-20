package grpcpool

import (
	"context"
	"errors"
	"net"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/connectivity"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"
)

func TestPoolReuseEvictIdleSweepAndClose(t *testing.T) {
	t.Parallel()

	nowMu := sync.Mutex{}
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	advance := func(d time.Duration) {
		nowMu.Lock()
		now = now.Add(d)
		nowMu.Unlock()
	}

	pool := New(Config{
		IdleTimeout:   5 * time.Minute,
		SweepInterval: 15 * time.Millisecond,
		Now: func() time.Time {
			nowMu.Lock()
			defer nowMu.Unlock()
			return now
		},
	})
	defer func() { _ = pool.Close() }()

	lis := bufconn.Listen(1 << 20)
	defer func() { _ = lis.Close() }()
	dialOpt := grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return lis.Dial() })
	creds := grpc.WithTransportCredentials(insecure.NewCredentials())

	// Same (scheme, host) reuses the exact same *grpc.ClientConn.
	c1, rel1, err := pool.Acquire("http", "sandbox-a:8080", "passthrough:///sandbox-a:8080", creds, dialOpt)
	if err != nil {
		t.Fatalf("Acquire 1: %v", err)
	}
	c2, rel2, err := pool.Acquire("HTTP", "sandbox-a:8080", "passthrough:///sandbox-a:8080", creds, dialOpt)
	if err != nil {
		t.Fatalf("Acquire 2: %v", err)
	}
	if c1 != c2 {
		t.Fatal("expected pooled connection reuse for matching (scheme, host)")
	}
	if pool.Len() != 1 {
		t.Fatalf("pool.Len() = %d, want 1", pool.Len())
	}

	// Different scheme uses separate entry even with same host.
	cTLS, relTLS, err := pool.Acquire("https", "sandbox-a:8080", "passthrough:///sandbox-a:8080", creds, dialOpt)
	if err != nil {
		t.Fatalf("Acquire https: %v", err)
	}
	if cTLS == c1 || pool.Len() != 2 {
		t.Fatalf("expected separate entry per scheme, len=%d", pool.Len())
	}

	// Evict removes host entries; active connection closes only after last holder releases.
	pool.Evict("sandbox-a:8080")
	if pool.Len() != 0 {
		t.Fatalf("pool.Len() after Evict = %d, want 0", pool.Len())
	}
	if c1.GetState() == connectivity.Shutdown {
		t.Fatal("expected active evicted connection to remain open until holders release")
	}
	rel1()
	if c1.GetState() == connectivity.Shutdown {
		t.Fatal("expected active evicted connection to remain open while second holder active")
	}
	rel2()
	if c1.GetState() != connectivity.Shutdown {
		t.Fatal("expected evicted connection to close once last holder released")
	}
	relTLS()
	if cTLS.GetState() != connectivity.Shutdown {
		t.Fatal("expected https evicted connection to close on release")
	}

	// Idle sweep closes connections unused for > 5 minutes.
	cIdle, relIdle, err := pool.Acquire("http", "sandbox-b:8080", "passthrough:///sandbox-b:8080", creds, dialOpt)
	if err != nil {
		t.Fatalf("Acquire idle: %v", err)
	}
	relIdle()
	advance(6 * time.Minute)
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.NewTimer(time.Second)
	defer deadline.Stop()
	for pool.Len() != 0 {
		select {
		case <-deadline.C:
			goto doneSweep
		case <-ticker.C:
		}
	}
doneSweep:
	if pool.Len() != 0 || cIdle.GetState() != connectivity.Shutdown {
		t.Fatalf("expected idle connection to be swept and closed, len=%d state=%v", pool.Len(), cIdle.GetState())
	}

	// Close shuts down remaining idle connections and rejects further Acquire.
	cFinal, relFinal, err := pool.Acquire("http", "sandbox-c:8080", "passthrough:///sandbox-c:8080", creds, dialOpt)
	if err != nil {
		t.Fatalf("Acquire final: %v", err)
	}
	relFinal()
	if err := pool.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if cFinal.GetState() != connectivity.Shutdown {
		t.Fatal("expected Close to shutdown pooled connection")
	}
	if _, _, err := pool.Acquire("http", "sandbox-c:8080", "", creds, dialOpt); !errors.Is(err, ErrPoolClosed) {
		t.Fatalf("Acquire after Close error = %v, want ErrPoolClosed", err)
	}
}

func TestPoolConcurrentAcquireAndEvict(t *testing.T) {
	t.Parallel()
	pool := New(Config{IdleTimeout: time.Minute, SweepInterval: 10 * time.Millisecond})
	defer func() { _ = pool.Close() }()

	creds := grpc.WithTransportCredentials(insecure.NewCredentials())
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := range 40 {
				host := "127.0.0.1:18080"
				if i%3 == 0 {
					host = "127.0.0.1:18081"
				}
				conn, rel, err := pool.Acquire("http", host, "passthrough:///"+host, creds)
				if err != nil {
					t.Errorf("Acquire: %v", err)
					return
				}
				if conn == nil {
					t.Error("expected non-nil conn")
					return
				}
				if i%11 == 0 {
					pool.Evict(host)
				}
				rel()
			}
		}(g)
	}
	wg.Wait()
}

func BenchmarkGRPCPoolAcquireVsNewClient(b *testing.B) {
	creds := grpc.WithTransportCredentials(insecure.NewCredentials())
	b.Run("NewClientPerCall", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			conn, err := grpc.NewClient("passthrough:///127.0.0.1:19001", creds)
			if err != nil {
				b.Fatal(err)
			}
			_ = conn.Close()
		}
	})
	b.Run("PoolReuse", func(b *testing.B) {
		pool := New(Config{})
		b.Cleanup(func() { _ = pool.Close() })
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			_, rel, err := pool.Acquire("http", "127.0.0.1:19001", "passthrough:///127.0.0.1:19001", creds)
			if err != nil {
				b.Fatal(err)
			}
			rel()
		}
	})
}
