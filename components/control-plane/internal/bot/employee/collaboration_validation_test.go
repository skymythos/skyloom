package employee

import (
	"context"
	"errors"
	"strings"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type errorSharePublisher struct{ err error }

func (p errorSharePublisher) ShareEmployee(context.Context, iam.Principal, Instance, ShareRequest) (ShareResult, error) {
	return ShareResult{}, p.err
}

// storeOnly 只暴露旧 Store 合同，用于验证未实现 ShareStore 时仍走兼容提交路径。
type storeOnly struct{ Store }

type failingShareStore struct{ *memoryEmployeeStore }

func (s failingShareStore) SaveShare(context.Context, string, string, string, string, uint64, uint64, string) error {
	return ErrUnavailable
}

func TestCopyRejectsInvalidTargetsBeforeWriting(t *testing.T) {
	source := testEmployee("alice", "")
	root := testEmployee("alice", "")
	root.EmployeeID, root.Kind = "root", Root
	named := testEmployee("alice", "")
	named.EmployeeID, named.DisplayName = "named", "Employee"
	store := newMemoryEmployeeStore(source, root, named)
	learning := &copyLearningRecorder{}
	service := New(Config{Store: store, LearningCopier: learning})
	alice, scope := iamPrincipal("alice", "ws"), ExecutionScope{WorkspaceID: "ws"}
	cases := []struct {
		name      string
		principal iam.Principal
		request   CopyRequest
		want      error
	}{
		{"anonymous", iam.Principal{}, CopyRequest{SourceEmployeeID: "emp", DisplayName: "复制员工", ExecutionScope: scope}, ErrForbidden},
		{"workspace access", iamPrincipal("alice", ""), CopyRequest{SourceEmployeeID: "emp", DisplayName: "复制员工", ExecutionScope: scope}, ErrForbidden},
		{"workspace cannot write", iam.Principal{SubjectID: "carol", Memberships: []iam.Membership{{WorkspaceID: "ws", Role: iam.WorkspaceViewer}}}, CopyRequest{SourceEmployeeID: "emp", DisplayName: "复制员工", ExecutionScope: scope}, ErrForbidden},
		{"missing source", alice, CopyRequest{DisplayName: "复制员工", ExecutionScope: scope}, ErrInvalid},
		{"missing name", alice, CopyRequest{SourceEmployeeID: "emp", DisplayName: "  ", ExecutionScope: scope}, ErrInvalid},
		{"untrimmed name", alice, CopyRequest{SourceEmployeeID: "emp", DisplayName: " 复制员工 ", ExecutionScope: scope}, ErrInvalid},
		{"long name", alice, CopyRequest{SourceEmployeeID: "emp", DisplayName: strings.Repeat("员", 121), ExecutionScope: scope}, ErrInvalid},
		{"missing workspace", alice, CopyRequest{SourceEmployeeID: "emp", DisplayName: "复制员工"}, ErrInvalid},
		{"same name", alice, CopyRequest{SourceEmployeeID: "named", DisplayName: "employee", ExecutionScope: scope}, ErrInvalid},
		{"root source", alice, CopyRequest{SourceEmployeeID: "root", DisplayName: "复制员工", ExecutionScope: scope}, ErrInvalid},
	}
	rows := len(store.rows)
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := service.Copy(t.Context(), c.principal, "copy", c.request); !errors.Is(err, c.want) {
				t.Fatalf("copy error = %v, want %v", err, c.want)
			}
			if len(store.rows) != rows || len(learning.calls) != 0 {
				t.Fatalf("rejected copy wrote state: rows=%d calls=%d", len(store.rows), len(learning.calls))
			}
		})
	}
}

