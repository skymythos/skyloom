// mcp-proxy is the credential boundary for one Remote MCP release. Stage Agent
// Runtimes connect only to localhost; upstream credentials remain here.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
	"github.com/spf13/cobra"
)

func main() {
	if err := newCommand(os.Getenv).Execute(); err != nil {
		slog.Error("run Remote MCP proxy", "error", err)
		os.Exit(1)
	}
}

func newCommand(getenv func(string) string) *cobra.Command {
	root := &cobra.Command{Use: "mcp-proxy", Args: cobra.NoArgs, SilenceUsage: true, SilenceErrors: true, RunE: func(*cobra.Command, []string) error { return run(getenv) }}
	root.AddCommand(&cobra.Command{Use: "healthcheck", Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error { return healthcheck(getenv) }})
	return root
}

func run(getenv func(string) string) error {
	listen, err := proxyListen(getenv)
	if err != nil {
		return err
	}
	upstream, err := upstreamFromEnv(getenv)
	if err != nil {
		return err
	}
	healthPath := strings.TrimSpace(getenv("FUSION_MCP_PROXY_HEALTH_PATH"))
	if !strings.HasPrefix(healthPath, "/") || strings.ContainsAny(healthPath, "\r\n?#") {
		return errors.New("FUSION_MCP_PROXY_HEALTH_PATH must be an absolute path")
	}
	headers, err := credentialHeaders(getenv)
	if err != nil {
		return err
	}
	transport, err := proxyTransport(getenv, upstream)
	if err != nil {
		return err
	}
	proxy := upstreamProxy(upstream, transport, headers, getenv("FUSION_MCP_PROXY_GATEWAY_ORIGIN") != "")
	client := safehttp.NewWithTransport(transport, 3*time.Second, false)
	handler := proxyHandler(proxy, client, upstream, healthPath, headers)
	return serveProxy(listen, handler)
}

func proxyListen(getenv func(string) string) (string, error) {
	listen := strings.TrimSpace(getenv("FUSION_MCP_PROXY_LISTEN"))
	host, port, err := net.SplitHostPort(listen)
	if err != nil || (host != "127.0.0.1" && host != "localhost") || port == "" {
		return "", errors.New("FUSION_MCP_PROXY_LISTEN must be a localhost address")
	}
	return listen, nil
}

func credentialHeaders(getenv func(string) string) (http.Header, error) {
	var headerEnv map[string]string
	if err := json.Unmarshal([]byte(getenv("FUSION_MCP_PROXY_CREDENTIAL_HEADERS")), &headerEnv); err != nil {
		return nil, fmt.Errorf("decode credential header mapping: %w", err)
	}
	headers := make(http.Header, len(headerEnv))
	for header, envName := range headerEnv {
		value := getenv(envName)
		if value == "" || strings.ContainsAny(value, "\r\n") {
			return nil, fmt.Errorf("credential environment %q is missing or invalid", envName)
		}
		headers.Set(header, value)
	}
	return headers, nil
}

// upstreamFromEnv 读取上游地址，并按平台的 MCP 地址策略检查。开关的值无效时返回错误。
func upstreamFromEnv(getenv func(string) string) (*url.URL, error) {
	policy, err := mcpendpoint.FromEnv(func(name string) (string, bool) { value := getenv(name); return value, value != "" })
	if err != nil {
		return nil, err
	}
	upstream, err := url.Parse(strings.TrimSpace(getenv("FUSION_MCP_PROXY_UPSTREAM")))
	if err != nil || !validUpstream(policy, upstream) {
		return nil, errors.New("FUSION_MCP_PROXY_UPSTREAM must be a credential-free URL allowed by the MCP endpoint policy or an internal cluster HTTP URL")
	}
	return upstream, nil
}

// validUpstream 接受集群内部的 HTTP 地址，其他地址按平台的 MCP 地址策略检查。上游不带查询参数。
func validUpstream(policy mcpendpoint.Policy, value *url.URL) bool {
	if value == nil || value.RawQuery != "" {
		return false
	}
	host := strings.ToLower(value.Hostname())
	if value.Scheme == "http" && (host == "localhost" || strings.HasSuffix(host, ".svc") || strings.HasSuffix(host, ".svc.cluster.local")) {
		return value.Host != "" && value.User == nil && value.Fragment == ""
	}
	_, err := policy.Check(value.String())
	return err == nil
}

func healthcheck(getenv func(string) string) error {
	listen := strings.TrimSpace(getenv("FUSION_MCP_PROXY_LISTEN"))
	host, port, err := net.SplitHostPort(listen)
	if err != nil || port == "" || (host != "127.0.0.1" && host != "localhost") {
		return errors.New("invalid proxy listen address")
	}
	client := safehttp.NewDirect(2 * time.Second)
	response, err := client.Get("http://127.0.0.1:" + port + "/healthz")
	if err != nil {
		return err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("proxy health returned HTTP %d", response.StatusCode)
	}
	return nil
}
