package servergroup

import (
	"context"
	"net"
	"net/http"
	"testing"
	"time"
)

func TestSecondaryListenerFailureStopsStartup(t *testing.T) {
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer occupied.Close()
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := probe.Addr().String()
	_ = probe.Close()
	err = Run(t.Context(), nil, &http.Server{Addr: address}, &http.Server{Addr: occupied.Addr().String()})
	if err == nil {
		t.Fatal("secondary port collision was reported as successful shutdown")
	}
	listener, err := net.Listen("tcp", address)
	if err != nil {
		t.Fatalf("primary listener was not released: %v", err)
	}
	_ = listener.Close()
}

func TestServersExitTogetherOnCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	stopped := make(chan struct{})
	started := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, func() { close(stopped) }, &http.Server{Addr: "127.0.0.1:0", BaseContext: func(net.Listener) context.Context { close(started); return ctx }}, &http.Server{Addr: "127.0.0.1:0"})
	}()
	// 等待真实 listener 启动，再取消并验证关闭回调与 Serve 全部退出。
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("server did not start")
	}
	cancel()
	select {
	case err := <-done:
		select {
		case <-stopped:
		default:
			t.Fatal("shutdown hook did not run")
		}
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("server group did not exit")
	}
}
