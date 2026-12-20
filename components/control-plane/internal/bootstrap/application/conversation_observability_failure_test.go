package application

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	observabilityrun "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/observability/run"
	developmentenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/development"
	observabilityruntest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/observabilityruntest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type observabilityOwnersFunc func(context.Context) ([]developmentenvironment.PersonalEnvironment, error)

func (f observabilityOwnersFunc) ListPersonalEnvironments(ctx context.Context) ([]developmentenvironment.PersonalEnvironment, error) {
	return f(ctx)
}

type observabilityFailureLocal struct {
	observabilityLocalFake
	pendingErr error
	bindingErr error
}

func (f *observabilityFailureLocal) PendingObservability(ctx context.Context, user string) ([]api.ObservabilitySnapshot, error) {
	f.reads++
	return f.items, f.pendingErr
}

func (f *observabilityFailureLocal) GetObservabilityBinding(context.Context, string, string, string) (api.ObservabilityBinding, error) {
	return f.bind, f.bindingErr
}

type observabilityQueryFailure struct {
	*observabilityrun.Service
	err error
}

func (f observabilityQueryFailure) Query(context.Context, observabilityrun.Query) (observabilityrun.Page, error) {
	return observabilityrun.Page{}, f.err
}

// 依赖错误可能携带正文或凭据；日志只允许稳定阶段与安全分类。
func TestConversationObservabilityLogOmitsDependencySecretAndRecovers(t *testing.T) {
	t.Parallel()
	var output bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&output, nil))
	previous := observeConversationObservability(logger, "", "collect_sources", errors.New("secret=private-body"))
	if previous != "collect_sources:dependency_failure" || strings.Contains(output.String(), "private-body") || strings.Contains(output.String(), "secret=") {
		t.Fatalf("unsafe log=%q previous=%q", output.String(), previous)
	}
	if got := observeConversationObservability(logger, previous, "collect_sources", nil); got != "" || !strings.Contains(output.String(), "recovered") {
		t.Fatalf("recovery log=%q state=%q", output.String(), got)
	}
}

// 取消正在等待 owner 目录的循环，退出必须由 ctx 驱动，不能等下一次五秒 tick。
func TestConversationObservabilityLoopStopsOnCancellation(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	entered := make(chan struct{})
	done := make(chan struct{})
	owners := observabilityOwnersFunc(func(ctx context.Context) ([]developmentenvironment.PersonalEnvironment, error) {
		close(entered)
		<-ctx.Done()
		return nil, ctx.Err()
	})
	go func() { runConversationObservability(ctx, owners, conversationObservability{}); close(done) }()
	<-entered
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("collector did not stop after cancellation")
	}
}

func TestConversationObservabilityFailureIsolationAndCursorRetention(t *testing.T) {
	t.Parallel()
	principal := iam.Principal{SubjectID: "owner", Status: iam.UserActive, WorkspaceIDs: []string{"ws"}}
	base := observabilityrun.NewService(observabilityruntest.NewMemoryRepository(), time.Now)
	now := time.Now().UTC()
	item := api.ObservabilitySnapshot{SchemaVersion: 1, SourceEpoch: "epoch", Revision: 1, WorkspaceID: "ws", ConversationID: "conv", TurnID: "turn", RunID: api.ObservabilityRunID("ws", "turn"), Status: "queued", CreatedAt: now}
	if _, err := base.ApplySourceSnapshot(t.Context(), "owner", item); err != nil {
		t.Fatal(err)
	}
	local := &observabilityFailureLocal{pendingErr: errors.New("source RPC failed")}
	detail := &observabilityDetailFake{seen: map[string]bool{}}
	collector := conversationObservability{local: local, principals: &learningPrincipalsFake{p: principal}, runs: base, detail: detail}
	if err := collector.collectOwner(t.Context(), "owner", true); err == nil || local.reads != 1 || len(detail.seen) != 1 {
		t.Fatalf("source failure blocked detail refresh: reads=%d detail=%v err=%v", local.reads, detail.seen, err)
	}
	queryFailure := observabilityQueryFailure{Service: base, err: errors.New("index unavailable")}
	collector.runs, collector.page = queryFailure, map[string]int{"owner\x00ws": 7}
	if err := collector.refreshOwnerDetails(t.Context(), principal); err == nil || collector.page["owner\x00ws"] != 7 {
		t.Fatalf("failed query advanced cursor: cursor=%v err=%v", collector.page, err)
	}
	local.pendingErr, local.items, local.bindingErr = nil, []api.ObservabilitySnapshot{item}, errors.New("binding unavailable")
	collector.runs, collector.detail = base, nil
	if err := collector.collectOwner(t.Context(), "owner", true); err == nil || local.acks != 0 {
		t.Fatalf("failed binding acknowledged source: ack=%d err=%v", local.acks, err)
	}
}

func TestConversationObservabilityRejectsDirectoryAndPrincipalFailuresBeforeRPC(t *testing.T) {
	t.Parallel()
	local := &observabilityFailureLocal{}
	collector := conversationObservability{local: local, principals: &learningPrincipalsFake{p: iam.Principal{SubjectID: "other", Status: iam.UserActive}}}
	owners := observabilityOwnersFunc(func(context.Context) ([]developmentenvironment.PersonalEnvironment, error) {
		return nil, errors.New("directory unavailable")
	})
	if stage, err := collectConversationObservability(t.Context(), owners, &collector); stage != "list_environments" || err == nil || local.reads != 0 {
		t.Fatalf("directory failure: stage=%q reads=%d err=%v", stage, local.reads, err)
	}
	if err := collector.collectOwner(t.Context(), "owner", true); !errors.Is(err, observabilityrun.ErrSourceConflict) || local.reads != 0 {
		t.Fatalf("foreign principal reached source: reads=%d err=%v", local.reads, err)
	}
}
