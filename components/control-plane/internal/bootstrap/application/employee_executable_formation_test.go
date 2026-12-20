package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	memorytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/personalmemory"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/skillworkspacetest"

	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store/memstore"

	recordstest "github.com/SkyMythos-ai/fusion-harness/libraries/testkit/records"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	skillworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/skill/workspace"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/employeelearning"
	skillbundle "github.com/SkyMythos-ai/fusion-harness/libraries/platform/capabilitybundle"
)

type executableFormationSources struct {
	employeelearning.Sources
	code  map[string][]byte
	err   error
	reads atomic.Int32
}

func (s *executableFormationSources) ReadExecutable(_ context.Context, p iam.Principal, method employee.ExecutableMethod) ([]byte, error) {
	s.reads.Add(1)
	if s.err != nil {
		return nil, s.err
	}
	if p.SubjectID != "owner" {
		return nil, employee.ErrForbidden
	}
	code, ok := s.code[method.ArtifactRef]
	if !ok {
		return nil, employee.ErrNotFound
	}
	return append([]byte(nil), code...), nil
}

type executableFormationFixture struct {
	publisher employeeFormationPublisher
	sources   *executableFormationSources
	trees     *skillworkspacetest.MemoryRepository
	metadata  *capabilityregistry.Memory
	blobs     *managedAssetBlobs
	p         iam.Principal
	formation employeelearning.Formation
	entries   []employee.Experience
}

