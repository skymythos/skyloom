package remotetask

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"testing"
	"time"
)

func TestConversationCloneEgressRejectsPrivateAndCredentialAuthorities(t *testing.T) {
	for _, address := range []string{"127.0.0.1", "169.254.169.254", "10.0.0.1", "100.64.0.1", "64:ff9b::a00:1", "2002:0a00:0001::"} {
		manager := &Manager{gitProxyAddress: "control-plane:8082", now: time.Now, cloneLeases: make(map[[32]byte]*conversationCloneEgressLease), cloneResolveIPs: func(context.Context, string) ([]net.IP, error) { return []net.IP{net.ParseIP(address)}, nil }}
		remote, _ := url.Parse("https://github.com/example/repo.git")
		if _, err := manager.IssueConversationCloneEgress(t.Context(), "owner", "sandbox", 1, remote); err == nil {
			t.Fatalf("non-public resolution %s received an egress lease", address)
		}
	}
	manager := &Manager{gitProxyAddress: "control-plane:8082", now: time.Now, cloneLeases: make(map[[32]byte]*conversationCloneEgressLease)}
	manager.cloneResolveIPs = func(context.Context, string) ([]net.IP, error) { return []net.IP{net.ParseIP("93.184.216.34")}, nil }
	remote, _ := url.Parse("https://user:secret@github.com/example/repo.git")
	if _, err := manager.IssueConversationCloneEgress(t.Context(), "owner", "sandbox", 1, remote); err == nil {
		t.Fatal("credential URL received an egress lease")
	}
	remote, _ = url.Parse("ssh://git@github.com:2222/example/repo.git")
	if _, err := manager.IssueConversationCloneEgress(t.Context(), "owner", "sandbox", 1, remote); err == nil {
		t.Fatal("non-standard SSH port received an egress lease")
	}
}

func TestConversationCloneEgressPinsDNSLimitsConnectionsAndRevokes(t *testing.T) {
	resolved := 0
	var dialed []string
	var peers []net.Conn
	manager := &Manager{
		gitProxyAddress: "control-plane:8082", now: time.Now, cloneLeases: make(map[[32]byte]*conversationCloneEgressLease),
		cloneResolveIPs: func(context.Context, string) ([]net.IP, error) {
			resolved++
			return []net.IP{net.ParseIP("93.184.216.34")}, nil
		},
		cloneDialContext: func(_ context.Context, _, address string) (net.Conn, error) {
			client, peer := net.Pipe()
			dialed = append(dialed, address)
			peers = append(peers, peer)
			return client, nil
		},
	}
	remote, _ := url.Parse("ssh://git@github.com/example/repo.git")
	issued, err := manager.IssueConversationCloneEgress(t.Context(), "owner", "sandbox", 7, remote)
	if err != nil {
		t.Fatal(err)
	}
	lease := manager.conversationCloneLease(issued.Username, issued.Token)
	if lease == nil || lease.ownerID != "owner" || lease.sandboxID != "sandbox" || lease.generation != 7 || lease.authority != "github.com:22" {
		t.Fatalf("lease = %#v", lease)
	}
	manager.cloneResolveIPs = func(context.Context, string) ([]net.IP, error) {
		resolved++
		return []net.IP{net.ParseIP("127.0.0.1")}, nil
	}
	connections := make([]net.Conn, 0, conversationCloneMaxConnections)
	for i := 0; i < conversationCloneMaxConnections; i++ {
		connection, dialErr := lease.dial(t.Context(), time.Now().UTC())
		if dialErr != nil {
			t.Fatal(dialErr)
		}
		connections = append(connections, connection)
	}
	if _, dialErr := lease.dial(t.Context(), time.Now().UTC()); dialErr == nil {
		t.Fatal("ninth concurrent connection was allowed")
	}
	if resolved != 1 {
		t.Fatalf("DNS was resolved %d times after issue", resolved)
	}
	for _, address := range dialed {
		if address != "93.184.216.34:22" {
			t.Fatalf("dial was not pinned: %q", address)
		}
	}
	if err = issued.Release(t.Context()); err != nil {
		t.Fatal(err)
	}
	if manager.conversationCloneLease(issued.Username, issued.Token) != nil {
		t.Fatal("released token remained valid")
	}
	for _, connection := range connections {
		if _, writeErr := connection.Write([]byte("x")); writeErr == nil {
			t.Fatal("release did not close active connection")
		}
	}
	for _, peer := range peers {
		_ = peer.Close()
	}
}

