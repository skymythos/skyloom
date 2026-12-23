package employee

import (
	"context"
	"errors"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type previewerFixture struct {
	result  PreviewResult
	err     error
	request PreviewRequest
	calls   int
}

func (f *previewerFixture) Preview(_ context.Context, _ iam.Principal, request PreviewRequest) (PreviewResult, error) {
	f.calls++
	f.request = request
	return f.result, f.err
}

func previewRequest() PreviewRequest {
	return PreviewRequest{
		DisplayName: "研究助理",
		Prompt:      "总结这份资料",
		Configuration: Configuration{
			Responsibility: "核对来源",
			Instructions:   "先核对来源再回答",
		},
		ExecutionScope: ExecutionScope{WorkspaceID: "ws"},
	}
}

func previewPrincipal() iam.Principal {
	return iam.Principal{SubjectID: "alice", Memberships: []iam.Membership{{UserID: "alice", WorkspaceID: "ws", Role: iam.WorkspaceMember}}}
}

func TestPreviewRunsWithoutPersistingEmployeeState(t *testing.T) {
	previewer := &previewerFixture{result: PreviewResult{Output: "真实回答", Model: "model-a", Dependencies: []PreviewDependency{{Kind: "model", Name: "model-a", Status: "connected"}}}}
	service := New(Config{Store: newMemoryEmployeeStore(), Previewer: previewer})

	result, err := service.Preview(t.Context(), previewPrincipal(), previewRequest())
	if err != nil {
		t.Fatal(err)
	}
	if previewer.calls != 1 || previewer.request.Prompt != "总结这份资料" {
		t.Fatalf("previewer = %#v", previewer)
	}
	if result.Output != "真实回答" || result.Persisted || len(result.Dependencies) != 1 || result.Limitations == nil {
		t.Fatalf("result = %#v", result)
	}
}

func TestPreviewRejectsInvalidDraftBeforeCallingModel(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*PreviewRequest)
	}{
		{name: "empty prompt", mutate: func(r *PreviewRequest) { r.Prompt = "  " }},
		{name: "empty instructions", mutate: func(r *PreviewRequest) { r.Configuration.Instructions = "" }},
		{name: "untrimmed name", mutate: func(r *PreviewRequest) { r.DisplayName = " 研究助理 " }},
		{name: "duplicate capability", mutate: func(r *PreviewRequest) {
			ref := CapabilityRef{Kind: "skill", Name: "cite", Version: "1.0.0", Digest: "sha256:cite"}
			r.Configuration.Capabilities = []CapabilityRef{ref, ref}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			previewer := &previewerFixture{}
			service := New(Config{Store: newMemoryEmployeeStore(), Previewer: previewer})
			request := previewRequest()
			c.mutate(&request)
			if _, err := service.Preview(t.Context(), previewPrincipal(), request); !errors.Is(err, ErrInvalid) {
				t.Fatalf("Preview() error = %v", err)
			}
			if previewer.calls != 0 {
				t.Fatalf("previewer called %d times", previewer.calls)
			}
		})
	}
}

func TestPreviewRequiresWorkspaceAccessAndPreviewer(t *testing.T) {
	previewer := &previewerFixture{}
	service := New(Config{Store: newMemoryEmployeeStore(), Previewer: previewer})
	if _, err := service.Preview(t.Context(), iam.Principal{SubjectID: "alice"}, previewRequest()); !errors.Is(err, ErrForbidden) {
		t.Fatalf("Preview() error = %v", err)
	}
	request := previewRequest()
	request.ExecutionScope = ExecutionScope{}
	if _, err := New(Config{Store: newMemoryEmployeeStore()}).Preview(t.Context(), iam.Principal{SubjectID: "alice"}, request); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("Preview() error = %v", err)
	}
}

func TestPreviewPropagatesModelFailure(t *testing.T) {
	previewer := &previewerFixture{err: ErrPersonalCredentialRequired}
	service := New(Config{Store: newMemoryEmployeeStore(), Previewer: previewer})
	if _, err := service.Preview(t.Context(), previewPrincipal(), previewRequest()); !errors.Is(err, ErrPersonalCredentialRequired) {
		t.Fatalf("Preview() error = %v", err)
	}
}
