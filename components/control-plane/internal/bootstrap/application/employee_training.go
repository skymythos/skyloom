package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	skillbundle "github.com/SkyMythos-ai/fusion-harness/libraries/platform/capabilitybundle"
	"sort"
	"strings"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/employeelearning"
)

// TrainingSkill 在当前员工配置基线上保存完整方法文件和可执行快照。
func (a *employeeFormationPublisher) TrainingSkill(ctx context.Context, p iam.Principal, f employeelearning.Formation, entries []employee.Experience) (employeelearning.Artifact, error) {
	if a.employees == nil || f.TrainingTarget == nil || a.capabilities == nil || a.skillWorkspace == nil {
		return employeelearning.Artifact{}, employee.ErrUnavailable
	}
	current, err := a.employees.Get(ctx, p, f.Request.EmployeeID, employee.ExecutionScope{WorkspaceID: f.Request.WorkspaceID, ProjectID: f.Request.ProjectID})
	if err != nil {
		return employeelearning.Artifact{}, err
	}
	if !current.CanTrain || current.Kind != employee.Professional {
		return employeelearning.Artifact{}, employee.ErrForbidden
	}
	if current.Revision != f.TrainingTarget.EmployeeRevision {
		return employeelearning.Artifact{}, employee.ErrRevisionConflict
	}
	if err := validateFormedAsset(p, f, entries); err != nil {
		return employeelearning.Artifact{}, err
	}
	var bundle skillbundle.Result
	if hasExecutableExperience(entries) {
		if a.learning == nil {
			return employeelearning.Artifact{}, employee.ErrUnavailable
		}
		if err := executableFormationScope(p, f, entries); err != nil {
			return employeelearning.Artifact{}, err
		}
		_, bundle, err = a.compileExecutableSkill(ctx, p, f, entries)
	} else {
		_, bundle, err = compileTrainingSkill(p, f, entries, trainingMethodName(f, entries), trainingVersion(f))
	}
	if err != nil {
		return employeelearning.Artifact{}, err
	}
	return a.saveTrainingFiles(ctx, p, f, f.Request.WorkspaceID, f.TrainingTarget.Configuration.Capabilities, bundle)
}

func (a *employeeFormationPublisher) TrainingRole(ctx context.Context, p iam.Principal, f employeelearning.Formation, entries []employee.Experience, skills []employeelearning.Artifact) (employeelearning.Artifact, error) {
	if f.TrainingTarget == nil {
		return employeelearning.Artifact{}, employee.ErrInvalid
	}
	config := f.TrainingTarget.Configuration
	config.Instructions += "\n\n" + formationRoleInstructions(f, entries)
	config.Responsibility = formationResponsibility(f)
	refs := []assetlibrary.ManagedCapabilityReference{}
	for _, ref := range config.Capabilities {
		refs = append(refs, assetlibrary.ManagedCapabilityReference{Kind: ref.Kind, Name: ref.Name, Version: ref.Version, Digest: ref.Digest, AssetID: ref.AssetID})
	}
	updated, err := trainedRoleRefs(refs, skills)
	if err != nil {
		return employeelearning.Artifact{}, err
	}
	config.Capabilities = []employee.CapabilityRef{}
	for _, ref := range updated {
		config.Capabilities = append(config.Capabilities, employee.CapabilityRef{Kind: ref.Kind, Name: ref.Name, Version: ref.Version, Digest: ref.Digest, AssetID: ref.AssetID})
	}
	return employeelearning.Artifact{Kind: "employee", ID: f.Request.EmployeeID, Name: f.Request.Name, Configuration: &config}, nil
}

