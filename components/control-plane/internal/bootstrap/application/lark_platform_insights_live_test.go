package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	botchannel "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

type assistantLiveSnapshot struct {
	text string
	view imgateway.AssistantTurnView
	raw  string
}

func assistantLiveFixture(t *testing.T, progress func(context.Context, string, botchannel.PlatformAuthority, *imgateway.AssistantTurnView) error) (*assistantObservedProgress, context.Context) {
	t.Helper()
	assistant, principal, _ := newAssistantFixture(t, &platformAssistantRuntimeFixture{})
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	session := assistantSession()
	session.AssistantTurn = &botchannel.AssistantTurn{ID: "live-turn", State: "running", Version: 1}
	authority := &assistantAuthorityRecorder{proof: botchannel.PlatformAuthority{Fingerprint: platformPrincipalFingerprint(principal.principal)},
		confirmation: &assistantConfirmationCapture{cancel: cancel}}
	input := assistantTurn()
	input.ProgressSnapshot = progress
	live := assistant.observeAssistantProgress(assistantActor(), session, input, authority,
		modelconfig.FrozenModel{Model: "actual-model", APIKey: "platform-secret"})
	return live, ctx
}

func assistantLiveCapture(t *testing.T, snapshots *[]assistantLiveSnapshot) func(context.Context, string, botchannel.PlatformAuthority, *imgateway.AssistantTurnView) error {
	t.Helper()
	return func(_ context.Context, text string, _ botchannel.PlatformAuthority, view *imgateway.AssistantTurnView) error {
		body, err := json.Marshal(view)
		if err != nil {
			return err
		}
		var clone imgateway.AssistantTurnView
		if err := json.Unmarshal(body, &clone); err != nil {
			return err
		}
		*snapshots = append(*snapshots, assistantLiveSnapshot{text: text, view: clone, raw: string(body)})
		return nil
	}
}

func TestAssistantInsightsLivePublishesToolStartedWithoutText(t *testing.T) {
	t.Parallel()
	var snapshots []assistantLiveSnapshot
	live, ctx := assistantLiveFixture(t, assistantLiveCapture(t, &snapshots))
	live.ObserveRuntimeCall(ctx, agentruntime.RuntimeCallObservation{Kind: agentruntime.RuntimeCallTool,
		Phase: agentruntime.RuntimeCallStarted, CallID: "actual-call", ToolName: "platform_operation_describe", StartedAt: time.Now()})
	if len(snapshots) != 1 {
		t.Fatalf("tool start did not publish without body: %d", len(snapshots))
	}
	got := snapshots[0]
	if got.text != "正在处理…" || live.session.AssistantTurn.Text != "" || len(got.view.Insights.Activities) != 1 {
		t.Fatalf("placeholder polluted body or lost real activity: %+v", got)
	}
	activity := got.view.Insights.Activities[0]
	if activity.ID != "actual-call" || activity.Name != "platform_operation_describe" || activity.Kind != "tool" || activity.State != "started" || activity.ElapsedMillis != nil {
		t.Fatalf("activity was fabricated: %+v", activity)
	}
	if err := live.delta(ctx, "真实回答"); err != nil {
		t.Fatal(err)
	}
	last := snapshots[len(snapshots)-1]
	if last.text != "真实回答" || live.session.AssistantTurn.Text != "真实回答" || last.view.Version <= got.view.Version {
		t.Fatalf("placeholder leaked into body or stale version: %+v", snapshots)
	}
}

func TestAssistantInsightsLiveDeltaRedactsSplitCredential(t *testing.T) {
	t.Parallel()
	var snapshots []assistantLiveSnapshot
	live, ctx := assistantLiveFixture(t, assistantLiveCapture(t, &snapshots))
	for _, delta := range []string{"你好 pl", "atform-", "secret", "！"} {
		if err := live.delta(ctx, delta); err != nil {
			t.Fatal(err)
		}
	}
	if len(snapshots) == 0 || snapshots[len(snapshots)-1].text != "你好 [REDACTED]！" {
		t.Fatalf("split credential result: %+v", snapshots)
	}
	for _, snapshot := range snapshots {
		if strings.Contains(snapshot.text, "platform-") || strings.HasSuffix(snapshot.text, "pl") {
			t.Fatalf("credential prefix leaked: %q", snapshot.text)
		}
	}
}

func TestAssistantInsightsReportFirstDeltaFollowsPlaceholder(t *testing.T) {
	t.Parallel()
	var snapshots []assistantLiveSnapshot
	live, ctx := assistantLiveFixture(t, assistantLiveCapture(t, &snapshots))
	live.session.AssistantTurn.Text = "操作已返回，正在读取当前结果。"
	live.ObserveRuntimeCall(ctx, agentruntime.RuntimeCallObservation{Kind: agentruntime.RuntimeCallModel, Phase: agentruntime.RuntimeCallStarted, CallID: "report-model", StartedAt: time.Now()})
	if len(snapshots) != 1 || snapshots[0].text != "正在处理…" {
		t.Fatalf("report status treated as generated body: %+v", snapshots)
	}
	if err := live.delta(ctx, "真实续答"); err != nil {
		t.Fatal(err)
	}
	if got := snapshots[len(snapshots)-1].text; got != "真实续答" {
		t.Fatalf("continuation body=%q", got)
	}
}