func TestCopyReplayReusesEmployeeAndRejectsChangedPayload(t *testing.T) {
	store := newMemoryEmployeeStore(testEmployee("alice", ""))
	learning := &copyLearningRecorder{}
	service := New(Config{Store: store, LearningCopier: learning})
	alice := iamPrincipal("alice", "ws")
	request := CopyRequest{SourceEmployeeID: "emp", DisplayName: "复制员工", ExecutionScope: ExecutionScope{WorkspaceID: "ws"}}
	first, err := service.Copy(t.Context(), alice, "copy", request)
	if err != nil || first.SourceEmployeeID != "emp" {
		t.Fatalf("copy = %#v %v", first, err)
	}
	changed := request
	changed.DisplayName = "另一个名字"
	if _, err = service.Copy(t.Context(), alice, "copy", changed); !errors.Is(err, ErrIdempotencyConflict) {
		t.Fatalf("changed payload = %v", err)
	}
	replay, err := service.Copy(t.Context(), alice, "copy", request)
	if err != nil || replay.EmployeeID != first.EmployeeID || len(store.rows) != 2 || len(learning.calls) != 2 {
		t.Fatalf("replay = %#v %v rows=%d calls=%d", replay, err, len(store.rows), len(learning.calls))
	}
}

func TestCopyDeepCopiesConfigurationAndKeepsSource(t *testing.T) {
	source := testEmployee("alice", "")
	source.Configuration.DefaultModel = &ModelRef{GatewayID: "gw", Model: "model"}
	source.Configuration.Roles = []string{"reviewer"}
	source.Configuration.Capabilities = []CapabilityRef{skillReference("review", "1.0.0", "sha256:review")}
	store := newMemoryEmployeeStore(source)
	learning := &copyLearningRecorder{}
	service := New(Config{Store: store, LearningCopier: learning})
	alice := iamPrincipal("alice", "ws")
	view, err := service.Copy(t.Context(), alice, "copy", CopyRequest{SourceEmployeeID: "emp", DisplayName: "复制员工", ExecutionScope: ExecutionScope{WorkspaceID: "ws"}})
	if err != nil {
		t.Fatal(err)
	}
	copied := store.rows[view.EmployeeID].Configuration
	if copied.DefaultModel == source.Configuration.DefaultModel || copied.DefaultModel.Model != "model" || len(copied.Roles) != 1 || len(copied.Capabilities) != 1 {
		t.Fatalf("copied configuration = %#v", copied)
	}
	source.Configuration.DefaultModel.Model = "changed"
	source.Configuration.Roles[0] = "changed"
	source.Configuration.Capabilities[0].Name = "changed"
	if copied.DefaultModel.Model != "model" || copied.Roles[0] != "reviewer" || copied.Capabilities[0].Name != "review" {
		t.Fatalf("source mutation leaked into copy: %#v", copied)
	}
}

