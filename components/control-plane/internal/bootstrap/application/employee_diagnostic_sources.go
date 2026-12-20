package application

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"

	appdiag "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/sandboxdiagnostics"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/employeelearning"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/diagnosticexecution"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic/codemode"
)

type diagnosticMethodIdentity = appdiag.MethodIdentity

func diagnosticLearningSource(r diagnosticexecution.Receipt) employeelearning.Source {
	o := r.Scope.Origin
	return employeelearning.Source{WorkspaceID: r.Scope.Target.WorkspaceID, ProjectID: o.ProjectID, ConversationID: o.ConversationID, TurnID: o.TurnID, AudienceKind: "", AudienceID: "", DiagnosticDelegationID: r.Scope.DelegationID, DiagnosticExecutionID: r.ExecutionID}
}

func (a employeeLearningSources) diagnosticRecord(ctx context.Context, p iam.Principal, source employeelearning.Source) (diagnosticexecution.Receipt, codemode.Record, error) {
	if a.diagnostics == nil || !diagnosticLearningOwner(p, p.SubjectID, source.WorkspaceID) {
		return diagnosticexecution.Receipt{}, codemode.Record{}, employee.ErrForbidden
	}
	receipt, err := a.diagnostics.Find(ctx, diagnosticexecution.OriginQuery{UserID: p.SubjectID, WorkspaceID: source.WorkspaceID, ProjectID: source.ProjectID, ConversationID: source.ConversationID, TurnID: source.TurnID, DelegationID: source.DiagnosticDelegationID, ExecutionID: source.DiagnosticExecutionID})
	if err != nil {
		return receipt, codemode.Record{}, diagnosticSourceError(err)
	}
	if !diagnosticReceiptMatches(receipt, source, p.SubjectID) {
		return receipt, codemode.Record{}, employee.ErrForbidden
	}
	_, raw, err := a.diagnostics.Read(ctx, receipt.Scope, receipt.ExecutionID, "terminal")
	if err != nil {
		return receipt, codemode.Record{}, diagnosticSourceError(err)
	}
	var record codemode.Record
	if json.Unmarshal(raw, &record) != nil || record.ID != source.DiagnosticExecutionID || record.Execution == nil {
		return receipt, record, employee.ErrNotReady
	}
	return receipt, record, nil
}

func diagnosticReceiptMatches(receipt diagnosticexecution.Receipt, source employeelearning.Source, user string) bool {
	return diagnosticLearningSource(receipt) == source && receipt.Scope.UserID == user && receipt.Scope.Origin.AudienceKind == "personal" && receipt.Scope.Origin.AudienceID == user
}

func diagnosticConversationMatches(detail workspaceagent.ConversationDetail, user string, source employeelearning.Source) bool {
	conversation := detail.Conversation
	return conversation.Type == workspaceagent.ConversationTypeAssistantChat && conversation.UserID == user && conversation.WorkspaceID == source.WorkspaceID && conversation.ID == source.ConversationID && conversation.ProjectID == source.ProjectID && appdiag.OriginTurn(detail, source.TurnID)
}

func diagnosticExecutable(receipt diagnosticexecution.Receipt, record codemode.Record) *employee.ExecutableMethod {
	result := record.Execution
	if result == nil || result.CompiledDigest == "" || result.SourceDigest != codemode.Digest(record.Request.Code) {
		return nil
	}
	var identity diagnosticMethodIdentity
	if json.Unmarshal([]byte(record.Identity), &identity) != nil || len(identity.InputSchema) == 0 {
		return nil
	}
	return &employee.ExecutableMethod{ArtifactRef: receipt.ID, SourceDigest: result.SourceDigest, CompiledDigest: result.CompiledDigest, RuntimeDigest: codemode.Digest(record.RuntimeDigest + "\n" + result.RuntimeVersion), SDKVersion: record.SDKVersion, EntryPoint: "default", InputSchema: identity.InputSchema, RequiredTools: identity.RequiredTools}
}

func (a employeeLearningSources) diagnosticAssignment(ctx context.Context, p iam.Principal, source employeelearning.Source) (workspaceagent.ConversationDetail, employeelearning.AssignedSource, error) {
	if a.chat == nil || a.employees == nil {
		return workspaceagent.ConversationDetail{}, employeelearning.AssignedSource{}, employee.ErrUnavailable
	}
	detail, err := a.chat.GetConversation(ctx, p, source.WorkspaceID, source.ConversationID)
	if err != nil {
		return detail, employeelearning.AssignedSource{}, diagnosticSourceError(err)
	}
	if !diagnosticConversationMatches(detail, p.SubjectID, source) {
		return detail, employeelearning.AssignedSource{}, employee.ErrForbidden
	}
	root, err := a.employees.EnsureRoot(ctx, p)
	if err != nil {
		return detail, employeelearning.AssignedSource{}, diagnosticSourceError(err)
	}
	for _, turn := range detail.Turns {
		if turn.ID != source.TurnID {
			continue
		}
		assigned, err := conversationTurnSource(detail, turn, root.EmployeeID)
		if err != nil {
			return detail, assigned, err
		}
		if assigned.Source.AudienceKind == "group" {
			return detail, assigned, employee.ErrForbidden
		}
		assigned.Source = source
		return detail, assigned, nil
	}
	return detail, employeelearning.AssignedSource{}, employee.ErrNotFound
}