func TestManagedRoleEgressHasIndependentTwoHourMaximumTTL(t *testing.T) {
	now := time.Now().UTC()
	manager := &Manager{gitProxyAddress: "control-plane:8082", now: func() time.Time { return now }, managedRoleLeaseTTL: managedRoleEgressLeaseTTL + 15*time.Minute, cloneLeases: make(map[[32]byte]*conversationCloneEgressLease), cloneResolveIPs: func(context.Context, string) ([]net.IP, error) { return []net.IP{net.ParseIP("93.184.216.34")}, nil }}
	remote, _ := url.Parse("https://mcp.example.com/mcp")
	issued, err := manager.IssueManagedRoleEgress(t.Context(), "owner", "environment", 1, remote)
	if err != nil {
		t.Fatal(err)
	}
	lease := manager.conversationCloneLease(issued.Username, issued.Token)
	if lease == nil || !lease.expiresAt.Equal(now.Add(managedRoleEgressLeaseTTL)) {
		t.Fatalf("managed lease TTL = %#v", lease)
	}
	_ = issued.Release(t.Context())
}

func TestConversationCloneEgressExpiresAtThreeMinutes(t *testing.T) {
	now := time.Date(2026, 9, 7, 1, 2, 3, 0, time.UTC)
	manager := &Manager{gitProxyAddress: "control-plane:8082", now: func() time.Time { return now }, cloneLeases: make(map[[32]byte]*conversationCloneEgressLease), cloneResolveIPs: func(context.Context, string) ([]net.IP, error) { return []net.IP{net.ParseIP("93.184.216.34")}, nil }, cloneDialContext: func(context.Context, string, string) (net.Conn, error) { return nil, errors.New("unused") }}
	remote, _ := url.Parse("https://github.com/example/repo.git")
	issued, err := manager.IssueConversationCloneEgress(t.Context(), "owner", "sandbox", 1, remote)
	if err != nil {
		t.Fatal(err)
	}
	if manager.conversationCloneLease(issued.Username, issued.Token) == nil {
		t.Fatal("fresh lease missing")
	}
	now = now.Add(3 * time.Minute)
	if manager.conversationCloneLease(issued.Username, issued.Token) != nil {
		t.Fatal("three-minute lease remained valid")
	}
}

func TestConversationCloneEgressTimerClosesActiveTunnel(t *testing.T) {
	var peer net.Conn
	manager := &Manager{
		gitProxyAddress: "control-plane:8082", now: time.Now, cloneLeaseTTL: 20 * time.Millisecond,
		cloneLeases:     make(map[[32]byte]*conversationCloneEgressLease),
		cloneResolveIPs: func(context.Context, string) ([]net.IP, error) { return []net.IP{net.ParseIP("93.184.216.34")}, nil },
		cloneDialContext: func(context.Context, string, string) (net.Conn, error) {
			client, remote := net.Pipe()
			peer = remote
			return client, nil
		},
	}
	remote, _ := url.Parse("https://github.com/example/repo.git")
	issued, err := manager.IssueConversationCloneEgress(t.Context(), "owner", "sandbox", 1, remote)
	if err != nil {
		t.Fatal(err)
	}
	lease := manager.conversationCloneLease(issued.Username, issued.Token)
	connection, err := lease.dial(t.Context(), time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	testPollUntil(t, time.Second, 5*time.Millisecond, func() bool {
		_, writeErr := connection.Write([]byte("x"))
		return writeErr != nil
	}, func() {
		t.Fatal("expired lease did not close active connection")
	})
	if manager.conversationCloneLease(issued.Username, issued.Token) != nil {
		t.Fatal("expired lease remained registered")
	}
}

func TestRemoveProxyHopHeadersRemovesConnectionNamedSecrets(t *testing.T) {
	header := http.Header{"Connection": {"X-Secret, Upgrade"}, "X-Secret": {"credential"}, "Upgrade": {"websocket"}, "Proxy-Authorization": {"secret"}}
	removeProxyHopHeaders(header)
	for _, name := range []string{"Connection", "X-Secret", "Upgrade", "Proxy-Authorization"} {
		if header.Get(name) != "" {
			t.Fatalf("hop header %s survived", name)
		}
	}
}
