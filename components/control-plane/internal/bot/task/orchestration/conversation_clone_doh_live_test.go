package remotetask

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestConversationCloneDoHLive is an opt-in control-plane binary smoke test.
// An empty endpoint leaves the system resolver in place; a configured endpoint
// uses DoH. Both modes run the same success assertion so a Fake-IP failure is
// visible as a red test rather than a masked expected outcome.
func TestConversationCloneDoHLive(t *testing.T) {
	if os.Getenv("FUSION_TEST_CLONE_DOH_LIVE") != "1" {
		t.Skip("set FUSION_TEST_CLONE_DOH_LIVE=1 to run the public clone egress smoke test")
	}
	endpoint := strings.TrimSpace(os.Getenv("FUSION_TEST_CLONE_DOH_ENDPOINT"))
	remoteURL := strings.TrimSpace(os.Getenv("FUSION_TEST_CLONE_GIT_URL"))
	if remoteURL == "" {
		remoteURL = "https://github.com/octocat/Hello-World.git"
	}
	ctx, cancel := context.WithTimeout(t.Context(), 150*time.Second)
	defer cancel()

	manager := &Manager{gitProxyAddress: "control-plane:8082", now: time.Now, cloneLeases: make(map[[32]byte]*conversationCloneEgressLease)}
	if endpoint != "" {
		resolver, err := newCloneDNSOverHTTPSResolver(endpoint)
		if err != nil {
			t.Fatal("configured DoH endpoint was rejected")
		}
		manager.cloneResolveIPs = resolver
	}
	remote, parseErr := url.Parse(remoteURL)
	if parseErr != nil || remote.Scheme != "https" || remote.Host == "" || remote.User != nil || remote.RawQuery != "" || remote.Fragment != "" {
		t.Fatal("FUSION_TEST_CLONE_GIT_URL must be a credential-free HTTPS repository URL")
	}
	lease, err := manager.IssueConversationCloneEgress(ctx, "live-owner", "live-sandbox", 1, remote)
	if err != nil {
		t.Fatal("conversation clone DNS did not issue a clone lease")
	}
	defer lease.Release(context.Background())

	if _, err = exec.LookPath("git"); err != nil {
		t.Fatal("git is required for the opt-in clone smoke test")
	}
	proxy := httptest.NewServer(http.HandlerFunc(manager.ServeGitProxy))
	defer proxy.Close()
	proxyURL, err := url.Parse(proxy.URL)
	if err != nil {
		t.Fatal(err)
	}
	proxyURL.User = url.UserPassword(lease.Username, lease.Token)

	transport := &http.Transport{Proxy: http.ProxyURL(proxyURL)}
	client := &http.Client{Transport: transport, Timeout: 45 * time.Second}
	infoRefsURL := strings.TrimRight(remoteURL, "/") + "/info/refs?service=git-upload-pack"
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, infoRefsURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := client.Do(request)
	if err != nil {
		t.Fatal("repository advertisement request through clone proxy failed")
	}
	body, readErr := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	_ = response.Body.Close()
	transport.CloseIdleConnections()
	if readErr != nil || response.StatusCode != http.StatusOK || !bytes.Contains(body, []byte("# service=git-upload-pack")) {
		t.Fatal("repository advertisement through clone proxy was not a Git upload-pack response")
	}

	target := filepath.Join(t.TempDir(), "codex-insights")
	command := exec.CommandContext(ctx, "git", "clone", "--depth=1", remoteURL, target)
	command.Env = cloneDoHLiveGitEnvironment(proxyURL.String())
	command.Stdout = io.Discard
	command.Stderr = io.Discard
	if err = command.Run(); err != nil {
		t.Fatal("git clone through conversation clone proxy failed")
	}
	verify := exec.CommandContext(ctx, "git", "-C", target, "rev-parse", "--is-inside-work-tree")
	verify.Env = cloneDoHLiveGitEnvironment("")
	output, err := verify.Output()
	if err != nil || strings.TrimSpace(string(output)) != "true" {
		t.Fatal("cloned repository did not pass git rev-parse verification")
	}
}

func cloneDoHLiveGitEnvironment(proxy string) []string {
	environment := make([]string, 0, len(os.Environ())+8)
	for _, value := range os.Environ() {
		name, _, _ := strings.Cut(value, "=")
		upperName := strings.ToUpper(name)
		if upperName == "HTTP_PROXY" || upperName == "HTTPS_PROXY" || upperName == "ALL_PROXY" || upperName == "NO_PROXY" || strings.HasPrefix(upperName, "GIT_CONFIG_") || upperName == "GIT_ASKPASS" || upperName == "SSH_ASKPASS" || upperName == "SSH_ASKPASS_REQUIRE" {
			continue
		}
		environment = append(environment, value)
	}
	environment = append(environment, "GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_SYSTEM=/dev/null", "GIT_CONFIG_GLOBAL=/dev/null")
	if proxy != "" {
		environment = append(environment, "GIT_CONFIG_COUNT=2", "GIT_CONFIG_KEY_0=http.proxy", "GIT_CONFIG_VALUE_0="+proxy, "GIT_CONFIG_KEY_1=https.proxy", "GIT_CONFIG_VALUE_1="+proxy)
	}
	return environment
}
