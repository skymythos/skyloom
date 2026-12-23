package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/employeelearning"
)

func employeeRootScope(root collaborationrun.Root) employee.ExecutionScope {
	scope := employee.ExecutionScope{WorkspaceID: root.WorkspaceID}
	if root.Project.Authority == collaborationrun.ProjectExecution {
		scope.ProjectID = root.Project.ID
	}
	if root.Audience.Kind == collaborationrun.AudienceGroup {
		scope.AudienceKind = "group"
		scope.AudienceID = root.Audience.ID
	}
	return scope
}
func (a *roleAutoRuntime) applyEmployeeMethod(ctx context.Context, p iam.Principal, root collaborationrun.Root, activation collaborationrun.CoordinatorActivation, raw json.RawMessage) (json.RawMessage, error) {
	if a.learning == nil {
		return nil, employee.ErrUnavailable
	}
	var q struct {
		EmployeeID  string `json:"employeeId"`
		EntryID     string `json:"entryId"`
		Revision    uint64 `json:"revision"`
		SessionID   string `json:"sessionId"`
		Instruction string `json:"instruction"`
	}
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&q) != nil {
		return nil, employee.ErrInvalid
	}
	scope := employeeRootScope(root)
	method, err := a.learning.PrepareMethod(ctx, p, q.EmployeeID, q.EntryID, q.Revision, scope)
	if err != nil {
		return nil, err
	}
	instruction := methodReferenceInstruction(method, strings.TrimSpace(q.Instruction))
	if len(instruction) > 16000 {
		return nil, employee.ErrInvalid
	}
	digest := sha256.Sum256([]byte(instruction))
	id := "method-" + roleAutoDigest([]string{root.ID, activation.InvocationID, q.EmployeeID, q.EntryID, hex.EncodeToString(digest[:]), q.SessionID})[:40]
	// 意图先落盘；只有执行账本证明同摘要真的执行完成，才会被MethodUse读取成Applied。
	err = a.learning.RecordMethodDelegation(ctx, p, employeelearning.MethodDelegation{EmployeeID: q.EmployeeID, EntryID: q.EntryID, Revision: q.Revision, WorkID: root.ID, TurnID: root.SourceTurnID, DelegationID: id, InputSHA256: hex.EncodeToString(digest[:]), Source: employeelearning.Source{WorkspaceID: root.WorkspaceID, ProjectID: scope.ProjectID, ConversationID: root.ConversationID, TurnID: root.SourceTurnID, AudienceKind: scope.AudienceKind, AudienceID: scope.AudienceID}})
	if err != nil {
		return nil, err
	}
	d, err := a.service.Dispatch(ctx, p, collaborationrun.DispatchRequest{RootID: root.ID, CoordinatorID: root.CoordinatorID, DelegationID: id, TargetSessionID: q.SessionID, Instruction: instruction}, a.control)
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"invocationId": d.ID, "sessionId": d.TargetSessionID, "status": d.State, "employeeId": q.EmployeeID, "entryId": q.EntryID, "revision": q.Revision, "applicationState": "pending_execution_review"})
}

