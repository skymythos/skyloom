package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/employeelearning"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/diagnosticexecution"
)

func (a employeeLearningSources) AuthorizeAudience(ctx context.Context, p iam.Principal, kind, id string) error {
	if kind != "group" {
		return nil
	}
	if a.groups == nil {
		return employee.ErrUnavailable
	}
	_, err := a.groups.Get(ctx, p, id)
	if errors.Is(err, groupchat.ErrForbidden) || errors.Is(err, groupchat.ErrNotFound) {
		return employee.ErrForbidden
	}
	return err
}

// 群成员收紧历史水位后，旧冻结正文不能继续作为经验来源。summary也必须有可核对的引用。
func groupHistoryPermitted(snapshot *workspaceagent.InstructionSnapshot, from int64) bool {
	if snapshot == nil {
		return false
	}
	for _, source := range snapshot.Sources {
		if source.Kind == "group_context" && source.Enabled {
			return validGroupContextPayload(source.Content, from)
		}
	}
	return false
}

func validGroupContextPayload(content string, from int64) bool {
	start := strings.Index(content, "{")
	if start < 0 {
		return false
	}
	var body struct {
		Summary    string `json:"summary"`
		References []struct {
			Seq int64 `json:"seq"`
		} `json:"summaryReferences"`
		Messages []struct {
			Seq int64 `json:"seq"`
		} `json:"messages"`
	}
	if json.Unmarshal([]byte(content[start:]), &body) != nil || (body.Summary != "" && len(body.References) == 0) {
		return false
	}
	for _, ref := range body.References {
		if ref.Seq < from {
			return false
		}
	}
	for _, message := range body.Messages {
		if message.Seq < from {
			return false
		}
	}
	return true
}

// employeeMethodUseReader 只接收执行权威产生的实际调用回执；不提供浏览器写入路径。
// MethodUse记录必须绑定原Turn、经验版本和当前交付产物，loaded快照不是实际调用。
type employeeMethodUseReader interface {
	MethodUse(context.Context, iam.Principal, string, string, string, uint64, string) (string, error)
}

func (a employeeLearningSources) ResolveAdoption(ctx context.Context, p iam.Principal, s employeelearning.Source, entry string, revision uint64) (employeelearning.AdoptionProof, error) {
	if s.DiagnosticExecutionID != "" || s.DiagnosticDelegationID != "" {
		return a.resolveDiagnosticAdoption(ctx, p, s, entry, revision)
	}
	resolved, err := a.Resolve(ctx, p, s)
	if err != nil {
		return employeelearning.AdoptionProof{}, err
	}
	// 独立 Task 的终态有工作来源，只有方法调用回执才能证明实际采用。
	if s.TaskID != "" {
		return employeelearning.AdoptionProof{WorkID: resolved.WorkID}, nil
	}
	detail, err := a.chat.GetConversation(ctx, p, s.WorkspaceID, s.ConversationID)
	if err != nil {
		return employeelearning.AdoptionProof{}, err
	}
	proof := employeelearning.AdoptionProof{WorkID: resolved.WorkID, TestsExecuted: resolved.TestsExecuted}
	markTurnExperienceLoaded(detail, s.TurnID, entry, revision, &proof)
	if err := a.markDelegatedExperienceLoaded(ctx, p, s.TurnID, entry, revision, &proof); err != nil {
		return proof, err
	}
	return a.resolveMethodUseReceipt(ctx, p, proof, s.TurnID, entry, revision)
}

func markTurnExperienceLoaded(detail workspaceagent.ConversationDetail, turnID, entry string, revision uint64, proof *employeelearning.AdoptionProof) {
	expectedVersion := fmt.Sprint(revision)
	for _, turn := range detail.Turns {
		if turn.ID != turnID || turn.Instructions == nil {
			continue
		}
		for _, instruction := range turn.Instructions.Sources {
			if instruction.Kind == "employee_experience" && instruction.Enabled && instruction.ID == entry && instruction.Version == expectedVersion {
				proof.Loaded = true
				proof.EntryRevision = revision
			}
		}
	}
}

func (a employeeLearningSources) markDelegatedExperienceLoaded(ctx context.Context, p iam.Principal, turnID, entry string, revision uint64, proof *employeelearning.AdoptionProof) error {
	if proof.WorkID == "" || a.uses == nil {
		return nil
	}
	delegated, ok := a.uses.(interface {
		WasDelegated(context.Context, iam.Principal, string, string, string, uint64) (bool, error)
	})
	if !ok {
		return nil
	}
	loaded, err := delegated.WasDelegated(ctx, p, proof.WorkID, turnID, entry, revision)
	if err != nil {
		return err
	}
	if loaded {
		proof.Loaded = true
		proof.EntryRevision = revision
	}
	return nil
}