func TestAssistantInsightsLivePublishesModelUsageWithoutText(t *testing.T) {
	t.Parallel()
	var snapshots []assistantLiveSnapshot
	live, ctx := assistantLiveFixture(t, assistantLiveCapture(t, &snapshots))
	call := assistantInsightTestCall("actual-model-call", 10, 4, time.Now())
	call.Content = &agentruntime.RuntimeCallContent{Output: []agentruntime.RuntimeContentItem{{Body: "private-model-content"}}}
	call.Err = errors.New("private-provider-error")
	live.ObserveRuntimeCall(ctx, call)
	if len(snapshots) != 1 || snapshots[0].text != "正在处理…" {
		t.Fatalf("model usage without body was not published: %+v", snapshots)
	}
	got := snapshots[0].view.Insights
	if got.ModelCalls != 1 || *got.Tokens.Input != 10 || *got.Tokens.Output != 4 || *got.ModelMillis != 20 {
		t.Fatalf("model event usage missing: %+v", got)
	}
	if strings.Contains(snapshots[0].raw, "private-model-content") || strings.Contains(snapshots[0].raw, "private-provider-error") || got.ThinkingSummary != "" {
		t.Fatal("model content or provider error entered display snapshot")
	}
}

func TestAssistantInsightsLiveCallbackFailureCancelsAndKeepsFailedUsage(t *testing.T) {
	t.Parallel()
	for _, source := range []string{"observer", "delta"} {
		t.Run(source, func(t *testing.T) {
			failure, publishes := errors.New("delivery failed"), 0
			live, ctx := assistantLiveFixture(t, func(context.Context, string, botchannel.PlatformAuthority, *imgateway.AssistantTurnView) error {
				publishes++
				return failure
			})
			if source == "observer" {
				live.ObserveRuntimeCall(ctx, agentruntime.RuntimeCallObservation{Kind: agentruntime.RuntimeCallTool,
					Phase: agentruntime.RuntimeCallStarted, CallID: "tool", ToolName: "actual_tool"})
			} else if err := live.delta(ctx, "first"); !errors.Is(err, failure) {
				t.Fatalf("callback error lost: %v", err)
			}
			if !errors.Is(ctx.Err(), context.Canceled) {
				t.Error("failed progress did not cancel current runtime")
			}
			call := assistantInsightTestCall("partial-failure", 7, 3, time.Now())
			call.Phase = agentruntime.RuntimeCallFailed
			live.ObserveRuntimeCall(ctx, call)
			if err := live.delta(ctx, "do not publish"); !errors.Is(err, failure) || publishes != 1 {
				t.Fatalf("publishing continued after failure: err=%v count=%d", err, publishes)
			}
			got := live.finish(agentruntime.RuntimeResult{Usage: agentruntime.Usage{InputTokens: 999}})
			if got.ModelCalls != 1 || *got.Tokens.Input != 7 || *got.Tokens.Output != 3 {
				t.Fatalf("post-cancel failed usage lost: %+v", got)
			}
		})
	}
}

func TestAssistantInsightsLiveConcurrentEventsAndDeltasExcludeRawContent(t *testing.T) {
	t.Parallel()
	var snapshots []assistantLiveSnapshot
	live, ctx := assistantLiveFixture(t, assistantLiveCapture(t, &snapshots))
	var group sync.WaitGroup
	for i := range 32 {
		group.Go(func() {
			started := time.Now()
			call := agentruntime.RuntimeCallObservation{Kind: agentruntime.RuntimeCallTool, Phase: agentruntime.RuntimeCallStarted,
				CallID: fmt.Sprintf("real-%d", i), ToolName: "actual_tool", StartedAt: started,
				Content: &agentruntime.RuntimeCallContent{Input: []agentruntime.RuntimeContentItem{{Body: "private-tool-content"}}},
				Err:     errors.New("private-runtime-error")}
			live.ObserveRuntimeCall(ctx, call)
			if err := live.delta(ctx, "字"); err != nil {
				t.Errorf("delta: %v", err)
			}
			call.Phase, call.EndedAt = agentruntime.RuntimeCallCompleted, started.Add(time.Millisecond)
			live.ObserveRuntimeCall(ctx, call)
		})
	}
	group.Wait()
	if len(snapshots) != 96 || snapshots[len(snapshots)-1].text != strings.Repeat("字", 32) {
		t.Fatalf("serialized events lost: %d", len(snapshots))
	}
	var previous uint64
	for _, snapshot := range snapshots {
		if snapshot.view.Version <= previous {
			t.Fatalf("versions regressed: %d after %d", snapshot.view.Version, previous)
		}
		previous = snapshot.view.Version
		for _, forbidden := range []string{"private-tool-content", "private-runtime-error", "platform-secret"} {
			if strings.Contains(snapshot.raw, forbidden) {
				t.Fatalf("raw runtime material leaked: %q", forbidden)
			}
		}
	}
	got := live.finish(agentruntime.RuntimeResult{})
	if len(got.Activities) != 32 || *got.ToolMillis != 32 {
		t.Fatalf("concurrent accounting lost: %+v", got)
	}
}