func (a employeeLearningSources) resolveDiagnosticSource(ctx context.Context, p iam.Principal, source employeelearning.Source) (employeelearning.ResolvedSource, error) {
	receipt, record, err := a.diagnosticRecord(ctx, p, source)
	if err != nil {
		return employeelearning.ResolvedSource{}, err
	}
	_, assigned, err := a.diagnosticAssignment(ctx, p, source)
	if err != nil {
		return employeelearning.ResolvedSource{}, err
	}
	parent := source
	parent.DiagnosticExecutionID, parent.DiagnosticDelegationID, parent.AudienceKind, parent.AudienceID = "", "", "", ""
	resolved, err := a.Resolve(ctx, p, parent)
	if err != nil {
		return resolved, err
	}
	if receipt.Scope.Target.Kind == "task" {
		workID, err := a.diagnosticTaskWork(ctx, p, receipt)
		if err != nil {
			return resolved, err
		}
		resolved.WorkID, resolved.WorkAssociation = workID, "resolved"
	}
	resolved.EmployeeID, resolved.Outcome, resolved.TestsExecuted = assigned.EmployeeID, "unknown", false
	resolved.Executable = diagnosticExecutable(receipt, record)
	// 运行完成仅证明程序执行；诊断正确性由后续独立工作验证，代码正文不进入经验文本。
	resolved.Text += "\n诊断执行状态：" + record.State + "；诊断结论尚未独立验证。\n"
	var identity diagnosticMethodIdentity
	if json.Unmarshal([]byte(record.Identity), &identity) == nil && identity.MethodID != "" {
		// 固定方法复用只收集采用证据，等待独立确认；重复提炼会改写正在等待确认的版本。
		resolved.Text = ""
	}
	return resolved, nil
}

func (a employeeLearningSources) diagnosticTaskWork(ctx context.Context, p iam.Principal, receipt diagnosticexecution.Receipt) (string, error) {
	if a.tasks == nil {
		return "", employee.ErrUnavailable
	}
	target := receipt.Scope.Target
	task, err := a.tasks.Snapshot(ctx, target.WorkspaceID, target.ID)
	if err != nil {
		return "", err
	}
	if task.TaskID != target.ID || task.WorkspaceID != target.WorkspaceID || task.CreatedByUserID != p.SubjectID {
		return "", employee.ErrForbidden
	}
	// 沿 Task 学习已有的独立工作身份；重试、补查和跨节点诊断都仍属于同一 Task。
	return task.TaskID, nil
}

func diagnosticSourceError(err error) error {
	switch {
	case errors.Is(err, diagnosticexecution.ErrDenied), errors.Is(err, workspaceagent.ErrForbidden):
		return employee.ErrForbidden
	case errors.Is(err, diagnosticexecution.ErrNotFound), errors.Is(err, workspaceagent.ErrNotFound):
		return employee.ErrNotFound
	default:
		return err
	}
}

func (a employeeLearningSources) ReadExecutable(ctx context.Context, p iam.Principal, method employee.ExecutableMethod) ([]byte, error) {
	if a.diagnostics == nil {
		return nil, employee.ErrUnavailable
	}
	receipt, err := a.diagnostics.Repository.Get(ctx, method.ArtifactRef)
	if err != nil {
		return nil, diagnosticSourceError(err)
	}
	_, record, err := a.diagnosticRecord(ctx, p, diagnosticLearningSource(receipt))
	if err != nil {
		return nil, err
	}
	actual := diagnosticExecutable(receipt, record)
	expectedJSON, marshalErr := json.Marshal(actual)
	methodJSON, methodErr := json.Marshal(method)
	var expected, provided any
	if actual == nil || marshalErr != nil || methodErr != nil || json.Unmarshal(expectedJSON, &expected) != nil || json.Unmarshal(methodJSON, &provided) != nil || !reflect.DeepEqual(expected, provided) {
		return nil, employee.ErrRevisionConflict
	}
	return []byte(record.Request.Code), nil
}
