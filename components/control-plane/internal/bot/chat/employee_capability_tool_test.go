package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
)

type employeeCapabilityValidatorFake struct {
	called    bool
	principal identity.Principal
	workspace string
	refs      []assetlibrary.ManagedCapabilityReference
	err       error
}

func (fake *employeeCapabilityValidatorFake) ValidateEmployeeCapabilities(_ context.Context, principal identity.Principal, workspaceID string, refs []assetlibrary.ManagedCapabilityReference) error {
	fake.called, fake.principal, fake.workspace, fake.refs = true, principal, workspaceID, append([]assetlibrary.ManagedCapabilityReference(nil), refs...)
	return fake.err
}

func employeeCapabilityDigest(seed string) string {
	value := strings.Repeat(seed, 64)
	return "sha256:" + value[:64]
}

func TestEmployeeProposalCarriesCanonicalCapabilityRefsAndRevalidates(t *testing.T) {
	service, err := workspaceagent.NewProposalService(chattest.NewMemoryProposalRepository())
	if err != nil {
		t.Fatal(err)
	}
	validator := &employeeCapabilityValidatorFake{}
	if err = service.SetEmployeeCapabilityValidator(validator); err != nil {
		t.Fatal(err)
	}
	tool, err := workspaceagent.NewAuthorizedProposalTool(service, "conversation-1", "turn-1", "workspace-a", "user-a")
	if err != nil {
		t.Fatal(err)
	}
	principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	digest := employeeCapabilityDigest("ab")
	proposal, err := tool.ProposeEmployee(identity.WithPrincipal(t.Context(), principal), workspaceagent.ProposalEmployeeInput{
		Summary: "创建调研专员", Name: "调研专员",
		CapabilityRefs: []workspaceagent.EmployeeCapabilityRef{
			{Kind: "skill", Name: "review", Version: "1.2.0", Digest: "SHA256:" + strings.ToUpper(strings.TrimPrefix(digest, "sha256:"))},
			{Kind: "mcp", Name: "issues", Version: "2.0.0", Digest: digest, AssetID: "00000000-0000-4000-8000-000000000001"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	var payload struct {
		CapabilityRefs []workspaceagent.EmployeeCapabilityRef `json:"capabilityRefs"`
	}
	if err = json.Unmarshal(proposal.Payload, &payload); err != nil {
		t.Fatal(err)
	}
	if len(payload.CapabilityRefs) != 2 || payload.CapabilityRefs[0].Digest != digest || payload.CapabilityRefs[0].AssetID != "" || payload.CapabilityRefs[1].Kind != "mcp" {
		t.Fatalf("payload capabilityRefs = %#v", payload.CapabilityRefs)
	}
	if !validator.called || validator.principal.SubjectID != "user-a" || validator.workspace != "workspace-a" || len(validator.refs) != 2 || validator.refs[0].Kind != "skill" || validator.refs[0].Digest != digest {
		t.Fatalf("validator call = %#v", validator)
	}
}

func TestEmployeeProposalOmitsAbsentCapabilityRefs(t *testing.T) {
	service, err := workspaceagent.NewProposalService(chattest.NewMemoryProposalRepository())
	if err != nil {
		t.Fatal(err)
	}
	validator := &employeeCapabilityValidatorFake{}
	if err = service.SetEmployeeCapabilityValidator(validator); err != nil {
		t.Fatal(err)
	}
	tool, err := workspaceagent.NewAuthorizedProposalTool(service, "conversation-1", "turn-1", "workspace-a", "user-a")
	if err != nil {
		t.Fatal(err)
	}
	proposal, err := tool.ProposeEmployee(t.Context(), workspaceagent.ProposalEmployeeInput{Summary: "创建调研专员", Name: "调研专员"})
	if err != nil {
		t.Fatal(err)
	}
	var payload map[string]json.RawMessage
	if err = json.Unmarshal(proposal.Payload, &payload); err != nil {
		t.Fatal(err)
	}
	if _, found := payload["capabilityRefs"]; found {
		t.Fatalf("payload must omit capabilityRefs: %s", proposal.Payload)
	}
	if validator.called {
		t.Fatal("empty refs must not invoke the capability validator")
	}
}

func TestEmployeeProposalRejectsForgedOrMalformedCapabilityRefs(t *testing.T) {
	service, err := workspaceagent.NewProposalService(chattest.NewMemoryProposalRepository())
	if err != nil {
		t.Fatal(err)
	}
	validator := &employeeCapabilityValidatorFake{err: workspaceagent.ErrInvalid}
	if err = service.SetEmployeeCapabilityValidator(validator); err != nil {
		t.Fatal(err)
	}
	tool, err := workspaceagent.NewAuthorizedProposalTool(service, "conversation-1", "turn-1", "workspace-a", "user-a")
	if err != nil {
		t.Fatal(err)
	}
	principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	digest := employeeCapabilityDigest("cd")
	valid := workspaceagent.EmployeeCapabilityRef{Kind: "skill", Name: "review", Version: "1.2.0", Digest: digest}
	for name, refs := range map[string][]workspaceagent.EmployeeCapabilityRef{
		"bad kind":         {{Kind: "agent", Name: "review", Version: "1.2.0", Digest: digest}},
		"floating version": {{Kind: "skill", Name: "review", Version: "latest", Digest: digest}},
		"raw digest":       {{Kind: "skill", Name: "review", Version: "1.2.0", Digest: strings.TrimPrefix(digest, "sha256:")}},
		"bad asset id":     {{Kind: "skill", Name: "review", Version: "1.2.0", Digest: digest, AssetID: "not-a-uuid"}},
		"duplicate ref":    {valid, valid},
		"duplicate skill":  {valid, {Kind: "skill", Name: "review", Version: "1.3.0", Digest: digest}},
		"duplicate asset":  {{Kind: "skill", Name: "one", Version: "1.2.0", Digest: digest, AssetID: "00000000-0000-4000-8000-000000000002"}, {Kind: "mcp", Name: "two", Version: "1.2.0", Digest: digest, AssetID: "00000000-0000-4000-8000-000000000002"}},
		"server rejection": {{Kind: "skill", Name: "forged", Version: "1.2.0", Digest: digest}},
	} {
		_, err := tool.ProposeEmployee(identity.WithPrincipal(t.Context(), principal), workspaceagent.ProposalEmployeeInput{Summary: "创建员工", Name: "员工", CapabilityRefs: refs})
		if !errors.Is(err, workspaceagent.ErrInvalid) {
			t.Fatalf("%s error = %v, want ErrInvalid", name, err)
		}
	}
}

func TestEmployeeProposalRequiresMatchingPrincipalForCapabilityRefs(t *testing.T) {
	service, err := workspaceagent.NewProposalService(chattest.NewMemoryProposalRepository())
	if err != nil {
		t.Fatal(err)
	}
	validator := &employeeCapabilityValidatorFake{}
	if err = service.SetEmployeeCapabilityValidator(validator); err != nil {
		t.Fatal(err)
	}
	tool, err := workspaceagent.NewAuthorizedProposalTool(service, "conversation-1", "turn-1", "workspace-a", "user-a")
	if err != nil {
		t.Fatal(err)
	}
	input := workspaceagent.ProposalEmployeeInput{Summary: "创建员工", Name: "员工", CapabilityRefs: []workspaceagent.EmployeeCapabilityRef{{Kind: "skill", Name: "review", Version: "1.2.0", Digest: employeeCapabilityDigest("ef")}}}
	for name, ctx := range map[string]context.Context{
		"missing principal": t.Context(),
		"different user":    identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "user-b", WorkspaceIDs: []string{"workspace-a"}}),
		"foreign workspace": identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-b"}}),
	} {
		if _, err := tool.ProposeEmployee(ctx, input); !errors.Is(err, workspaceagent.ErrForbidden) {
			t.Fatalf("%s error = %v, want ErrForbidden", name, err)
		}
	}
	if validator.called {
		t.Fatal("capability validator must not run without a matching principal")
	}
}

func TestEmployeeCapabilityQueryToolsExposeAndAuthorizeCatalog(t *testing.T) {
	catalog := &employeeCapabilityCatalogFake{search: []workspaceagent.EmployeeCapabilityCandidate{{
		Kind: "skill", Name: "review", DisplayName: "代码审查", Version: "1.2.0", Digest: employeeCapabilityDigest("12"), AssetID: "00000000-0000-4000-8000-000000000003",
	}}}
	searchTool, err := workspaceagent.NewEmployeeCapabilitySearchTool(catalog)
	if err != nil {
		t.Fatal(err)
	}
	getTool, err := workspaceagent.NewEmployeeCapabilityGetTool(catalog)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = workspaceagent.NewQueryToolRegistry(searchTool, getTool); err != nil {
		t.Fatalf("query tool definitions are invalid: %v", err)
	}
	principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	ctx := identity.WithPrincipal(t.Context(), principal)
	output, err := searchTool.Executor.ExecuteQuery(ctx, workspaceagent.QueryToolCall{WorkspaceID: "workspace-a", Arguments: json.RawMessage(`{"query":"review","kind":"skill","limit":5}`)})
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Candidates []workspaceagent.EmployeeCapabilityCandidate `json:"candidates"`
		Count      int                                          `json:"count"`
		Query      string                                       `json:"query"`
		NextStep   string                                       `json:"nextStep"`
		Guidance   string                                       `json:"guidance"`
	}
	if err = json.Unmarshal(output, &result); err != nil || result.Count != 1 || result.Candidates[0].Digest != employeeCapabilityDigest("12") || result.Query != "review" || result.NextStep != "select_relevant_candidates" || result.Guidance == "" {
		t.Fatalf("search output = %s err = %v", output, err)
	}
	if catalog.searchRequest.WorkspaceID != "workspace-a" || catalog.searchRequest.Query != "review" || catalog.searchRequest.Kind != "skill" || catalog.searchRequest.Limit != 5 {
		t.Fatalf("search request = %#v", catalog.searchRequest)
	}
	output, err = getTool.Executor.ExecuteQuery(ctx, workspaceagent.QueryToolCall{WorkspaceID: "workspace-a", Arguments: json.RawMessage(`{"kind":"agent","assetId":"00000000-0000-4000-8000-000000000003"}`)})
	if err != nil {
		t.Fatal(err)
	}
	var got workspaceagent.EmployeeCapabilityCandidate
	if err = json.Unmarshal(output, &got); err != nil || got.Kind != "agent" || len(got.CapabilityRefs) != 1 {
		t.Fatalf("get output = %s err = %v", output, err)
	}
	if _, err = searchTool.Executor.ExecuteQuery(t.Context(), workspaceagent.QueryToolCall{WorkspaceID: "workspace-a", Arguments: json.RawMessage(`{"query":"review"}`)}); !errors.Is(err, workspaceagent.ErrQueryToolAuthorization) {
		t.Fatalf("missing principal error = %v", err)
	}
	if _, err = getTool.Executor.ExecuteQuery(ctx, workspaceagent.QueryToolCall{WorkspaceID: "workspace-b", Arguments: json.RawMessage(`{"kind":"agent","assetId":"00000000-0000-4000-8000-000000000003"}`)}); !errors.Is(err, workspaceagent.ErrQueryToolAuthorization) {
		t.Fatalf("foreign workspace error = %v", err)
	}
}

type employeeCapabilityCatalogFake struct {
	search        []workspaceagent.EmployeeCapabilityCandidate
	searchRequest workspaceagent.EmployeeCapabilitySearchRequest
	getRequest    workspaceagent.EmployeeCapabilityGetRequest
}

func (fake *employeeCapabilityCatalogFake) SearchEmployeeCapabilities(_ context.Context, _ identity.Principal, request workspaceagent.EmployeeCapabilitySearchRequest) ([]workspaceagent.EmployeeCapabilityCandidate, error) {
	fake.searchRequest = request
	return fake.search, nil
}

func (fake *employeeCapabilityCatalogFake) GetEmployeeCapability(_ context.Context, _ identity.Principal, request workspaceagent.EmployeeCapabilityGetRequest) (workspaceagent.EmployeeCapabilityCandidate, error) {
	fake.getRequest = request
	return workspaceagent.EmployeeCapabilityCandidate{Kind: "agent", Name: "reviewer", Version: "1.0.0", Digest: employeeCapabilityDigest("34"), AssetID: request.AssetID, CapabilityRefs: []workspaceagent.EmployeeCapabilityRef{{Kind: "skill", Name: "review", Version: "1.2.0", Digest: employeeCapabilityDigest("56")}}}, nil
}
