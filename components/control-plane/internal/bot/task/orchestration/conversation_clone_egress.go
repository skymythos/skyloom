package remotetask

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
)

const (
	conversationCloneLeaseTTL       = 3 * time.Minute
	managedRoleEgressLeaseTTL       = 2 * time.Hour
	conversationCloneMaxConnections = 8
)

type CloneEgressLease struct {
	ProxyAddress string
	Username     string
	Token        string
	Release      func(context.Context) error
}

// IssueManagedRoleEgress gives one managed Role Agent Remote MCP the same
// DNS-pinned, public-address-only proxy lease used for conversation cloning.
// It intentionally retains the three-minute cap and existing proxy route;
// managed execution never fabricates a Task record or a task MCP token.
func (m *Manager) IssueManagedRoleEgress(ctx context.Context, ownerID, environmentID string, generation uint64, remote *url.URL) (CloneEgressLease, error) {
	return m.issueConversationCloneEgress(ctx, ownerID, environmentID, generation, remote, m.managedRoleLeaseTTL, managedRoleEgressLeaseTTL)
}

type conversationCloneEgressLease struct {
	mu                      sync.Mutex
	id, ownerID, sandboxID  string
	generation              uint64
	scheme, authority, port string
	addresses               []net.IP
	dialContext             func(context.Context, string, string) (net.Conn, error)
	expiresAt               time.Time
	revoked                 bool
	pending                 int
	connections             map[net.Conn]struct{}
	timer                   *time.Timer
}

func (m *Manager) IssueConversationCloneEgress(ctx context.Context, ownerID, sandboxID string, generation uint64, remote *url.URL) (CloneEgressLease, error) {
	return m.issueConversationCloneEgress(ctx, ownerID, sandboxID, generation, remote, m.cloneLeaseTTL, conversationCloneLeaseTTL)
}

func (m *Manager) issueConversationCloneEgress(ctx context.Context, ownerID, sandboxID string, generation uint64, remote *url.URL, configuredTTL, maximumTTL time.Duration) (CloneEgressLease, error) {
	ownerID, sandboxID = strings.TrimSpace(ownerID), strings.TrimSpace(sandboxID)
	if m == nil || ownerID == "" || sandboxID == "" || generation == 0 || remote == nil || remote.RawQuery != "" || remote.Fragment != "" || strings.TrimSpace(remote.Hostname()) == "" {
		return CloneEgressLease{}, errors.New("invalid conversation clone egress request")
	}
	scheme := strings.ToLower(remote.Scheme)
	if remote.User != nil {
		_, hasPassword := remote.User.Password()
		if scheme != "ssh" || remote.User.Username() == "" || hasPassword {
			return CloneEgressLease{}, errors.New("invalid conversation clone egress request")
		}
	}
	port := remote.Port()
	switch scheme {
	case "http":
		if port == "" {
			port = "80"
		}
	case "https":
		if port == "" {
			port = "443"
		}
	case "ssh":
		if port == "" {
			port = "22"
		}
		if port != "22" {
			return CloneEgressLease{}, errors.New("conversation clone SSH egress requires port 22")
		}
	default:
		return CloneEgressLease{}, errors.New("unsupported conversation clone egress scheme")
	}
	resolver := m.cloneResolveIPs
	if resolver == nil {
		resolver = func(ctx context.Context, host string) ([]net.IP, error) {
			return net.DefaultResolver.LookupIP(ctx, "ip", host)
		}
	}
	addresses, err := resolver(ctx, remote.Hostname())
	if err != nil || len(addresses) == 0 {
		return CloneEgressLease{}, errors.New("resolve conversation clone egress authority")
	}
	pinned := make([]net.IP, 0, len(addresses))
	for _, address := range addresses {
		if !publicCloneEgressIP(address) {
			return CloneEgressLease{}, errors.New("conversation clone egress authority is not public")
		}
		pinned = append(pinned, append(net.IP(nil), address...))
	}
	identityBytes, tokenBytes := make([]byte, 18), make([]byte, 32)
	if _, err = rand.Read(identityBytes); err != nil {
		return CloneEgressLease{}, err
	}
	if _, err = rand.Read(tokenBytes); err != nil {
		return CloneEgressLease{}, err
	}
	id := "clone-" + base64.RawURLEncoding.EncodeToString(identityBytes)
	token := base64.RawURLEncoding.EncodeToString(tokenBytes)
	ttl := configuredTTL
	if ttl <= 0 || ttl > maximumTTL {
		ttl = maximumTTL
	}
	lease := &conversationCloneEgressLease{
		id: id, ownerID: ownerID, sandboxID: sandboxID, generation: generation,
		scheme: scheme, authority: net.JoinHostPort(strings.ToLower(remote.Hostname()), port), port: port,
		addresses: pinned, dialContext: m.cloneDialContext, expiresAt: m.nowTime().Add(ttl), connections: make(map[net.Conn]struct{}),
	}
	if lease.dialContext == nil {
		lease.dialContext = (&net.Dialer{Timeout: 10 * time.Second}).DialContext
	}
	digest := sha256.Sum256([]byte(token))
	m.cloneLeasesMu.Lock()
	if m.cloneLeases == nil {
		m.cloneLeases = make(map[[sha256.Size]byte]*conversationCloneEgressLease)
	}
	lease.timer = time.AfterFunc(ttl, func() {
		m.cloneLeasesMu.Lock()
		if m.cloneLeases[digest] == lease {
			delete(m.cloneLeases, digest)
		}
		m.cloneLeasesMu.Unlock()
		lease.revoke()
	})
	m.cloneLeases[digest] = lease
	m.cloneLeasesMu.Unlock()
	var releaseOnce sync.Once
	return CloneEgressLease{ProxyAddress: m.gitProxyAddress, Username: id, Token: token, Release: func(context.Context) error {
		releaseOnce.Do(func() {
			m.cloneLeasesMu.Lock()
			delete(m.cloneLeases, digest)
			m.cloneLeasesMu.Unlock()
			lease.revoke()
		})
		return nil
	}}, nil
}

