package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
)

// 子进程使用测试二进制里的真实 Cobra 入口，避免进程级 signal handler 污染其他测试。
func TestMCPProxyChildProcess(t *testing.T) {
	if os.Getenv("FUSION_MCP_TEST_CHILD") != "1" {
		return
	}
	var args []string
	if err := json.Unmarshal([]byte(os.Getenv("FUSION_MCP_TEST_ARGS")), &args); err != nil {
		t.Fatal(err)
	}
	command := newCommand(os.Getenv)
	command.SetArgs(args)
	if err := command.Execute(); err != nil {
		t.Fatal(err)
	}
}

type observedGatewayRequest struct{ method, path, query, authorization, upstreamKey, host string }

func TestGatewayProxyChildPreservesBindingAndCredentialBoundary(t *testing.T) {
	requests := make(chan observedGatewayRequest, 8)
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests <- observedGatewayRequest{r.Method, r.URL.Path, r.URL.RawQuery, r.Header.Get("Authorization"), r.Header.Get("X-Upstream-Key"), r.Host}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"tools":[]}}`))
	}))
	t.Cleanup(gateway.Close)
	origin := strings.Replace(gateway.URL, "127.0.0.1", "localhost", 1)
	binding := "/mcp/" + strings.Repeat("a", 64)
	environment := gatewayProxyEnvironment(origin, binding)
	environment["HTTP_PROXY"], environment["HTTPS_PROXY"] = "http://127.0.0.1:1", "http://127.0.0.1:1"
	environment["UPSTREAM_TOKEN"] = "must-not-reach-gateway"
	proxyURL := startProxyChild(t, environment)
	client := &http.Client{Timeout: 3 * time.Second}
	request, err := http.NewRequest(http.MethodPost, proxyURL+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer caller-controlled")
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(response.Body)
	_ = response.Body.Close()
	if err != nil || response.StatusCode != http.StatusOK || !bytes.Contains(body, []byte(`"tools":[]`)) {
		t.Fatalf("proxy response: %d %s %v", response.StatusCode, body, err)
	}
	assertGatewayRequest(t, requests, observedGatewayRequest{http.MethodPost, binding, "", "Bearer gateway-lease", "", strings.TrimPrefix(origin, "http://")})
	response, err = client.Get(proxyURL + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatal("health check failed", response.StatusCode)
	}
	assertGatewayRequest(t, requests, observedGatewayRequest{http.MethodGet, "/healthz", "", "Bearer gateway-lease", "", strings.TrimPrefix(origin, "http://")})
}

func gatewayProxyEnvironment(origin, binding string) map[string]string {
	return map[string]string{
		"FUSION_MCP_PROXY_UPSTREAM": origin + binding, "FUSION_MCP_PROXY_GATEWAY_ORIGIN": origin,
		"FUSION_MCP_PROXY_HEALTH_PATH": "/healthz", "FUSION_MCP_PROXY_CREDENTIAL_HEADERS": `{"Authorization":"GATEWAY_LEASE"}`,
		"GATEWAY_LEASE": "Bearer gateway-lease",
	}
}

func assertGatewayRequest(t *testing.T, requests <-chan observedGatewayRequest, want observedGatewayRequest) {
	t.Helper()
	select {
	case got := <-requests:
		if got != want {
			t.Fatalf("Gateway request = %#v, want %#v", got, want)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Gateway received no request")
	}
}

func startProxyChild(t *testing.T, environment map[string]string) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	_ = listener.Close()
	environment["FUSION_MCP_PROXY_LISTEN"] = address
	arguments := []string{"-test.run=^TestMCPProxyChildProcess$"}
	// 让 go test 合并真实子进程处理请求的覆盖数据。
	for _, argument := range os.Args[1:] {
		if strings.HasPrefix(argument, "-test.gocoverdir=") {
			arguments = append(arguments, argument)
		}
	}
	command := exec.CommandContext(context.Background(), os.Args[0], arguments...)
	command.Env = append(os.Environ(), "FUSION_MCP_TEST_CHILD=1", "FUSION_MCP_TEST_ARGS=[]")
	for key, value := range environment {
		command.Env = append(command.Env, key+"="+value)
	}
	var output bytes.Buffer
	command.Stdout, command.Stderr = &output, &output
	if err = command.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- command.Wait() }()
	t.Cleanup(func() {
		_ = command.Process.Signal(syscall.SIGTERM)
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("proxy exit: %v: %s", err, output.String())
			}
		case <-time.After(5 * time.Second):
			_ = command.Process.Kill()
			<-done
			t.Error("proxy did not stop")
		}
	})
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for {
		connection, dialErr := net.DialTimeout("tcp", address, 50*time.Millisecond)
		if dialErr == nil {
			_ = connection.Close()
			return "http://" + address
		}
		select {
		case <-deadline.C:
			t.Fatal("proxy did not listen")
			return ""
		case <-ticker.C:
		}
	}
}

func TestGatewayTransportRejectsUntrustedBindings(t *testing.T) {
	origin := "https://gateway.example"
	binding := "/mcp/" + strings.Repeat("a", 64)
	for name, change := range map[string]func(map[string]string){
		"wrong origin":    func(e map[string]string) { e["FUSION_MCP_PROXY_GATEWAY_ORIGIN"] = "https://other.example" },
		"scheme":          func(e map[string]string) { e["FUSION_MCP_PROXY_GATEWAY_ORIGIN"] = "http://gateway.example" },
		"origin path":     func(e map[string]string) { e["FUSION_MCP_PROXY_GATEWAY_ORIGIN"] += "/path" },
		"origin user":     func(e map[string]string) { e["FUSION_MCP_PROXY_GATEWAY_ORIGIN"] = "https://user@gateway.example" },
		"origin query":    func(e map[string]string) { e["FUSION_MCP_PROXY_GATEWAY_ORIGIN"] += "?q=x" },
		"origin fragment": func(e map[string]string) { e["FUSION_MCP_PROXY_GATEWAY_ORIGIN"] += "#x" },
		"wrong path":      func(e map[string]string) { e["FUSION_MCP_PROXY_UPSTREAM"] = origin + "/mcp/short" },
		"escaped path": func(e map[string]string) {
			e["FUSION_MCP_PROXY_UPSTREAM"] = origin + "/%6dcp/" + strings.Repeat("a", 64)
		},
		"query": func(e map[string]string) { e["FUSION_MCP_PROXY_UPSTREAM"] += "?q=x" },
	} {
		t.Run(name, func(t *testing.T) {
			environment := gatewayProxyEnvironment(origin, binding)
			change(environment)
			getenv := func(name string) string { return environment[name] }
			upstream, err := upstreamFromEnv(getenv)
			if err == nil {
				_, err = proxyTransport(getenv, upstream)
			}
			if err == nil {
				t.Fatal("untrusted Gateway binding accepted")
			}
		})
	}
}

func TestOrdinarySourceStillRequiresControlledEgress(t *testing.T) {
	upstream, _ := url.Parse("https://upstream.example/mcp")
	environment := map[string]string{}
	getenv := func(name string) string { return environment[name] }
	if _, err := proxyTransport(getenv, upstream); err == nil {
		t.Fatal("ordinary source bypassed egress")
	}
	environment["FUSION_MCP_PROXY_EGRESS_URL"] = "http://egress.example:8082"
	environment["FUSION_MCP_PROXY_EGRESS_TASK"] = "task"
	environment["FUSION_MCP_PROXY_EGRESS_TOKEN_ENV"] = "EGRESS_TOKEN"
	environment["EGRESS_TOKEN"] = "lease"
	transport, err := proxyTransport(getenv, upstream)
	if err != nil {
		t.Fatal(err)
	}
	defer transport.CloseIdleConnections()
	proxy, err := transport.Proxy(&http.Request{URL: upstream})
	if err != nil || proxy.Host != "egress.example:8082" || proxy.User.Username() != "task" {
		t.Fatal(proxy, err)
	}
	if token, ok := proxy.User.Password(); !ok || token != "lease" {
		t.Fatal("egress lease lost")
	}
	upstream.Scheme = "http"
	transport, err = proxyTransport(getenv, upstream)
	if err != nil || transport.Proxy != nil {
		t.Fatal("HTTP source changed egress contract", err)
	}
	transport.CloseIdleConnections()
}

func TestCobraHelpAndInvalidArgumentsHaveNoStartupSideEffects(t *testing.T) {
	for _, args := range [][]string{{"--help"}, {"healthcheck", "--help"}, {"unexpected"}, {"--unexpected"}, {"healthcheck", "unexpected"}} {
		t.Run(fmt.Sprint(args), func(t *testing.T) {
			reads := 0
			command := newCommand(func(string) string { reads++; return "" })
			command.SetArgs(args)
			command.SetOut(io.Discard)
			command.SetErr(io.Discard)
			err := command.ExecuteContext(context.Background())
			if strings.Contains(strings.Join(args, " "), "--help") && err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(strings.Join(args, " "), "--help") && err == nil {
				t.Fatal("invalid arguments accepted")
			}
			if reads != 0 {
				t.Fatal("CLI inspected runtime configuration before argument validation")
			}
		})
	}
}
