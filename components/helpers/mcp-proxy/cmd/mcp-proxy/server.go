package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func upstreamProxy(upstream *url.URL, transport http.RoundTripper, headers http.Header, gateway bool) *httputil.ReverseProxy {
	return &httputil.ReverseProxy{
		Transport: transport,
		Rewrite: func(request *httputil.ProxyRequest) {
			request.SetURL(upstream)
			request.Out.Host = upstream.Host
			// Gateway URL 已包含绑定路径，不能拼接 Agent 的 /mcp。
			if gateway {
				request.Out.URL.Path = upstream.Path
				request.Out.URL.RawPath = upstream.RawPath
			}
			for header, values := range headers {
				request.Out.Header[header] = append([]string(nil), values...)
			}
		},
		ErrorHandler: func(writer http.ResponseWriter, _ *http.Request, err error) {
			slog.Warn("Remote MCP upstream unavailable", "error", err)
			http.Error(writer, "remote MCP unavailable", http.StatusBadGateway)
		},
	}
}

func proxyHandler(proxy http.Handler, client *http.Client, upstream *url.URL, healthPath string, headers http.Header) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/healthz" {
			proxy.ServeHTTP(writer, request)
			return
		}
		healthURL := *upstream
		healthURL.Path, healthURL.RawPath, healthURL.RawQuery = healthPath, "", ""
		if err := probeUpstream(request.Context(), client, healthURL.String(), headers); err != nil {
			http.Error(writer, "remote MCP not ready", http.StatusServiceUnavailable)
			return
		}
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte("{\"status\":\"ok\"}\n"))
	})
}

func probeUpstream(ctx context.Context, client *http.Client, address string, headers http.Header) error {
	probe, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return err
	}
	probe.Header = headers.Clone()
	response, err := client.Do(probe)
	if err != nil {
		return err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode < 200 || response.StatusCode >= 400 {
		return fmt.Errorf("upstream health returned HTTP %d", response.StatusCode)
	}
	return nil
}

func serveProxy(listen string, handler http.Handler) error {
	server := &http.Server{Addr: listen, Handler: handler, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 90 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdown)
	}()
	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