func (a *roleAutoRuntime) methodDelegations(ctx context.Context, p iam.Principal, work, turn, entry string, revision uint64) ([]employeelearning.MethodDelegation, error) {
	if a.learning == nil || a.repo == nil || a.employees == nil {
		return nil, employee.ErrUnavailable
	}
	// 摘要只用于定位owner内目录，不根据角色猜归属；每个候选条目都再次核对来源和当前目录。
	directory, ok := a.employees.(interface {
		List(context.Context, iam.Principal, employee.ListRequest) (employee.Page, error)
	})
	if !ok {
		return nil, employee.ErrUnavailable
	}
	records := []employeelearning.MethodDelegation{}
	for page := 1; ; page++ {
		result, err := directory.List(ctx, p, employee.ListRequest{Page: page, Size: 100, Lifecycle: employee.Active})
		if err != nil {
			return nil, err
		}
		for _, emp := range result.Items {
			uses, err := a.learning.MethodDelegations(ctx, p, emp.EmployeeID, work, "", entry, revision)
			if err != nil {
				return nil, err
			}
			records = append(records, uses...)
		}
		if page*100 >= result.Total {
			break
		}
	}
	out := []employeelearning.MethodDelegation{}
	for _, use := range records {
		d, err := a.repo.GetDelegation(ctx, use.DelegationID)
		if errors.Is(err, collaborationrun.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if d.RootID != work || d.InputSHA256 != use.InputSHA256 || d.SourceTurnID != "" && d.SourceTurnID != use.TurnID {
			continue
		}
		root, err := a.repo.GetRoot(ctx, work)
		if err != nil {
			return nil, err
		}
		if root.OwnerUserID != p.SubjectID || root.ConversationID != use.Source.ConversationID || root.WorkspaceID != use.Source.WorkspaceID {
			return nil, employee.ErrForbidden
		}
		out = append(out, use)
	}
	return out, nil
}
func (a *roleAutoRuntime) WasDelegated(ctx context.Context, p iam.Principal, work, turn, entry string, revision uint64) (bool, error) {
	records, err := a.methodDelegations(ctx, p, work, turn, entry, revision)
	return len(records) > 0, err
}
func (a *roleAutoRuntime) MethodUse(ctx context.Context, p iam.Principal, work, turn, entry string, revision uint64, artifact string) (string, error) {
	records, err := a.methodDelegations(ctx, p, work, turn, entry, revision)
	if err != nil {
		return "", err
	}
	root, err := a.repo.GetRoot(ctx, work)
	if err != nil {
		return "", err
	}
	delivery, err := a.repo.CurrentDelivery(ctx, work)
	if err != nil {
		return "", err
	}
	if !delivery.Tested || delivery.RequirementRevision != root.RequirementRevision || delivery.ArtifactDigest != artifact || delivery.ReviewReceiptID == "" {
		return "", employee.ErrNotFound
	}
	for _, use := range records {
		d, err := a.repo.GetDelegation(ctx, use.DelegationID)
		if err != nil {
			return "", err
		}
		snapshot, snapErr := a.learning.RuntimeSnapshot(ctx, p, use.EmployeeID, d.ID)
		if errors.Is(snapErr, employee.ErrNotFound) {
			continue
		}
		if snapErr != nil {
			return "", snapErr
		}
		prepared := false
		for _, source := range snapshot.Sources {
			if source.Enabled && source.Kind == "employee_method_execution" && source.ID == entry && source.Version == fmt.Sprint(revision) {
				prepared = true
			}
		}
		if !prepared || snapshot.InputSHA256 != d.InputSHA256 || snapshot.WorkID != work {
			continue
		}
		if d.State == collaborationrun.DelegationSucceeded && d.RequirementRevision == root.RequirementRevision && d.ExecutionID != "" && d.CompletionID != "" {
			return use.DelegationID + ":" + delivery.ReviewReceiptID, nil
		}
	}
	return "", employee.ErrNotFound
}

func (a *roleAutoRuntime) employeeMethodCandidates(ctx context.Context, p iam.Principal, root collaborationrun.Root, raw json.RawMessage) (json.RawMessage, error) {
	var q struct {
		EmployeeID string `json:"employeeId"`
	}
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&q) != nil {
		return nil, employee.ErrInvalid
	}
	if q.EmployeeID == "" {
		directory, ok := a.employees.(interface {
			EnsureRoot(context.Context, iam.Principal) (employee.Instance, error)
		})
		if !ok {
			return nil, employee.ErrUnavailable
		}
		v, err := directory.EnsureRoot(ctx, p)
		if err != nil {
			return nil, err
		}
		q.EmployeeID = v.EmployeeID
	}
	scope := employeeRootScope(root)
	page, err := a.learning.Experience(ctx, p, employee.ExperienceQuery{EmployeeID: q.EmployeeID, ExecutionScope: scope, Kind: "method", Size: 100})
	if err != nil {
		return nil, err
	}
	return json.Marshal(page)
}

// PG 委派只存固定引用和正文摘要；正文由执行 preparer 从文件权威读取。
func methodReferenceInstruction(v employee.Experience, task string) string {
	digest := sha256.Sum256([]byte(v.Content))
	ref, _ := json.Marshal(struct {
		EmployeeID    string `json:"employeeId"`
		EntryID       string `json:"entryId"`
		Revision      uint64 `json:"revision"`
		ContentDigest string `json:"contentDigest"`
	}{v.EmployeeID, v.ID, v.Revision, hex.EncodeToString(digest[:])})
	return "SkyMythos 固定方法引用：" + string(ref) + "\n本次工作：\n" + task
}