func (a employeeLearningSources) resolveMethodUseReceipt(ctx context.Context, p iam.Principal, proof employeelearning.AdoptionProof, turnID, entry string, revision uint64) (employeelearning.AdoptionProof, error) {
	if !proof.Loaded || !proof.TestsExecuted || proof.WorkID == "" || a.uses == nil {
		return proof, nil
	}
	delivery, err := a.runs.CurrentDelivery(ctx, proof.WorkID)
	if err != nil {
		return proof, err
	}
	receipt, err := a.uses.MethodUse(ctx, p, proof.WorkID, turnID, entry, revision, delivery.ArtifactDigest)
	if errors.Is(err, employee.ErrNotFound) {
		return proof, nil
	}
	if err != nil {
		return proof, err
	}
	if receipt != "" {
		proof.Applied = true
		proof.ArtifactDigest = delivery.ArtifactDigest
		proof.ReceiptID = receipt
	}
	return proof, nil
}

func (a employeeLearningSources) EmployeeDelegationSources(ctx context.Context, p iam.Principal, ws, project string) ([]employeelearning.AssignedSource, error) {
	if a.members == nil {
		return nil, employee.ErrUnavailable
	}
	return a.members.EmployeeDelegationSources(ctx, p, ws, project)
}

func (a employeeLearningSources) Resolve(ctx context.Context, p iam.Principal, source employeelearning.Source) (employeelearning.ResolvedSource, error) {
	value, err := a.resolveSource(ctx, p, source)
	if err != nil {
		return value, err
	}
	if !a.memorySince.IsZero() && value.OccurredAt.Before(a.memorySince) {
		return employeelearning.ResolvedSource{}, employee.ErrNotFound
	}
	return value, nil
}

func (a employeeLearningSources) learningConversation(ctx context.Context, p iam.Principal, s employeelearning.Source) (workspaceagent.ConversationDetail, error) {
	d, err := a.chat.GetConversation(ctx, p, s.WorkspaceID, s.ConversationID)
	if err != nil {
		if errors.Is(err, workspaceagent.ErrForbidden) {
			return workspaceagent.ConversationDetail{}, employee.ErrForbidden
		}
		if errors.Is(err, workspaceagent.ErrNotFound) {
			return workspaceagent.ConversationDetail{}, employee.ErrNotFound
		}
		if errors.Is(err, workspaceagent.ErrAgentServerUnavailable) {
			return workspaceagent.ConversationDetail{}, errors.Join(employee.ErrSourceRuntimeUnavailable, err)
		}
		return workspaceagent.ConversationDetail{}, err
	}
	if d.Conversation.UserID != p.SubjectID || d.Conversation.ProjectID != s.ProjectID || d.Conversation.Type != workspaceagent.ConversationTypeAgentSession && d.Conversation.Type != workspaceagent.ConversationTypeAssistantChat {
		return workspaceagent.ConversationDetail{}, employee.ErrForbidden
	}
	return d, nil
}

func learningGroupBinding(source *workspaceagent.Turn) (string, string, error) {
	groupID, topicID := "", ""
	if source.Instructions != nil {
		for _, binding := range source.Instructions.Sources {
			if binding.Enabled && binding.Kind == "group_context_binding" {
				if binding.ID == "" || binding.Version == "" || groupID != "" && (groupID != binding.ID || topicID != binding.Version) {
					return "", "", employee.ErrForbidden
				}
				groupID, topicID = binding.ID, binding.Version
			}
		}
	}
	return groupID, topicID, nil
}

func validLearningGroup(g groupchat.Group, id, topic, user string) bool {
	return g.ID == id && g.TopicID == topic && g.Membership.UserID == user && g.Membership.Read
}

func appendLearningMessages(text *strings.Builder, messages []workspaceagent.Message, turnID string) (string, string) {
	var title, messageID string
	for _, m := range messages {
		if m.TurnID != turnID || (m.Role != "user" && m.Role != "assistant") {
			continue
		}
		text.WriteString(m.Role + ":\n" + m.Text + "\n\n")
		if m.Role == "user" && messageID == "" {
			title, messageID = workRecordTitle(m.Text), m.ID
		}
	}
	return title, messageID
}

