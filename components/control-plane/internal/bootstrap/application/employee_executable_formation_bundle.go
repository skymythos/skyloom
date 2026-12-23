package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/employeelearning"
	skillbundle "github.com/SkyMythos-ai/fusion-harness/libraries/platform/capabilitybundle"
)

type formedExecutableMethod struct {
	EmployeeID  string                    `json:"employeeId"`
	EntryID     string                    `json:"entryId"`
	Revision    uint64                    `json:"revision"`
	WorkspaceID string                    `json:"workspaceId,omitempty"`
	ProjectID   string                    `json:"projectId,omitempty"`
	Generalized bool                      `json:"generalized"`
	Script      string                    `json:"script"`
	Parameters  string                    `json:"parameters"`
	Executable  employee.ExecutableMethod `json:"executable"`
}

func executableSkillManifest(p iam.Principal, f employeelearning.Formation) string {
	owner, _ := json.Marshal(p.SubjectID)
	return "apiVersion: fusion.io/v1alpha1\nkind: Skill\nmetadata:\n  name: " + formationName(f) + "\n  owner: " + string(owner) + "\n  version: 1.0.0\n  origin: employee_internal\n"
}

func (a employeeFormationPublisher) executableSkillFiles(ctx context.Context, p iam.Principal, f employeelearning.Formation, entries []employee.Experience) ([]skillbundle.File, error) {
	ordered := append([]employee.Experience(nil), entries...)
	sort.Slice(ordered, func(i, j int) bool { return executableEntryKey(ordered[i]) < executableEntryKey(ordered[j]) })
	files := []skillbundle.File{{Path: "manifest.yaml", Content: []byte(executableSkillManifest(p, f))}}
	methods := []formedExecutableMethod{}
	seen := map[string]bool{}
	for _, entry := range ordered {
		key := executableEntryKey(entry)
		if seen[key] {
			return nil, employee.ErrInvalid
		}
		seen[key] = true
		if entry.Executable == nil {
			continue
		}
		method, script, err := a.executableMethodFiles(ctx, p, entry)
		if err != nil {
			return nil, err
		}
		methods = append(methods, method)
		files = append(files, script...)
	}
	metadata, err := json.MarshalIndent(methods, "", "  ")
	if err != nil {
		return nil, err
	}
	files = append(files, skillbundle.File{Path: "references/executable-methods.json", Content: metadata})
	files = append(files, skillbundle.File{Path: "SKILL.md", Content: []byte(executableSkillInstructions(f, ordered, methods))})
	return files, nil
}

func executableEntryKey(entry employee.Experience) string {
	return entry.EmployeeID + "\x00" + entry.ID
}

func (a employeeFormationPublisher) executableMethodFiles(ctx context.Context, p iam.Principal, entry employee.Experience) (formedExecutableMethod, []skillbundle.File, error) {
	code, err := a.learning.ReadExecutable(ctx, p, *entry.Executable)
	if err != nil {
		return formedExecutableMethod{}, nil, err
	}
	sum := sha256.Sum256([]byte(executableEntryKey(entry)))
	stem := "method-" + hex.EncodeToString(sum[:])
	method := formedExecutableMethod{
		EmployeeID: entry.EmployeeID, EntryID: entry.ID, Revision: entry.Revision,
		WorkspaceID: entry.WorkspaceID, ProjectID: entry.ProjectID, Generalized: entry.Generalized,
		Script: "scripts/" + stem + ".ts", Parameters: "parameters/" + stem + ".schema.json", Executable: *entry.Executable,
	}
	files := []skillbundle.File{{Path: method.Script, Content: code}, {Path: method.Parameters, Content: entry.Executable.InputSchema}}
	return method, files, nil
}

func executableSkillInstructions(f employeelearning.Formation, entries []employee.Experience, methods []formedExecutableMethod) string {
	description, _ := json.Marshal(f.Request.Intent)
	b := strings.Builder{}
	fmt.Fprintf(&b, "---\nname: %s\ndescription: %s\nversion: 1.0.0\n---\n\n%s\n\n", formationName(f), description, experienceInstructions(f, entries))
	b.WriteString("## 可执行方法\n\n此产物保存后可作为方法使用。保存不代表已执行，每次调用仍需核对当前来源授权、输入与执行权限。\n\n")
	b.WriteString("执行前读取 references/executable-methods.json，核对来源范围、参数 schema、所需工具及固定的 source/compiled/runtime digest 与 SDK 版本。仅在当前用户仍可访问来源且宿主提供对应只读诊断能力时采用。\n\n")
	b.WriteString("按对应参数 schema 构造 JSON 输入，由宿主以 scripts 中的原始 TypeScript 正文和该 JSON 输入调用 diagnostic_execute__v1（code、input）；入口及 SDK 以元数据为准。宿主重新编译并核对固定摘要、当前工具权限和执行预算。禁止直接以 Node 或 shell 执行，不得补充隐式默认参数或修改代码后沿用旧摘要。\n\n")
	for _, method := range methods {
		fmt.Fprintf(&b, "- 方法 %s/%s（revision %d）：源码 `%s`，参数 `%s`，入口 `%s`，SDK `%s`。\n", method.EmployeeID, method.EntryID, method.Revision, method.Script, method.Parameters, method.Executable.EntryPoint, method.Executable.SDKVersion)
	}
	b.WriteString("\n执行后检查真实返回结果与工具回执；新一次调用或变更后的代码需要新的执行证据，不沿用历史成功结论。\n")
	return b.String()
}
