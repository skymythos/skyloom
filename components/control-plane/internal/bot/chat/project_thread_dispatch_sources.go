package workspaceagent

import (
	"context"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// ProjectThreadDispatchSource 只向服务端协调器暴露持久意图的可信发起轮次；不注册为模型工具。
type ProjectThreadDispatchSource struct {
	WorkItemID        string
	OperationRevision uint64
	Revision          uint64
	RequestSHA256     string
	OperationID       string
	SourceTurnID      string
	Phase             string
}

// Pending 将unknown和待决策阶段保留为义务；取消只有经真实停止确认成为cancelled后解除。
func (s ProjectThreadDispatchSource) Pending() bool {
	return s.Phase != "planned" && !dispatchTerminal(s.Phase)
}

// ListPendingProjectThreadDispatchSources 查询完整可信作用域中尚未收敛意图的来源。
// 例如pending_capacity+source=a返回a；settled/cancelled/rejected不返回；跨组织或失权返回拒绝。
func (a *Application) ListPendingProjectThreadDispatchSources(ctx context.Context, p iam.Principal, workspace, project, parent string) ([]ProjectThreadDispatchSource, error) {
	if a == nil || !canReadDispatchScope(p, workspace) {
		return nil, ErrForbidden
	}
	if !validDispatchIDs(ProjectThreadDispatchRequest{WorkspaceID: workspace, ProjectID: project, ParentConversationID: parent, WorkItemID: "scope"}) {
		return nil, ErrInvalid
	}
	values := []ProjectThreadDispatchSource{}
	if a.dispatches == nil {
		return values, nil
	}
	records, err := a.dispatchRecordsForScope(ctx, p, workspace, project, parent)
	if err != nil {
		return nil, err
	}
	for _, record := range records {
		source, include, err := dispatchSourceForScope(record, p, workspace, project, parent)
		if err != nil {
			return nil, err
		}
		if include {
			values = append(values, source)
		}
	}
	return values, nil
}

func dispatchSourceForScope(record dispatchRecord, p iam.Principal, workspace, project, parent string) (ProjectThreadDispatchSource, bool, error) {
	o := record.Operation
	if o.OrganizationID != dispatchOrganization(p, workspace) {
		return ProjectThreadDispatchSource{}, false, nil
	}
	if o.UserID != p.SubjectID || o.WorkspaceID != workspace || o.ProjectID != project || o.ParentConversationID != parent {
		return ProjectThreadDispatchSource{}, false, ErrForbidden
	}
	source := ProjectThreadDispatchSource{OperationID: o.ID, WorkItemID: o.WorkItemID, OperationRevision: o.OperationRevision, Revision: o.Revision, RequestSHA256: o.RequestSHA256, SourceTurnID: record.SourceTurn, Phase: o.Phase}
	return source, source.Pending() && source.SourceTurnID != "", nil
}