func (m *Manager) nowTime() time.Time {
	if m.now != nil {
		return m.now().UTC()
	}
	return time.Now().UTC()
}

func (m *Manager) conversationCloneLease(username, token string) *conversationCloneEgressLease {
	if m == nil || username == "" || token == "" {
		return nil
	}
	digest := sha256.Sum256([]byte(token))
	m.cloneLeasesMu.RLock()
	lease := m.cloneLeases[digest]
	m.cloneLeasesMu.RUnlock()
	if lease == nil || lease.id != username || !lease.usable(m.nowTime()) {
		if lease != nil {
			m.cloneLeasesMu.Lock()
			if m.cloneLeases[digest] == lease {
				delete(m.cloneLeases, digest)
			}
			m.cloneLeasesMu.Unlock()
		}
		return nil
	}
	return lease
}

func (m *Manager) closeConversationCloneLeases() {
	m.cloneLeasesMu.Lock()
	leases := make([]*conversationCloneEgressLease, 0, len(m.cloneLeases))
	for digest, lease := range m.cloneLeases {
		leases = append(leases, lease)
		delete(m.cloneLeases, digest)
	}
	m.cloneLeasesMu.Unlock()
	for _, lease := range leases {
		lease.revoke()
	}
}

func (lease *conversationCloneEgressLease) usable(now time.Time) bool {
	lease.mu.Lock()
	if !lease.revoked && now.Before(lease.expiresAt) {
		lease.mu.Unlock()
		return true
	}
	lease.mu.Unlock()
	lease.revoke()
	return false
}

func (lease *conversationCloneEgressLease) revoke() {
	lease.mu.Lock()
	if lease.revoked {
		lease.mu.Unlock()
		return
	}
	lease.revoked = true
	if lease.timer != nil {
		lease.timer.Stop()
	}
	connections := make([]net.Conn, 0, len(lease.connections))
	for connection := range lease.connections {
		connections = append(connections, connection)
	}
	clear(lease.connections)
	lease.mu.Unlock()
	for _, connection := range connections {
		_ = connection.Close()
	}
}

func (lease *conversationCloneEgressLease) dial(ctx context.Context, now time.Time) (net.Conn, error) {
	lease.mu.Lock()
	if lease.revoked || !now.Before(lease.expiresAt) || len(lease.connections)+lease.pending >= conversationCloneMaxConnections {
		lease.mu.Unlock()
		return nil, errors.New("conversation clone egress lease unavailable")
	}
	lease.pending++
	addresses := make([]net.IP, len(lease.addresses))
	copy(addresses, lease.addresses)
	lease.mu.Unlock()
	var lastErr error
	for _, address := range addresses {
		connection, err := lease.dialContext(ctx, "tcp", net.JoinHostPort(address.String(), lease.port))
		if err != nil {
			lastErr = err
			continue
		}
		tracked := &cloneTrackedConnection{Conn: connection, lease: lease}
		lease.mu.Lock()
		lease.pending--
		if lease.revoked {
			lease.mu.Unlock()
			_ = connection.Close()
			return nil, errors.New("conversation clone egress lease unavailable")
		}
		lease.connections[tracked] = struct{}{}
		lease.mu.Unlock()
		return tracked, nil
	}
	if lastErr == nil {
		lastErr = errors.New("conversation clone egress authority unavailable")
	}
	lease.mu.Lock()
	lease.pending--
	lease.mu.Unlock()
	return nil, lastErr
}