// ApplyTraining 以训练基线原子替换当前配置，重试沿同一幂等命令恢复。
func (a *employeeFormationPublisher) ApplyTraining(ctx context.Context, p iam.Principal, f employeelearning.Formation, artifact employeelearning.Artifact) (string, error) {
	if a.employees == nil || f.TrainingTarget == nil || artifact.Kind != "employee" || artifact.ID != f.Request.EmployeeID || artifact.Configuration == nil {
		return "", employee.ErrInvalid
	}
	current, err := a.employees.Get(ctx, p, f.Request.EmployeeID, employee.ExecutionScope{WorkspaceID: f.Request.WorkspaceID, ProjectID: f.Request.ProjectID})
	if err != nil {
		return "", err
	}
	result, err := a.employees.Save(ctx, p, "training-"+f.ID, employee.SaveRequest{EmployeeID: current.EmployeeID, ExpectedRevision: f.TrainingTarget.EmployeeRevision, DisplayName: current.DisplayName, Configuration: *artifact.Configuration, ExecutionScope: employee.ExecutionScope{WorkspaceID: f.Request.WorkspaceID, ProjectID: f.Request.ProjectID}})
	if err != nil {
		return "", err
	}
	return result.EmployeeID, nil
}

func trainedRoleRefs(original []assetlibrary.ManagedCapabilityReference, skills []employeelearning.Artifact) ([]assetlibrary.ManagedCapabilityReference, error) {
	refs := append([]assetlibrary.ManagedCapabilityReference(nil), original...)
	seen := map[string]bool{}
	for _, skill := range skills {
		if skill.Kind != "skill" || skill.Name == "" || skill.Version == "" || skill.Digest == "" || seen[skill.Name] {
			return nil, employee.ErrInvalid
		}
		seen[skill.Name] = true
		refs = replaceTrainingSkillRef(refs, skill)
	}
	sort.Slice(refs, func(i, j int) bool {
		if refs[i].Kind != refs[j].Kind {
			return refs[i].Kind < refs[j].Kind
		}
		return refs[i].Name < refs[j].Name
	})
	return refs, nil
}
func replaceTrainingSkillRef(refs []assetlibrary.ManagedCapabilityReference, skill employeelearning.Artifact) []assetlibrary.ManagedCapabilityReference {
	for i := range refs {
		if refs[i].Kind == "skill" && refs[i].Name == skill.Name {
			refs[i].Version, refs[i].Digest = skill.Version, skill.Digest
			// 本次产物由 registry 发布，不能沿用旧 Marketplace 资产寻址。
			refs[i].AssetID = ""
			return refs
		}
	}
	return append(refs, assetlibrary.ManagedCapabilityReference{Kind: "skill", Name: skill.Name, Version: skill.Version, Digest: skill.Digest})
}

func trainingVersion(f employeelearning.Formation) string {
	sum := sha256.Sum256([]byte(f.ID))
	return "0.0.0-training.t" + hex.EncodeToString(sum[:12])
}

func trainingMethodName(f employeelearning.Formation, entries []employee.Experience) string {
	keys := make([]string, 0, len(entries))
	for _, e := range entries {
		keys = append(keys, e.EmployeeID+"\x00"+e.ID)
	}
	sort.Strings(keys)
	sum := sha256.Sum256([]byte(f.Request.EmployeeID + "\x00" + strings.Join(keys, "\x00")))
	return "trained-" + hex.EncodeToString(sum[:20])
}

// trainingEmployee 固定训练基线；已经应用本次精确发布版后允许 metadata 修订继续前进。

func compileTrainingSkill(p iam.Principal, f employeelearning.Formation, entries []employee.Experience, name, version string) (string, skillbundle.Result, error) {
	manifest := "apiVersion: fusion.io/v1alpha1\nkind: Skill\nmetadata:\n  name: " + name + "\n  owner: " + p.SubjectID + "\n  version: " + version + "\n  origin: employee_internal\n"
	compiler, err := skillbundle.New(skillbundle.DefaultLimits)
	if err != nil {
		return "", skillbundle.Result{}, err
	}
	description, _ := json.Marshal(f.Request.Intent)
	bundle, err := compiler.Compile([]skillbundle.File{{Path: "SKILL.md", Mode: 0644, Content: []byte("---\nname: " + name + "\ndescription: " + string(description) + "\nversion: " + version + "\n---\n\n" + experienceInstructions(f, entries))}, {Path: "manifest.yaml", Mode: 0644, Content: []byte(manifest)}})
	return manifest, bundle, err
}
