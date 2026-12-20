package capabilityhttp

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	assetlibrarytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/assetlibrarytest"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/workflow"
)

func marketplaceEmployeeGuard() *workflow.Handler {
	return workflow.New(workflow.Services{Employees: func(_ context.Context, _ iam.Principal, _ string, id string) error {
		if id != "own" {
			return authz.ErrForbidden
		}
		return nil
	}})
}
func templateAssignmentContent(kind assetlibrary.Kind, source string) json.RawMessage {
	spec := map[string]any{"title": "Template", "model": "task-default", "prompt": "Inline", "unitGate": "manual", "timeout": "10m", "skills": []string{}, "mcp": []string{}, "subagents": []any{}, "allowSubagents": false}
	switch source {
	case "mixed":
		spec["employee"] = map[string]string{"id": "own"}
	case "foreign", "own":
		spec["employee"] = map[string]string{"id": source}
		spec["model"], spec["prompt"] = "", ""
	}
	document := map[string]any{"apiVersion": "fusion.io/v1alpha1", "kind": "WorkNode", "metadata": map[string]string{"name": "template-probe", "version": "0.1.0"}, "spec": spec}
	if kind == assetlibrary.KindFlow {
		node := map[string]any{"id": "step", "title": "Step", "kind": "generated", "model": spec["model"], "prompt": spec["prompt"], "outputs": []string{"result"}}
		if employee, ok := spec["employee"]; ok {
			node["employee"] = employee
		}
		document["kind"], document["spec"] = "Flow", map[string]any{"title": "Template", "worknodes": []any{node}}
	}
	raw, _ := json.Marshal(document)
	return raw
}

func generatedTaskContent(kind assetlibrary.Kind) json.RawMessage {
	if kind == assetlibrary.KindFlow {
		return json.RawMessage(`{"schemaVersion":1,"source":"generated","taskId":"task-1","explanation":"Build","worknodes":[{"id":"build","title":"Build","kind":"generated","model":"task-default","prompt":"Build","outputs":["result"]}]}`)
	}
	return json.RawMessage(`{"schemaVersion":1,"source":"generated","taskId":"task-1","flowName":"template-probe","id":"build","title":"Build","kind":"generated","model":"task-default","prompt":"Build","outputs":["result"]}`)
}

func TestMarketplaceTemplateCreateAllowsDirectOrAuthorizedEmployee(t *testing.T) {
	for _, kind := range []assetlibrary.Kind{assetlibrary.KindWorkNode, assetlibrary.KindFlow} {
		for _, source := range []string{"task snapshot", "mixed", "inline", "foreign", "own"} {
			t.Run(string(kind)+"/"+source, func(t *testing.T) {
				service, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
				handler := New(Config{Marketplace: service, TemplateAssignments: marketplaceEmployeeGuard()})
				content := templateAssignmentContent(kind, source)
				if source == "task snapshot" {
					content = generatedTaskContent(kind)
				}
				body, _ := json.Marshal(marketplaceCreateRequest{Kind: kind, Name: "template-probe", DisplayName: "Template", Scope: assetlibrary.ScopeWorkspace, WorkspaceID: "workspace-a", Content: content})
				result := serveCapability(handler, http.MethodPost, "/api/v1/marketplace/asset-create", string(body), marketplaceCreatePrincipal(iam.PlatformRoleMember, iam.WorkspaceMember), "create-template")
				status, code := http.StatusCreated, "ok"
				switch source {
				case "task snapshot", "mixed":
					status, code = http.StatusBadRequest, "http.invalid_request"
				case "foreign":
					status, code = http.StatusForbidden, "auth.forbidden"
				}
				envelope := assertCapabilityEnvelope(t, result, status, code)
				if status != http.StatusCreated {
					return
				}
				asset := envelope.Data.(map[string]any)
				if asset["scope"] != "workspace" || asset["maintenanceWorkspaceId"] != "workspace-a" || asset["latestVersion"] != "0.0.0-save.1" {
					t.Fatalf("template was not saved as a workspace snapshot: %#v", asset)
				}
			})
		}
	}
}

