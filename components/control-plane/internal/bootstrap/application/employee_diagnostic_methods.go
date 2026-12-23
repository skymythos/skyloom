package application

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/employeelearning"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic/codemode"
)

type diagnosticLearningMethods struct {
	sources  employeeLearningSources
	learning *employeelearning.Service
}

func (m diagnosticLearningMethods) Methods(ctx context.Context, p iam.Principal, request sandboxdiagnostic.Request) ([]sandboxdiagnostic.ExecutableScript, error) {
	if request.Origin == nil || m.learning == nil {
		return nil, nil
	}
	source := employeelearning.Source{WorkspaceID: request.Target.WorkspaceID, ProjectID: request.Origin.ProjectID, ConversationID: request.Origin.ConversationID, TurnID: request.Origin.TurnID}
	_, assigned, err := m.sources.diagnosticAssignment(ctx, p, source)
	if err != nil {
		return nil, err
	}
	q := employee.ExperienceQuery{EmployeeID: assigned.EmployeeID, ExecutionScope: employee.ExecutionScope{WorkspaceID: source.WorkspaceID}, Size: 100}
	var methods []sandboxdiagnostic.ExecutableScript
	for {
		page, err := m.learning.Experience(ctx, p, q)
		if err != nil {
			return nil, err
		}
		selected, err := m.methodPage(ctx, p, request, page.Items)
		if err != nil {
			return nil, err
		}
		methods = append(methods, selected...)
		if len(methods) >= sandboxdiagnostic.MaxExecutableScripts {
			return boundDiagnosticMethods(methods[:sandboxdiagnostic.MaxExecutableScripts]), nil
		}
		if !page.HasMore || page.NextCursor == "" {
			return boundDiagnosticMethods(methods), nil
		}
		q.Cursor = page.NextCursor
	}
}

func (m diagnosticLearningMethods) methodPage(ctx context.Context, p iam.Principal, request sandboxdiagnostic.Request, entries []employee.Experience) ([]sandboxdiagnostic.ExecutableScript, error) {
	var selected []sandboxdiagnostic.ExecutableScript
	for _, entry := range entries {
		if !diagnosticMethodApplicable(request, entry) {
			continue
		}
		method := entry.Executable
		code, err := m.learning.ReadExecutable(ctx, p, *method)
		if err != nil {
			return nil, err
		}
		if !diagnosticMethodPortable(request, entry, code) {
			continue
		}
		selected = append(selected, sandboxdiagnostic.ExecutableScript{ID: entry.ID, Revision: strconv.FormatUint(entry.Revision, 10), Description: entry.Title, SourceDigest: strings.TrimPrefix(method.SourceDigest, "sha256:"), Code: string(code), InputSchema: method.InputSchema, RequiredTools: method.RequiredTools})
		if len(selected) == sandboxdiagnostic.MaxExecutableScripts {
			break
		}
	}
	return selected, nil
}

func diagnosticMethodApplicable(request sandboxdiagnostic.Request, entry employee.Experience) bool {
	if entry.Executable == nil || entry.State != "active" && entry.State != "candidate" {
		return false
	}
	return diagnosticMethodToolsAvailable(request, entry.Executable.RequiredTools)
}

func diagnosticMethodPortable(request sandboxdiagnostic.Request, entry employee.Experience, code []byte) bool {
	if entry.ProjectID == "" || entry.ProjectID == request.Origin.ProjectID {
		return true
	}
	// 仅将无来源定位信息的方法用于另一个已授权项目的实际验证；发布仍由 Formation 门槛控制。
	text := entry.Title + entry.Content + string(code) + string(entry.Executable.InputSchema)
	for _, id := range []string{entry.ProjectID, entry.WorkspaceID} {
		if len(id) >= 4 && strings.Contains(text, id) {
			return false
		}
	}
	return true
}

func boundDiagnosticMethods(methods []sandboxdiagnostic.ExecutableScript) []sandboxdiagnostic.ExecutableScript {
	for len(methods) > 0 {
		raw, err := json.Marshal(methods)
		if err == nil && len(raw) <= sandboxdiagnostic.MaxExecutableMethodsBytes {
			return methods
		}
		methods = methods[:len(methods)-1]
	}
	return methods
}

func diagnosticMethodToolsAvailable(request sandboxdiagnostic.Request, tools []string) bool {
	for _, name := range tools {
		if name == "readFile" || name == "listFiles" {
			continue
		}
		if request.Queries == nil || request.Queries.Tools[name] == "" {
			return false
		}
	}
	return true
}

func (m diagnosticLearningMethods) Recheck(ctx context.Context, p iam.Principal, request sandboxdiagnostic.Request, artifact sandboxdiagnostic.ExecutionArtifact) error {
	record, identity, err := collectedDiagnosticIdentity(artifact)
	if err != nil {
		return err
	}
	if identity.MethodID == "" {
		return nil
	}
	revision, valid := diagnosticAdoptedRevision(identity, identity.MethodID, codemode.Digest(record.Request.Code))
	if !valid || request.Origin == nil {
		return employee.ErrForbidden
	}
	source := employeelearning.Source{WorkspaceID: request.Target.WorkspaceID, ProjectID: request.Origin.ProjectID, ConversationID: request.Origin.ConversationID, TurnID: request.Origin.TurnID}
	_, assigned, err := m.sources.diagnosticAssignment(ctx, p, source)
	if err != nil {
		return err
	}
	version, found, err := m.learning.RecallVersion(ctx, p, assigned.EmployeeID, identity.MethodID, revision)
	if err != nil {
		return err
	}
	if !diagnosticRecalledMethodUsable(version, found) {
		return employee.ErrForbidden
	}
	code, err := m.learning.ReadExecutable(ctx, p, *version.Experience.Executable)
	if err != nil {
		return err
	}
	if string(code) != record.Request.Code {
		return employee.ErrRevisionConflict
	}
	return nil
}

func collectedDiagnosticIdentity(artifact sandboxdiagnostic.ExecutionArtifact) (codemode.Record, diagnosticMethodIdentity, error) {
	var record codemode.Record
	var identity diagnosticMethodIdentity
	if json.Unmarshal(artifact.Body, &record) != nil || json.Unmarshal([]byte(record.Identity), &identity) != nil {
		return record, identity, employee.ErrInvalid
	}
	return record, identity, nil
}

func diagnosticRecalledMethodUsable(version employeelearning.StoredExperience, found bool) bool {
	return found && !version.Excluded && version.Experience.Executable != nil
}
