package remotetask

import (
	"bufio"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestConversationCloneEgressHTTPProxyEndToEnd(t *testing.T) {
	var proxyAuthorization, hopSecret string
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		proxyAuthorization = request.Header.Get("Proxy-Authorization")
		hopSecret = request.Header.Get("X-Hop-Secret")
		if request.Host != "git.example" || request.URL.Path != "/repository.git/info/refs" {
			t.Fatalf("upstream request = host %q path %q", request.Host, request.URL.Path)
		}
		writer.WriteHeader(http.StatusOK)
		_, _ = writer.Write([]byte("git-advertisement"))
	}))
	defer upstream.Close()
	upstreamAddress := strings.TrimPrefix(upstream.URL, "http://")
	manager := &Manager{
		gitProxyAddress: "control-plane:8082", now: time.Now,
		cloneLeases: make(map[[32]byte]*conversationCloneEgressLease),
		cloneResolveIPs: func(context.Context, string) ([]net.IP, error) {
			return []net.IP{net.ParseIP("93.184.216.34")}, nil
		},
		cloneDialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			if network != "tcp" || address != "93.184.216.34:80" {
				return nil, fmt.Errorf("unexpected pinned dial %s %s", network, address)
			}
			return (&net.Dialer{}).DialContext(ctx, "tcp", upstreamAddress)
		},
	}
	remote, _ := url.Parse("http://git.example/repository.git")
	lease, err := manager.IssueConversationCloneEgress(t.Context(), "owner", "sandbox", 1, remote)
	if err != nil {
		t.Fatal(err)
	}
	proxy := httptest.NewServer(http.HandlerFunc(manager.ServeGitProxy))
	defer proxy.Close()
	proxyURL, _ := url.Parse(proxy.URL)
	proxyURL.User = url.UserPassword(lease.Username, lease.Token)
	transport := &http.Transport{Proxy: http.ProxyURL(proxyURL)}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport}
	request, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://git.example/repository.git/info/refs", nil)
	request.Header.Set("Connection", "X-Hop-Secret")
	request.Header.Set("X-Hop-Secret", "must-not-cross-proxy")
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(response.Body)
	_ = response.Body.Close()
	if response.StatusCode != http.StatusOK || string(body) != "git-advertisement" {
		t.Fatalf("proxy response = %d %q", response.StatusCode, body)
	}
	if proxyAuthorization != "" || hopSecret != "" {
		t.Fatalf("proxy secrets reached upstream: auth=%q hop=%q", proxyAuthorization, hopSecret)
	}

	wrong, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://attacker.example/repository.git", nil)
	response, err = client.Do(wrong)
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("wrong authority status = %d", response.StatusCode)
	}
	if err = lease.Release(t.Context()); err != nil {
		t.Fatal(err)
	}
	response, err = client.Do(request.Clone(t.Context()))
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("revoked lease status = %d", response.StatusCode)
	}
	plainClient := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(mustParseURL(t, proxy.URL))}}
	response, err = plainClient.Get("http://git.example/repository.git/info/refs")
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusProxyAuthRequired {
		t.Fatalf("missing authentication status = %d", response.StatusCode)
	}
}

func TestConversationCloneEgressCONNECTProxyPreservesBufferedPayload(t *testing.T) {
	echo, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer echo.Close()
	received := make(chan string, 1)
	go func() {
		connection, acceptErr := echo.Accept()
		if acceptErr != nil {
			return
		}
		defer connection.Close()
		payload := make([]byte, 4)
		_, readErr := io.ReadFull(connection, payload)
		if readErr != nil {
			received <- "read-error"
			return
		}
		received <- string(payload)
		_, _ = connection.Write(payload)
	}()
	manager := &Manager{
		gitProxyAddress: "control-plane:8082", now: time.Now,
		cloneLeases: make(map[[32]byte]*conversationCloneEgressLease),
		cloneResolveIPs: func(context.Context, string) ([]net.IP, error) {
			return []net.IP{net.ParseIP("93.184.216.34")}, nil
		},
		cloneDialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			if network != "tcp" || address != "93.184.216.34:443" {
				return nil, fmt.Errorf("unexpected pinned dial %s %s", network, address)
			}
			return (&net.Dialer{}).DialContext(ctx, "tcp", echo.Addr().String())
		},
	}
	remote, _ := url.Parse("https://git.example/repository.git")
	lease, err := manager.IssueConversationCloneEgress(t.Context(), "owner", "sandbox", 1, remote)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Release(context.Background())
	proxy := httptest.NewServer(http.HandlerFunc(manager.ServeGitProxy))
	defer proxy.Close()
	connection, err := net.Dial("tcp", strings.TrimPrefix(proxy.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	auth := base64.StdEncoding.EncodeToString([]byte(lease.Username + ":" + lease.Token))
	requestAndPayload := fmt.Sprintf("CONNECT git.example:443 HTTP/1.1\r\nHost: git.example:443\r\nProxy-Authorization: Basic %s\r\n\r\nping", auth)
	if _, err = io.WriteString(connection, requestAndPayload); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(connection)
	status, err := reader.ReadString('\n')
	if err != nil || !strings.Contains(status, " 200 ") {
		t.Fatalf("CONNECT status = %q, %v", status, err)
	}
	for {
		line, readErr := reader.ReadString('\n')
		if readErr != nil {
			t.Fatal(readErr)
		}
		if line == "\r\n" {
			break
		}
	}
	reply := make([]byte, 4)
	if _, err = io.ReadFull(reader, reply); err != nil || string(reply) != "ping" {
		t.Fatalf("CONNECT echo = %q, %v", reply, err)
	}
	select {
	case value := <-received:
		if value != "ping" {
			t.Fatalf("upstream received %q", value)
		}
	case <-time.After(time.Second):
		t.Fatal("upstream did not receive buffered CONNECT payload")
	}

	for _, authority := range []string{"git.example:22", "attacker.example:443"} {
		request := httptest.NewRequest(http.MethodConnect, "http://proxy", nil)
		request.Host = authority
		request.Header.Set("Proxy-Authorization", "Basic "+auth)
		recorder := httptest.NewRecorder()
		manager.ServeGitProxy(recorder, request)
		if recorder.Code != http.StatusForbidden {
			t.Fatalf("CONNECT authority %q status = %d", authority, recorder.Code)
		}
	}
}

func mustParseURL(t *testing.T, value string) *url.URL {
	t.Helper()
	parsed, err := url.Parse(value)
	if err != nil {
		t.Fatal(err)
	}
	return parsed
}