func TestMarketplaceTemplateDirectConfigurationCanBeEditedCopiedAndRejectsMixed(t *testing.T) {
	for _, kind := range []assetlibrary.Kind{assetlibrary.KindWorkNode, assetlibrary.KindFlow} {
		t.Run(string(kind), func(t *testing.T) {
			service, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
			owner := marketplaceCreatePrincipal(iam.PlatformRoleMember, iam.WorkspaceMember)
			original := templateAssignmentContent(kind, "inline")
			created, err := service.Create(t.Context(), owner, assetlibrary.CreateRequest{SaveCurrent: true, Kind: kind, Name: "template-probe", DisplayName: "Template", Scope: assetlibrary.ScopeWorkspace, WorkspaceID: "workspace-a", Content: original})
			if err != nil {
				t.Fatal(err)
			}
			handler := New(Config{Marketplace: service, TemplateAssignments: marketplaceEmployeeGuard()})
			save := func(content json.RawMessage, revision uint64) int {
				body, _ := json.Marshal(marketplaceSaveRequest{AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, Content: content, ExpectedRevision: revision})
				result := serveCapability(handler, http.MethodPost, "/api/v1/marketplace/asset-save-draft", string(body), owner, "save-template")
				return result.Code
			}
			changedTitle := json.RawMessage(strings.Replace(string(original), `"title":"Template"`, `"title":"Updated title"`, 1))
			if status := save(changedTitle, created.Revision); status != 200 {
				t.Fatalf("direct title update failed: %d", status)
			}
			changedPrompt := json.RawMessage(strings.Replace(string(changedTitle), `"Inline"`, `"Updated prompt"`, 1))
			if status := save(changedPrompt, created.Revision+1); status != 200 {
				t.Fatalf("direct prompt update failed: %d", status)
			}
			mixed := templateAssignmentContent(kind, "mixed")
			if status := save(mixed, created.Revision+2); status != 400 {
				t.Fatalf("mixed employee + inline draft accepted: %d", status)
			}
			body, _ := json.Marshal(marketplaceCreateRequest{Kind: kind, Name: "copy", DisplayName: "Copy", Scope: assetlibrary.ScopeWorkspace, WorkspaceID: "workspace-a", Content: original})
			assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, "/api/v1/marketplace/asset-create", string(body), owner, "copy-template"), http.StatusCreated, "ok")
			loaded, err := service.Get(t.Context(), owner, created.ID)
			if err != nil || !strings.Contains(string(loaded.Draft.Content), "Updated prompt") {
				t.Fatalf("direct prompt update not preserved or mixed write leaked: err=%v draft=%s", err, string(loaded.Draft.Content))
			}
		})
	}
}

func TestMarketplaceTemplatePublishAndPromoteRevalidateEmployee(t *testing.T) {
	service, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	owner := marketplaceCreatePrincipal(iam.PlatformRoleMember, iam.WorkspaceMember)
	value, err := service.Create(t.Context(), owner, assetlibrary.CreateRequest{SaveCurrent: true, Kind: assetlibrary.KindWorkNode, Name: "template-probe", DisplayName: "Template", Scope: assetlibrary.ScopeWorkspace, WorkspaceID: "workspace-a", Content: templateAssignmentContent(assetlibrary.KindWorkNode, "foreign")})
	if err != nil {
		t.Fatal(err)
	}
	handler := New(Config{Marketplace: service, TemplateAssignments: marketplaceEmployeeGuard()})
	for _, action := range []string{"asset-publish", "asset-promote"} {
		var request any = assetlibrary.PublishRequest{AssetID: value.ID, Scope: assetlibrary.ScopeWorkspace, Version: "0.1.0", Notes: "Release", ExpectedRevision: value.Revision}
		if action == "asset-promote" {
			request = assetlibrary.PromoteRequest{AssetID: value.ID, FromScope: assetlibrary.ScopeWorkspace, TargetScope: assetlibrary.ScopePublic, Version: "0.1.0", Notes: "Release", ExpectedRevision: value.Revision}
		}
		body, _ := json.Marshal(request)
		method := handler.marketplacePublish
		if action == "asset-promote" {
			method = handler.marketplacePromote
		}
		// Both commands must revalidate the existing employee before publishing.
		result := serveCapability(http.HandlerFunc(method), http.MethodPost, "/", string(body), owner, "publish-template")
		if result.Code != 403 {
			t.Fatalf("%s bypassed Employee revalidation: %d %s", action, result.Code, result.Body.String())
		}
	}
}

func TestMarketplaceWorkNodeRejectsUnsupportedOutputsWithTemplateContractInfo(t *testing.T) {
	service, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	handler := New(Config{Marketplace: service, TemplateAssignments: marketplaceEmployeeGuard()})
	content := json.RawMessage(`{"apiVersion":"fusion.io/v1alpha1","kind":"WorkNode","metadata":{"name":"bad-outputs"},"spec":{"title":"Bad Outputs","model":"task-default","prompt":"Run","unitGate":"manual","outputs":["result"]}}`)
	body, _ := json.Marshal(marketplaceCreateRequest{Kind: assetlibrary.KindWorkNode, Name: "bad-outputs", DisplayName: "Bad Outputs", Content: content, Scope: assetlibrary.ScopeWorkspace, WorkspaceID: "workspace-a"})
	result := serveCapability(handler, http.MethodPost, "/api/v1/marketplace/asset-create", string(body), marketplaceCreatePrincipal(iam.PlatformRoleMember, iam.WorkspaceMember), "bad-outputs")
	assertCapabilityEnvelope(t, result, http.StatusBadRequest, "http.invalid_request")
	if !strings.Contains(result.Body.String(), "WorkNode or Flow contract") {
		t.Fatalf("expected helpful template contract fault info, got: %s", result.Body.String())
	}
}