func newExecutableFormationFixture(t *testing.T) *executableFormationFixture {
	memStore := memstore.New()

	t.Helper()
	backend, err := recordstest.New(recordstest.Config{Root: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	f := &executableFormationFixture{p: profilePrincipal("owner"), sources: &executableFormationSources{code: map[string][]byte{}}, metadata: capabilityregistry.NewMemory(), blobs: &managedAssetBlobs{values: map[string][]byte{}}}
	f.publisher.learning, err = employeelearning.New(employeelearning.Config{Memory: memStore, Records: backend, Employees: employee.New(employee.Config{}), Sources: f.sources, Distiller: memorytest.NativeDistiller(memStore, methodDraftFixture{})})
	if err != nil {
		t.Fatal(err)
	}
	f.publisher.capabilities, err = capabilityregistry.New(f.metadata, f.blobs)
	if err != nil {
		t.Fatal(err)
	}
	f.trees = skillworkspacetest.NewMemoryRepository()
	f.setRegistry(t, f.publisher.capabilities)
	f.formation = employeelearning.Formation{ID: strings.Repeat("a", 64), AssetScope: "workspace", Request: employeelearning.FormRequest{WorkspaceID: "ws", Name: "诊断方法", Intent: "按实际输入核对记录"}}
	for _, id := range []string{"first", "second"} {
		code := []byte("export default async function(input: { path: string }, diagnostic) {\n  return diagnostic.readFile({ path: input.path }); // " + id + "\n}\n")
		sum := sha256.Sum256(code)
		method := &employee.ExecutableMethod{ArtifactRef: "private/" + id, SourceDigest: "sha256:" + hex.EncodeToString(sum[:]), CompiledDigest: strings.Repeat("b", 64), RuntimeDigest: strings.Repeat("c", 64), SDKVersion: "1", EntryPoint: "default", InputSchema: json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}},"required":["path"],"additionalProperties":false}`), RequiredTools: []string{"readFile"}}
		f.sources.code[method.ArtifactRef] = code
		f.entries = append(f.entries, employee.Experience{ID: id, EmployeeID: "employee", Title: id, Content: "核对真实返回", Kind: "method", State: "active", Revision: 3, WorkspaceID: "source-ws", ProjectID: "source-project", Generalized: true, Executable: method})
	}
	return f
}

func (f *executableFormationFixture) setRegistry(t *testing.T, registry *capabilityregistry.Registry) {
	t.Helper()
	f.publisher.capabilities = registry
	var err error
	f.publisher.skillWorkspace, err = skillworkspace.New(f.trees, registry)
	if err != nil {
		t.Fatal(err)
	}
}

func (f *executableFormationFixture) saved(t *testing.T, artifact employeelearning.Artifact) capabilityregistry.Capability {
	t.Helper()
	value, err := f.metadata.Load(t.Context(), artifact.ID)
	if err != nil || value.Draft != nil || len(value.Releases) != 1 || value.Tags["latest"] != artifact.Version {
		t.Fatalf("missing saved snapshot: %+v %v", value, err)
	}
	return value
}

func (f *executableFormationFixture) tree(t *testing.T, artifact employeelearning.Artifact) skillworkspace.Draft {
	t.Helper()
	value, err := f.publisher.skillWorkspace.Get(t.Context(), f.p, skillworkspace.GetRequest{WorkspaceID: "ws", CapabilityID: artifact.ID})
	if err != nil {
		t.Fatal(err)
	}
	return value
}

func TestExecutableFormationStoresActualScriptsAndParameterSchemas(t *testing.T) {
	t.Parallel()
	f := newExecutableFormationFixture(t)
	artifact, err := f.publisher.skillExecutable(t.Context(), f.p, f.formation, f.entries)
	if err != nil || artifact.IsDraft {
		t.Fatalf("artifact: %+v %v", artifact, err)
	}
	value := f.saved(t, artifact)
	if value.Scope != capabilityregistry.ScopeWorkspace || value.OwnerUserID != f.p.SubjectID || value.WorkspaceID != "ws" {
		t.Fatalf("unexpected publication or scope: %+v", value)
	}
	archive := f.blobs.values[value.Releases[0].SHA256]
	sum := sha256.Sum256(archive)
	if artifact.Digest != "sha256:"+hex.EncodeToString(sum[:]) {
		t.Fatal("artifact is not bound to the saved archive")
	}
	verifyExecutableFormationArchive(t, f, archive)
}

func verifyExecutableFormationArchive(t *testing.T, f *executableFormationFixture, archive []byte) {
	t.Helper()
	compiler, err := skillbundle.New(skillbundle.DefaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if _, err := compiler.Extract(archive, dir); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "references/executable-methods.json"))
	var methods []formedExecutableMethod
	if err != nil || json.Unmarshal(raw, &methods) != nil || len(methods) != 2 {
		t.Fatalf("method metadata: %s %v", raw, err)
	}
	for i, method := range methods {
		verifyExecutableFormationMethod(t, f, dir, method, f.entries[i])
	}
	instructions, err := os.ReadFile(filepath.Join(dir, "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{"diagnostic_execute__v1", "code、input", "schema", "每次调用仍需核对当前来源授权", "source/compiled/runtime digest", "SDK"} {
		if !strings.Contains(string(instructions), expected) {
			t.Fatalf("missing execution instruction %q", expected)
		}
	}
}

func verifyExecutableFormationMethod(t *testing.T, f *executableFormationFixture, dir string, method formedExecutableMethod, entry employee.Experience) {
	t.Helper()
	code, err := os.ReadFile(filepath.Join(dir, method.Script))
	if err != nil || string(code) != string(f.sources.code[entry.Executable.ArtifactRef]) {
		t.Fatalf("script bytes changed: %v", err)
	}
	sum := sha256.Sum256(code)
	actual, _ := json.Marshal(method.Executable)
	expected, _ := json.Marshal(entry.Executable)
	if entry.Executable.SourceDigest != "sha256:"+hex.EncodeToString(sum[:]) || string(actual) != string(expected) {
		t.Fatal("fixed source or runtime metadata changed")
	}
	parameters, err := os.ReadFile(filepath.Join(dir, method.Parameters))
	if err != nil || string(parameters) != string(entry.Executable.InputSchema) {
		t.Fatalf("input parameters changed: %s %v", parameters, err)
	}
	if method.EmployeeID != entry.EmployeeID || method.EntryID != entry.ID || method.Revision != entry.Revision || method.WorkspaceID != entry.WorkspaceID || method.ProjectID != entry.ProjectID || !method.Generalized {
		t.Fatal("source scope or fixed revision lost")
	}
}

func TestExecutableFormationRetryIsStableAndContentConflicts(t *testing.T) {
	t.Parallel()
	f := newExecutableFormationFixture(t)
	first, err := f.publisher.skillExecutable(t.Context(), f.p, f.formation, f.entries)
	if err != nil {
		t.Fatal(err)
	}
	before := f.tree(t, first).Revision
	reordered := []employee.Experience{f.entries[1], f.entries[0]}
	replay, err := f.publisher.skillExecutable(t.Context(), f.p, f.formation, reordered)
	if err != nil || replay != first || f.tree(t, first).Revision != before || f.sources.reads.Load() != 4 {
		t.Fatalf("retry changed draft or skipped reauthorization: %+v %v", replay, err)
	}
	f.entries[0].Content += "新步骤"
	if _, err := f.publisher.skillExecutable(t.Context(), f.p, f.formation, f.entries); !errors.Is(err, employee.ErrRevisionConflict) {
		t.Fatalf("changed content silently replaced: %v", err)
	}
	if f.tree(t, first).Revision != before {
		t.Fatal("conflict mutated frozen draft")
	}
}

func TestExecutableFormationReauthorizesAndVerifiesSourceOnRetry(t *testing.T) {
	t.Parallel()
	for _, failure := range []error{employee.ErrForbidden, employee.ErrNotFound, employee.ErrUnavailable} {
		t.Run(failure.Error(), func(t *testing.T) {
			f := newExecutableFormationFixture(t)
			artifact, err := f.publisher.skillExecutable(t.Context(), f.p, f.formation, f.entries)
			if err != nil {
				t.Fatal(err)
			}
			f.sources.err = failure
			if _, err = f.publisher.skillExecutable(t.Context(), f.p, f.formation, f.entries); !errors.Is(err, failure) {
				t.Fatalf("source failure hidden by stored draft: %v", err)
			}
			if f.tree(t, artifact).Revision != 1 {
				t.Fatal("failed retry changed draft")
			}
		})
	}
	f := newExecutableFormationFixture(t)
	f.sources.code[f.entries[0].Executable.ArtifactRef] = []byte("changed source")
	if _, err := f.publisher.skillExecutable(t.Context(), f.p, f.formation, f.entries); !errors.Is(err, employee.ErrRevisionConflict) {
		t.Fatalf("replaced source accepted: %v", err)
	}
	visible, err := f.publisher.capabilities.List(t.Context(), f.p, capabilityregistry.ListRequest{WorkspaceID: "ws", Kind: capabilityregistry.KindSkill, IncludeInternal: true})
	if err != nil || len(visible) != 0 {
		t.Fatalf("invalid source saved a draft: %+v %v", visible, err)
	}
}

func TestExecutableTrainingSavesActualSourcesAndAppliesExactSnapshot(t *testing.T) {
	t.Parallel()
	f := newExecutableFormationFixture(t)
	ctx := t.Context()
	profile := newEmployeeProfileFixture(t)
	scope := employee.ExecutionScope{WorkspaceID: "ws"}
	current, err := profile.directory.Save(ctx, f.p, "create-training", employee.SaveRequest{DisplayName: "本人员工", Configuration: employee.Configuration{Instructions: "保留指令", Capabilities: []employee.CapabilityRef{}}, ExecutionScope: scope})
	if err != nil {
		t.Fatal(err)
	}
	f.publisher.employees = profile.directory
	f.formation.Request.EmployeeID = current.EmployeeID
	f.formation.TrainingTarget = &employeelearning.TrainingTarget{EmployeeRevision: current.Revision, Configuration: *current.Configuration}

	stale := f.formation
	baseline := *f.formation.TrainingTarget
	baseline.EmployeeRevision++
	stale.TrainingTarget = &baseline
	if _, err := f.publisher.TrainingSkill(ctx, f.p, stale, f.entries); !errors.Is(err, employee.ErrRevisionConflict) || f.sources.reads.Load() != 0 {
		t.Fatalf("stale employee baseline read executable sources: %v", err)
	}

	skill, err := f.publisher.TrainingSkill(ctx, f.p, f.formation, f.entries)
	if err != nil || skill.IsDraft {
		t.Fatalf("saved executable training: %+v %v", skill, err)
	}
	value := f.saved(t, skill)
	verifyExecutableFormationArchive(t, f, f.blobs.values[value.Releases[0].SHA256])
	role, err := f.publisher.TrainingRole(ctx, f.p, f.formation, f.entries, []employeelearning.Artifact{skill})
	if err != nil || role.IsDraft || role.Kind != "employee" || role.Configuration == nil {
		t.Fatalf("saved executable role: %+v %v", role, err)
	}
	if id, err := f.publisher.ApplyTraining(ctx, f.p, f.formation, role); err != nil || id != current.EmployeeID {
		t.Fatalf("applied executable training: %s %v", id, err)
	}
	updated, err := profile.directory.Get(ctx, f.p, current.EmployeeID, scope)
	if err != nil || updated.Revision != current.Revision+1 || len(updated.Configuration.Capabilities) != 1 || updated.Configuration.Capabilities[0].Digest != skill.Digest {
		t.Fatalf("trained current configuration: %+v %v", updated, err)
	}
}