type cloneTrackedConnection struct {
	net.Conn
	lease *conversationCloneEgressLease
	once  sync.Once
}

func (connection *cloneTrackedConnection) Close() error {
	err := connection.Conn.Close()
	connection.once.Do(func() {
		connection.lease.mu.Lock()
		delete(connection.lease.connections, connection)
		connection.lease.mu.Unlock()
	})
	return err
}

func (m *Manager) serveConversationCloneEgress(writer http.ResponseWriter, request *http.Request, lease *conversationCloneEgressLease) {
	authority := request.Host
	forwardHTTP := request.Method != http.MethodConnect
	if forwardHTTP {
		if lease.scheme != "http" || request.URL == nil || !request.URL.IsAbs() || !strings.EqualFold(request.URL.Scheme, "http") || request.URL.User != nil {
			http.Error(writer, "egress authority is not allowed", http.StatusForbidden)
			return
		}
		authority = canonicalAuthority(request.URL)
		if !strings.EqualFold(authority, canonicalAuthority(&url.URL{Scheme: request.URL.Scheme, Host: request.Host})) {
			http.Error(writer, "egress authority is not allowed", http.StatusForbidden)
			return
		}
	}
	if !strings.EqualFold(authority, lease.authority) {
		http.Error(writer, "egress authority is not allowed", http.StatusForbidden)
		return
	}
	if forwardHTTP {
		outbound := request.Clone(request.Context())
		outbound.RequestURI = ""
		outbound.Header = request.Header.Clone()
		removeProxyHopHeaders(outbound.Header)
		transport := &http.Transport{Proxy: nil, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) { return lease.dial(ctx, m.nowTime()) }}
		defer transport.CloseIdleConnections()
		response, err := transport.RoundTrip(outbound)
		if err != nil {
			http.Error(writer, "egress authority unavailable", http.StatusBadGateway)
			return
		}
		defer response.Body.Close()
		for name, values := range response.Header {
			for _, value := range values {
				writer.Header().Add(name, value)
			}
		}
		writer.WriteHeader(response.StatusCode)
		_, _ = io.Copy(writer, response.Body)
		return
	}
	if lease.scheme != "https" && lease.scheme != "ssh" {
		http.Error(writer, "egress authority is not allowed", http.StatusForbidden)
		return
	}
	upstream, err := lease.dial(request.Context(), m.nowTime())
	if err != nil {
		http.Error(writer, "egress authority unavailable", http.StatusBadGateway)
		return
	}
	hijacker, ok := writer.(http.Hijacker)
	if !ok {
		_ = upstream.Close()
		http.Error(writer, "connection upgrade unavailable", http.StatusInternalServerError)
		return
	}
	client, buffer, err := hijacker.Hijack()
	if err != nil {
		_ = upstream.Close()
		return
	}
	defer client.Close()
	defer upstream.Close()
	_, _ = buffer.WriteString("HTTP/1.1 200 Connection Established\r\n\r\n")
	if err = buffer.Flush(); err != nil {
		return
	}
	done := make(chan struct{}, 2)
	go safego.Run("cloneEgress.copyToUpstream", func() { _, _ = io.Copy(upstream, buffer); done <- struct{}{} })
	go safego.Run("cloneEgress.copyToClient", func() { _, _ = io.Copy(client, upstream); done <- struct{}{} })
	<-done
}

func publicCloneEgressIP(value net.IP) bool {
	address, ok := netip.AddrFromSlice(value)
	if !ok {
		return false
	}
	address = address.Unmap()
	if !address.IsGlobalUnicast() || address.IsPrivate() || address.IsLoopback() || address.IsLinkLocalUnicast() || address.IsUnspecified() {
		return false
	}
	for _, block := range cloneEgressReservedPrefixes {
		if block.Contains(address) {
			return false
		}
	}
	return true
}

func removeProxyHopHeaders(header http.Header) {
	for _, connection := range header.Values("Connection") {
		for _, name := range strings.Split(connection, ",") {
			header.Del(strings.TrimSpace(name))
		}
	}
	for _, name := range []string{"Connection", "Proxy-Connection", "Keep-Alive", "Proxy-Authenticate", "Proxy-Authorization", "TE", "Trailer", "Transfer-Encoding", "Upgrade"} {
		header.Del(name)
	}
}

var cloneEgressReservedPrefixes = func() []netip.Prefix {
	values := []string{"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4", "64:ff9b::/96", "64:ff9b:1::/48", "2001:db8::/32", "2002::/16"}
	result := make([]netip.Prefix, 0, len(values))
	for _, value := range values {
		result = append(result, netip.MustParsePrefix(value))
	}
	return result
}()
