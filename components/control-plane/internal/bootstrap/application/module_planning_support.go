package application

import (
	"context"
	"errors"
	"strings"

	observabilityrun "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/observability/run"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	flowregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow"
	flowplanner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning"
	remotetask "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/orchestration"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	workflowmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/workflow"
	observability "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
)

// flowInputValidator 校验任务为已发布 Flow 版本提供的输入。智能 Flow 没有固定输入。
type flowInputValidator struct{ flows publishedFlowReader }

func (v flowInputValidator) validate(ctx context.Context, request remotetask.CreateRequest) error {
	if request.FlowID == "intelligent" {
		return nil
	}
	definition, getErr := v.flows.GetPublished(ctx, request.WorkspaceID, request.FlowID)
	if getErr != nil {
		return getErr
	}
	return flowregistry.ValidateReleaseInputs(definition, request.FlowVersion, request.FlowInputs)
}

// taskMemoryResolver 在任务创建时冻结创建者的个人记忆和项目记忆。
type taskMemoryResolver struct{ bridge workflowmemory.Bridge }

func (r taskMemoryResolver) personal(ctx context.Context, request remotetask.CreateRequest, taskID string) (remotetask.PersonalMemorySnapshot, error) {
	principal, exists := identity.PrincipalFromContext(ctx)
	if !exists || principal.SubjectID != request.CreatedByUserID {
		return remotetask.PersonalMemorySnapshot{}, personalmemory.ErrForbidden
	}
	query := strings.Join([]string{request.Title, request.FlowID, request.Repository, strings.Join(mapValues(request.FlowInputs), " ")}, " ")
	snapshot, resolveErr := r.bridge.FreezeTaskContext(ctx, workflowmemory.FreezeTaskContextRequest{Principal: principal, TaskID: taskID, Query: query})
	if resolveErr != nil {
		return remotetask.PersonalMemorySnapshot{}, resolveErr
	}
	return personalMemoryTaskSnapshot(snapshot), nil
}

func (r taskMemoryResolver) project(ctx context.Context, request remotetask.CreateRequest, taskID string) (remotetask.ProjectMemorySnapshot, error) {
	principal, ok := taskCreatorPrincipal(ctx, request)
	if !ok {
		return remotetask.ProjectMemorySnapshot{}, personalmemory.ErrForbidden
	}
	return r.bridge.FreezeProjectTaskContext(ctx, workflowmemory.FreezeProjectTaskContextRequest{Principal: principal, WorkspaceID: request.WorkspaceID, ProjectID: request.ProjectID, TaskID: taskID, Query: strings.Join([]string{request.Title, request.FlowID, request.Repository, strings.Join(mapValues(request.FlowInputs), " ")}, " ")})
}

// planningCallObserver 记录每次规划模型调用的遥测，并在开启内容采集时记录输入和输出。
// 每次调用时读取 OTel 运行时的 Recorder，与原来的闭包相同。
type planningCallObserver struct {
	statistics     *observabilityrun.Service
	captureContent bool
	otel           *observability.OTelRuntime
}

func (o planningCallObserver) observe(ctx context.Context, call flowplanner.PlanningModelCall) error {
	measurement := observability.PlanningCall{WorkspaceID: call.WorkspaceID, TaskID: call.TaskID, Phase: call.Phase, Kind: string(call.Kind), ToolName: call.ToolName, EndedAt: call.EndedAt, ModelID: call.ModelID, CallID: call.CallID, Pricing: call.Pricing, ReasoningIncludedInOutput: call.ReasoningIncludedInOutput, ReasoningTokens: call.Usage.ReasoningTokens, CacheReadTokens: call.Usage.CacheReadTokens, CacheWriteTokens: call.Usage.CacheWriteTokens, StartedAt: call.StartedAt, InputTokens: call.Usage.InputTokens, OutputTokens: call.Usage.OutputTokens, TotalTokens: call.Usage.TotalTokens, ModelCalls: call.Usage.ModelCalls, ToolCalls: call.Usage.ToolCalls, Err: call.Err}
	observability.RecordPlanningCall(ctx, measurement)
	if call.Content != nil {
		capture := observability.NewContentCapture(o.captureContent, o.otel.Recorder, observability.SnapshotView{WorkspaceID: call.WorkspaceID, TaskID: call.TaskID, ModelID: call.ModelID, WorkloadKind: "workflow"})
		for _, items := range [][]agentruntime.RuntimeContentItem{call.Content.Input, call.Content.Output} {
			for _, item := range items {
				capture.Record(ctx, observability.ContentInput{Role: item.Role, Source: item.Source, WorkNodeID: "__planning__", MessageID: item.MessageID, ContentType: item.ContentType, Body: item.Body})
			}
		}
	}
	if o.statistics != nil && o.statistics.Facts != nil && call.TaskID != "" {
		facts, err := observability.PlanningFacts(measurement)
		if err != nil {
			return err
		}
		err = o.statistics.RecordFacts(ctx, call.WorkspaceID, call.TaskID, facts)
		if err != nil && !errors.Is(err, observabilityrun.ErrRunNotFound) {
			return err
		}
	}
	return nil
}