func learningDeliveryTested(d collaborationrun.DeliveryJudgment, r collaborationrun.Root) bool {
	return d.RootID == r.ID && d.RequirementRevision == r.RequirementRevision && d.Tested && d.ArtifactDigest != "" && d.ReviewReceiptID != ""
}

func learningGroupError(err error) error {
	if errors.Is(err, groupchat.ErrForbidden) || errors.Is(err, groupchat.ErrNotFound) {
		return employee.ErrForbidden
	}
	return err
}

func (a employeeLearningSources) resolveDiagnosticAdoption(ctx context.Context, p iam.Principal, source employeelearning.Source, entry string, _ uint64) (employeelearning.AdoptionProof, error) {
	resolved, err := a.resolveDiagnosticSource(ctx, p, source)
	if err != nil {
		return employeelearning.AdoptionProof{}, err
	}
	receipt, record, err := a.diagnosticRecord(ctx, p, source)
	if err != nil {
		return employeelearning.AdoptionProof{}, err
	}
	detail, _, err := a.diagnosticAssignment(ctx, p, source)
	if err != nil {
		return employeelearning.AdoptionProof{}, err
	}
	proof := employeelearning.AdoptionProof{WorkID: resolved.WorkID, DiagnosticExecutionID: source.DiagnosticExecutionID, DiagnosticDelegationID: source.DiagnosticDelegationID}
	method := resolved.Executable
	if method == nil {
		return proof, nil
	}
	proof.SourceDigest, proof.CompiledDigest = method.SourceDigest, method.CompiledDigest
	proof.RuntimeDigest, proof.SDKVersion = method.RuntimeDigest, method.SDKVersion
	var identity diagnosticMethodIdentity
	if json.Unmarshal([]byte(record.Identity), &identity) != nil {
		return proof, employee.ErrInvalid
	}
	adoptedRevision, adopted := diagnosticAdoptedRevision(identity, entry, method.SourceDigest)
	if !adopted {
		return proof, nil
	}
	proof.Loaded, proof.Applied, proof.EntryRevision = true, true, adoptedRevision
	proof.ArtifactDigest = receipt.Digest
	proof.ReceiptID, proof.DiagnosticVerified = diagnosticUserValidation(detail, source.DiagnosticExecutionID)
	proof.DiagnosticVerified = proof.DiagnosticVerified && record.State == "completed" && proof.WorkID != ""
	return proof, nil
}

func diagnosticAdoptedRevision(identity diagnosticMethodIdentity, entry, digest string) (uint64, bool) {
	revision, err := strconv.ParseUint(identity.MethodRevision, 10, 64)
	valid := err == nil && revision > 0 && identity.MethodID == entry && identity.MethodRevision == strconv.FormatUint(revision, 10) && identity.MethodSourceDigest == digest
	return revision, valid
}

func (a employeeLearningSources) diagnosticHistoricalSources(ctx context.Context, p iam.Principal, workspaces []string, ws, project string) ([]employeelearning.AssignedSource, error) {
	if a.diagnostics == nil {
		return nil, nil
	}
	var out []employeelearning.AssignedSource
	for _, workspace := range slices.Compact(workspaces) {
		if !p.CanAccessWorkspace(workspace) || ws != "" && workspace != ws {
			continue
		}
		items, err := a.diagnosticWorkspaceSources(ctx, p, workspace, project)
		if err != nil {
			return nil, err
		}
		out = append(out, items...)
	}
	return out, nil
}

func (a employeeLearningSources) diagnosticWorkspaceSources(ctx context.Context, p iam.Principal, workspace, project string) ([]employeelearning.AssignedSource, error) {
	q := diagnosticexecution.OriginQuery{UserID: p.SubjectID, WorkspaceID: workspace, ProjectID: project, Limit: 100}
	var out []employeelearning.AssignedSource
	for {
		page, err := a.diagnostics.ForOriginPage(ctx, q)
		if err != nil {
			return nil, err
		}
		for _, receipt := range page.Receipts {
			source := diagnosticLearningSource(receipt)
			_, assigned, err := a.diagnosticAssignment(ctx, p, source)
			if errors.Is(err, employee.ErrForbidden) || errors.Is(err, employee.ErrNotFound) {
				continue
			}
			if err != nil {
				return nil, err
			}
			out = append(out, assigned)
		}
		if page.NextCursor == "" {
			return out, nil
		}
		q.Cursor = page.NextCursor
	}
}
