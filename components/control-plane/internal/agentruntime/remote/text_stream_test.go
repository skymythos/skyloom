package remote

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
)

type streamingRuntime struct {
	release  <-chan struct{}
	canceled chan<- struct{}
}

func (runtime streamingRuntime) Run(ctx context.Context, request agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
	if request.OnTextDelta == nil {
		return agentruntime.RuntimeResult{}, errors.New("missing text stream callback")
	}
	if err := request.OnTextDelta(ctx, "你"); err != nil {
		return agentruntime.RuntimeResult{}, err
	}
	select {
	case <-runtime.release:
		return agentruntime.RuntimeResult{Text: "你好"}, nil
	case <-ctx.Done():
		if runtime.canceled != nil {
			close(runtime.canceled)
		}
		return agentruntime.RuntimeResult{}, ctx.Err()
	}
}

func TestRemoteRuntimeStreamsTextBeforeCompletion(t *testing.T) {
	release := make(chan struct{})
	client, cleanup := startTestServerWithRuntime(t, testToken, testToken, streamingRuntime{release: release})
	defer cleanup()

	callbackCalled := make(chan struct{})
	request := testRequest(nil)
	request.ToolDefinitions = nil
	request.OnTextDelta = func(_ context.Context, text string) error {
		if text != "你" {
			t.Fatalf("增量文本不匹配: %q", text)
		}
		close(callbackCalled)
		close(release)
		return nil
	}
	result, err := client.Run(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-callbackCalled:
	default:
		t.Fatal("远程运行完成前未收到文本增量")
	}
	if result.Text != "你好" {
		t.Fatalf("最终文本不匹配: %q", result.Text)
	}
}

func TestRemoteRuntimeCallbackFailureCancelsServerExecution(t *testing.T) {
	release := make(chan struct{})
	canceled := make(chan struct{})
	client, cleanup := startTestServerWithRuntime(t, testToken, testToken, streamingRuntime{release: release, canceled: canceled})
	defer cleanup()

	wantErr := errors.New("stop card updates")
	request := testRequest(nil)
	request.ToolDefinitions = nil
	request.OnTextDelta = func(context.Context, string) error { return wantErr }
	_, err := client.Run(context.Background(), request)
	if !errors.Is(err, wantErr) {
		t.Fatalf("应返回回调错误: %v", err)
	}
	select {
	case <-canceled:
	case <-time.After(time.Second):
		t.Fatal("回调失败后服务端运行未取消")
	}
}

type legacyRuntime struct {
	seen chan<- bool
}

func (runtime legacyRuntime) Run(_ context.Context, request agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
	runtime.seen <- request.OnTextDelta == nil
	return agentruntime.RuntimeResult{Text: "done"}, nil
}

func TestRemoteRuntimeKeepsLegacyPathWhenCallbackIsNil(t *testing.T) {
	seen := make(chan bool, 1)
	client, cleanup := startTestServerWithRuntime(t, testToken, testToken, legacyRuntime{seen: seen})
	defer cleanup()

	request := testRequest(nil)
	request.ToolDefinitions = nil
	if _, err := client.Run(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	if !<-seen {
		t.Fatal("nil callback should not negotiate text streaming")
	}
}
