package transport

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	pb "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/imtransport/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

func TestConcurrentRequestsKeepTheirResponses(t *testing.T) {
	f := newFixture(t, baseConfig(), func(p *plugin) {
		p.send = func(_ context.Context, reply imgateway.Reply) error {
			if strings.HasSuffix(reply.ID, "0") {
				return imgateway.ErrConflict
			}
			return nil
		}
	})
	var wg sync.WaitGroup
	for i := range 32 {
		wg.Go(func() {
			reply := richReply()
			reply.ID = fmt.Sprint(i)
			err := f.adapter.SendBotReply(t.Context(), reply)
			if strings.HasSuffix(reply.ID, "0") {
				if !errors.Is(err, imgateway.ErrConflict) {
					t.Errorf("response for %s: %v", reply.ID, err)
				}
			} else if err != nil {
				t.Errorf("response for %s: %v", reply.ID, err)
			}
		})
	}
	wg.Wait()
}

func TestCancellationReachesNestedControlPlaneCallback(t *testing.T) {
	entered, exited, pluginExited := make(chan struct{}), make(chan struct{}), make(chan struct{})
	config := baseConfig()
	config.HandleInbound = func(ctx context.Context, _ imgateway.InboundEvent) error {
		close(entered)
		<-ctx.Done()
		close(exited)
		return ctx.Err()
	}
	f := newFixture(t, config, func(p *plugin) {
		p.send = func(ctx context.Context, _ imgateway.Reply) error {
			defer close(pluginExited)
			return p.config.HandleInbound(ctx, imgateway.InboundEvent{Provider: "lark", TenantID: "tenant"})
		}
	})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- f.adapter.SendBotReply(ctx, richReply()) }()
	awaitSignal(t, entered)
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel changed: %v", err)
	}
	awaitSignal(t, exited)
	awaitSignal(t, pluginExited)
	// 单次取消不关闭流，下一条独立调用仍能得到自己的业务拒绝。
	reply := richReply()
	reply.TenantID = "foreign"
	if err := f.adapter.SendBotReply(t.Context(), reply); !errors.Is(err, imgateway.ErrForbidden) {
		t.Fatal(err)
	}
}

func TestStreamLossCancelsCallbacksAndStopsPlugin(t *testing.T) {
	entered, exited := make(chan struct{}), make(chan struct{})
	config := baseConfig()
	config.HandleInbound = func(ctx context.Context, _ imgateway.InboundEvent) error {
		close(entered)
		<-ctx.Done()
		close(exited)
		return ctx.Err()
	}
	f := newFixture(t, config, func(p *plugin) {
		p.send = func(ctx context.Context, _ imgateway.Reply) error {
			return p.config.HandleInbound(ctx, imgateway.InboundEvent{Provider: "lark", TenantID: "tenant"})
		}
	})
	done := make(chan error, 1)
	go func() { done <- f.adapter.SendBotReply(t.Context(), richReply()) }()
	awaitSignal(t, entered)
	f.server.Stop()
	if err := <-done; !errors.Is(err, imgateway.ErrUnavailable) {
		t.Fatalf("stream loss confirmed: %v", err)
	}
	awaitSignal(t, exited)
	awaitSignal(t, f.plugin.stopped)
	if err := f.adapter.SendBotReply(t.Context(), richReply()); !errors.Is(err, imgateway.ErrUnavailable) {
		t.Fatalf("closed adapter accepted work: %v", err)
	}
}

func TestDeadlineReachesRemoteHandler(t *testing.T) {
	deadline := make(chan time.Time, 1)
	f := newFixture(t, baseConfig(), func(p *plugin) {
		p.send = func(ctx context.Context, _ imgateway.Reply) error {
			at, _ := ctx.Deadline()
			deadline <- at
			<-ctx.Done()
			return ctx.Err()
		}
	})
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	want, _ := ctx.Deadline()
	if err := f.adapter.SendBotReply(ctx, richReply()); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	if got := <-deadline; !got.Equal(want) {
		t.Fatalf("deadline changed: %v, want %v", got, want)
	}
}

func TestMissingCallbacksStayNilAndForeignScopeIsRejected(t *testing.T) {
	f := newFixture(t, baseConfig(), nil)
	cfg := f.plugin.config
	if cfg.InboundHook != nil || cfg.OnState != nil || cfg.ThreadPolicy != nil || cfg.Actions != nil || cfg.Cards != nil || cfg.BotReplies != nil || cfg.GroupLifecycle != nil {
		t.Fatal("optional nil callbacks gained capabilities")
	}
	if err := cfg.HandleInbound(t.Context(), imgateway.InboundEvent{Provider: "feishu", TenantID: "tenant"}); !errors.Is(err, imgateway.ErrForbidden) {
		t.Fatal(err)
	}
	reply := richReply()
	reply.ConnectionID = "role"
	if err := f.adapter.SendBotReply(t.Context(), reply); !errors.Is(err, imgateway.ErrForbidden) {
		t.Fatal(err)
	}
}

func TestProjectionRejectsMalformedUnknownAndOversizedInput(t *testing.T) {
	for _, input := range []string{"", "null", `{"unknown":true}`, `{} {}`, `{"ID":`, strings.Repeat(" ", maxProjectionBytes+1)} {
		if err := decode([]byte(input), new(imgateway.Reply)); !errors.Is(err, imgateway.ErrInvalid) {
			t.Fatalf("accepted malformed projection (%d bytes): %v", len(input), err)
		}
	}
	value := richReply()
	value.Text = strings.Repeat("x", maxProjectionBytes)
	if _, err := encode(value); !errors.Is(err, imgateway.ErrInvalid) {
		t.Fatal("oversized output accepted")
	}
}

func TestErrorsPreserveIdentityAndHideDependencyDiagnostics(t *testing.T) {
	for _, entry := range errorCodes {
		if got := localError(wireError(fmt.Errorf("wrapped: %w", entry.err))); !errors.Is(got, entry.err) {
			t.Fatalf("lost error identity: %v", entry.err)
		}
	}
	secret := errors.New("app_secret=private")
	wire := wireError(secret)
	if wire.RejectionMessage != "" || !errors.Is(localError(wire), imgateway.ErrUnavailable) {
		t.Fatal("dependency diagnostic leaked")
	}
	if !errors.Is(localError(&pb.Error{Code: pb.ErrorCode(999)}), imgateway.ErrUnavailable) {
		t.Fatal("unknown error accepted")
	}
}

func TestPeerRejectsReplayAndBoundsInFlight(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	p := newPeer(ctx, nil, nil, nil, func(ctx context.Context, _ pb.Operation, _ []byte) (any, error) {
		<-ctx.Done()
		return empty{}, ctx.Err()
	})
	for id := uint64(1); id <= maxInflight; id++ {
		if err := p.begin(p.ctx, &pb.Request{Id: id, ProjectionJson: []byte("{}")}); err != nil {
			t.Fatal(err)
		}
	}
	if err := p.begin(p.ctx, &pb.Request{Id: 1, ProjectionJson: []byte("{}")}); !errors.Is(err, imgateway.ErrInvalid) {
		t.Fatal("replayed call accepted")
	}
	if err := p.begin(p.ctx, &pb.Request{Id: maxInflight + 1, ProjectionJson: []byte("{}")}); err != nil {
		t.Fatal(err)
	}
	select {
	case response := <-p.outgoing:
		if !errors.Is(localError(response.response.Error), imgateway.ErrUnavailable) {
			t.Fatal("limit did not reject call")
		}
	default:
		t.Fatal("missing limit response")
	}
	p.stop()
	p.waitWorkers()
}