func TestShareRejectsInvalidPolicyAndDependencies(t *testing.T) {
	store := newMemoryEmployeeStore(testEmployee("alice", "ws"))
	root := testEmployee("alice", "ws")
	root.EmployeeID, root.Kind = "root", Root
	retired := testEmployee("alice", "ws")
	retired.EmployeeID, retired.Lifecycle = "retired", Retired
	unconfigured := testEmployee("alice", "ws")
	unconfigured.EmployeeID, unconfigured.Configuration = "unconfigured", nil
	private := testEmployee("alice", "")
	private.EmployeeID = "private"
	for _, value := range []Instance{root, retired, unconfigured, private} {
		store.rows[value.EmployeeID] = value
	}
	alice, scope := iamPrincipal("alice", "ws"), ExecutionScope{WorkspaceID: "ws"}
	publisher := fixedSharePublisher{result: ShareResult{AssetID: "asset", ReleaseID: "release", Version: "1.0.0"}}
	service := New(Config{Store: store, SharePublisher: publisher})
	viewer := iam.Principal{SubjectID: "carol", Memberships: []iam.Membership{{WorkspaceID: "ws", Role: iam.WorkspaceViewer}}}
	multi := iam.Principal{SubjectID: "alice", Memberships: []iam.Membership{{WorkspaceID: "ws", Role: iam.WorkspaceMember}, {WorkspaceID: "other", Role: iam.WorkspaceMember}}}
	boom := errors.New("share publisher failed")
	cases := []struct {
		name    string
		service *Service
		p       iam.Principal
		request ShareRequest
		want    error
	}{
		{"missing employee", service, alice, ShareRequest{ExpectedRevision: 1, Scope: "workspace", ExecutionScope: scope}, ErrInvalid},
		{"anonymous", service, iam.Principal{}, ShareRequest{EmployeeID: "emp", ExpectedRevision: 1, Scope: "workspace", ExecutionScope: scope}, ErrForbidden},
		{"zero revision", service, alice, ShareRequest{EmployeeID: "emp", Scope: "workspace", ExecutionScope: scope}, ErrInvalid},
		{"invalid scope", service, alice, ShareRequest{EmployeeID: "emp", ExpectedRevision: 1, Scope: "private", ExecutionScope: scope}, ErrInvalid},
		{"root employee", service, alice, ShareRequest{EmployeeID: "root", ExpectedRevision: 1, Scope: "workspace", ExecutionScope: scope}, ErrInvalid},
		{"retired employee", service, alice, ShareRequest{EmployeeID: "retired", ExpectedRevision: 1, Scope: "workspace", ExecutionScope: scope}, ErrInvalid},
		{"unconfigured employee", service, alice, ShareRequest{EmployeeID: "unconfigured", ExpectedRevision: 1, Scope: "workspace", ExecutionScope: scope}, ErrInvalid},
		{"viewer cannot maintain", service, viewer, ShareRequest{EmployeeID: "emp", ExpectedRevision: 1, Scope: "workspace", ExecutionScope: scope}, ErrForbidden},
		{"workspace mismatch", service, multi, ShareRequest{EmployeeID: "emp", ExpectedRevision: 1, Scope: "workspace", ExecutionScope: ExecutionScope{WorkspaceID: "other"}}, ErrForbidden},
		{"private employee", service, alice, ShareRequest{EmployeeID: "private", ExpectedRevision: 1, Scope: "workspace"}, ErrForbidden},
		{"invisible employee", service, iamPrincipal("bob", "ws"), ShareRequest{EmployeeID: "private", ExpectedRevision: 1, Scope: "workspace", ExecutionScope: scope}, ErrNotFound},
		{"missing publisher", New(Config{Store: store}), alice, ShareRequest{EmployeeID: "emp", ExpectedRevision: 1, Scope: "workspace", ExecutionScope: scope}, ErrUnavailable},
		{"publisher failure", New(Config{Store: store, SharePublisher: errorSharePublisher{err: boom}}), alice, ShareRequest{EmployeeID: "emp", ExpectedRevision: 1, Scope: "workspace", ExecutionScope: scope}, boom},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := c.service.Share(t.Context(), c.p, "share", c.request); !errors.Is(err, c.want) {
				t.Fatalf("share error = %v, want %v", err, c.want)
			}
			if value := store.rows["emp"]; value.Revision != 1 || value.ShareAssetID != "" {
				t.Fatalf("rejected share wrote employee: %#v", value)
			}
		})
	}
}

func TestShareReportsSaveFailureAndSupportsLegacyStore(t *testing.T) {
	memory := newMemoryEmployeeStore(testEmployee("alice", "ws"))
	failing := New(Config{Store: failingShareStore{memoryEmployeeStore: memory}, SharePublisher: fixedSharePublisher{result: ShareResult{AssetID: "asset", Version: "1.0.0"}}})
	request := ShareRequest{EmployeeID: "emp", ExpectedRevision: 1, Scope: "workspace", ExecutionScope: ExecutionScope{WorkspaceID: "ws"}}
	if _, err := failing.Share(t.Context(), iamPrincipal("alice", "ws"), "share", request); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("save failure = %v", err)
	}
	if memory.rows["emp"].Revision != 1 || memory.rows["emp"].ShareAssetID != "" {
		t.Fatal("failed share wrote employee")
	}

	legacy := New(Config{Store: storeOnly{Store: memory}, SharePublisher: fixedSharePublisher{result: ShareResult{AssetID: "asset", ReleaseID: "release", Version: "1.0.0"}}})
	result, err := legacy.Share(t.Context(), iamPrincipal("alice", "ws"), "legacy", request)
	if err != nil || result.AssetID != "asset" {
		t.Fatalf("legacy share = %#v %v", result, err)
	}
	value := memory.rows["emp"]
	if value.Revision != 2 || value.ShareAssetID != "asset" || value.ShareVersion != "1.0.0" || value.ShareEmployeeRevision != 1 || value.LastEditorUserID != "alice" {
		t.Fatalf("legacy share pointer = %#v", value)
	}
	if _, err = legacy.Share(t.Context(), iamPrincipal("alice", "ws"), "legacy-stale", request); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("legacy stale share = %v", err)
	}
}
