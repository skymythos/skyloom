package employee

import (
	"context"
	"errors"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type copyLearningRecorder struct {
	calls [][2]string
	err   error
}

func (r *copyLearningRecorder) CopyLearning(_ context.Context, _ iam.Principal, source, target string) error {
	r.calls = append(r.calls, [2]string{source, target})
	return r.err
}

func TestCopyRequiresNewNameAndPreservesSourceProvenance(t *testing.T) {
	source := testEmployee("alice", "")
	store := newMemoryEmployeeStore(source)
	learning := &copyLearningRecorder{}
	service := New(Config{Store: store, LearningCopier: learning})
	alice := iamPrincipal("alice", "ws")
	if _, err := service.Copy(t.Context(), alice, "same", CopyRequest{SourceEmployeeID: "emp", DisplayName: source.DisplayName, ExecutionScope: ExecutionScope{WorkspaceID: "ws"}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("same name = %v", err)
	}
	view, err := service.Copy(t.Context(), alice, "copy", CopyRequest{SourceEmployeeID: "emp", DisplayName: "复制员工", ExecutionScope: ExecutionScope{WorkspaceID: "ws"}})
	if err != nil || view.EmployeeID == "emp" || view.DisplayName != "复制员工" || view.AuthoringWorkspaceID != "ws" || view.SourceEmployeeID != "emp" || view.ReadOnly {
		t.Fatalf("copy = %#v %v", view, err)
	}
	if len(learning.calls) != 1 || learning.calls[0] != [2]string{"emp", view.EmployeeID} {
		t.Fatalf("learning copy = %#v", learning.calls)
	}
	if store.rows["emp"].Configuration.Instructions != "old instructions" {
		t.Fatalf("source changed: %#v", store.rows["emp"])
	}
}

func TestCopyRequiresWritableWorkspace(t *testing.T) {
	store := newMemoryEmployeeStore(testEmployee("alice", ""))
	learning := &copyLearningRecorder{}
	service := New(Config{Store: store, LearningCopier: learning})
	if _, err := service.Copy(t.Context(), iamPrincipal("alice", ""), "copy", CopyRequest{SourceEmployeeID: "emp", DisplayName: "复制员工", ExecutionScope: ExecutionScope{WorkspaceID: "ws"}}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("no workspace write = %v", err)
	}
	if _, err := service.Copy(t.Context(), iamPrincipal("bob", "ws"), "copy", CopyRequest{SourceEmployeeID: "emp", DisplayName: "复制员工", ExecutionScope: ExecutionScope{WorkspaceID: "ws"}}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("invisible source = %v", err)
	}
	if len(learning.calls) != 0 {
		t.Fatalf("denied copy reached learning: %#v", learning.calls)
	}
}

func TestCopyFailsWithoutLearningAndRetriesWithoutDuplicateEmployee(t *testing.T) {
	store := newMemoryEmployeeStore(testEmployee("alice", ""))
	alice := iamPrincipal("alice", "ws")
	request := CopyRequest{SourceEmployeeID: "emp", DisplayName: "复制员工", ExecutionScope: ExecutionScope{WorkspaceID: "ws"}}
	if _, err := New(Config{Store: store}).Copy(t.Context(), alice, "copy", request); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("missing learning = %v", err)
	}
	if len(store.rows) != 1 {
		t.Fatalf("missing learning created employee: %#v", store.rows)
	}
	learning := &copyLearningRecorder{err: ErrUnavailable}
	service := New(Config{Store: store, LearningCopier: learning})
	if _, err := service.Copy(t.Context(), alice, "copy", request); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("learning failure = %v", err)
	}
	if len(store.rows) != 2 {
		t.Fatalf("copy row = %#v", store.rows)
	}
	learning.err = nil
	view, err := service.Copy(t.Context(), alice, "copy", request)
	if err != nil {
		t.Fatal(err)
	}
	if len(store.rows) != 2 || len(learning.calls) != 2 || learning.calls[1] != [2]string{"emp", view.EmployeeID} {
		t.Fatalf("retry duplicated employee: rows=%d calls=%#v", len(store.rows), learning.calls)
	}
}
