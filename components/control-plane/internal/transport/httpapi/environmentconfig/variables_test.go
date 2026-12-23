package environmentconfighttp

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	environmentconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	sandboxprofiletest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/sandboxprofiletest"
	binding "github.com/SkyMythos-ai/fusion-harness/contracts/valuebinding/v1"
)

func TestPersonalTypedVariableHTTPContract(t *testing.T) {
	service, err := environmentconfig.New(sandboxprofiletest.NewMemoryRepository(), cipher{}, authorizer{})
	if err != nil {
		t.Fatal(err)
	}
	handler := New(service)
	response := serve(t, handler, http.MethodGet, "personal-environment", "")
	if response.Code != 200 {
		t.Fatalf("personal get %d %s", response.Code, response.Body)
	}
	var envelope struct {
		Data environmentconfig.Environment `json:"data"`
	}
	if err = json.Unmarshal(response.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	id := envelope.Data.ID
	if id != "personal:admin" || envelope.Data.Scope != "personal" {
		t.Fatalf("environment %+v", envelope.Data)
	}
	command := `{"environmentId":"` + id + `","key":"SECRET","binding":{"kind":"literal","value":"do-not-echo"},"secret":true,"expectedRevision":0}`
	response = serve(t, handler, http.MethodPost, "variables/save", command)
	if response.Code != 200 || strings.Contains(response.Body.String(), "do-not-echo") {
		t.Fatalf("save %d %s", response.Code, response.Body)
	}
	response = serve(t, handler, http.MethodPost, "variables/save", command)
	if response.Code != 409 {
		t.Fatalf("CAS %d %s", response.Code, response.Body)
	}
	command = `{"environmentId":"` + id + `","key":"ALIAS","binding":{"kind":"envRef","key":"SECRET"},"secret":false,"expectedRevision":0}`
	response = serve(t, handler, http.MethodPost, "variables/save", command)
	if response.Code != 400 {
		t.Fatalf("alias %d %s", response.Code, response.Body)
	}
	command = `{"environmentId":"` + id + `","key":"ALIAS","binding":{"kind":"literal","value":"env.SECRET"},"secret":false,"expectedRevision":0}`
	response = serve(t, handler, http.MethodPost, "variables/save", command)
	if response.Code != 200 || !strings.Contains(response.Body.String(), `"value":"env.SECRET"`) {
		t.Fatalf("literal text %d %s", response.Code, response.Body)
	}
	response = serve(t, handler, http.MethodGet, "variables?environmentId="+id, "")
	if response.Code != 200 || strings.Contains(response.Body.String(), "do-not-echo") || strings.Contains(response.Body.String(), `"kind":"envRef"`) {
		t.Fatalf("list %d %s", response.Code, response.Body)
	}
	response = serve(t, handler, http.MethodPost, "variables/save", `{"environmentId":"`+id+`","key":"SECRET","binding":{"kind":"envRef","key":"ALIAS"},"secret":false,"expectedRevision":1}`)
	if response.Code != 400 {
		t.Fatalf("reference replacement %d %s", response.Code, response.Body)
	}
	response = serve(t, handler, http.MethodPost, "variables/delete", `{"environmentId":"`+id+`","key":"SECRET","expectedRevision":1}`)
	if response.Code != 200 {
		t.Fatalf("delete %d %s", response.Code, response.Body)
	}
	response = serve(t, handler, http.MethodGet, "variables?environmentId="+id, "")
	if response.Code != 200 || !strings.Contains(response.Body.String(), `"value":"env.SECRET"`) {
		t.Fatalf("missing list %d %s", response.Code, response.Body)
	}
	response = serve(t, handler, http.MethodPost, "variables/save", `{"environmentId":"`+id+`","key":"INVALID-KEY","binding":{"kind":"literal","value":"x"},"secret":false,"expectedRevision":0}`)
	if response.Code != 400 {
		t.Fatalf("invalid key %d", response.Code)
	}
}

func TestEnvironmentVariableHTTPRejectsReferenceWritesInAllScopes(t *testing.T) {
	service, err := environmentconfig.New(sandboxprofiletest.NewMemoryRepository(), cipher{}, authorizer{})
	if err != nil {
		t.Fatal(err)
	}
	personal, err := service.PersonalEnvironment(t.Context(), principal())
	if err != nil {
		t.Fatal(err)
	}
	workspace, err := service.SaveEnvironment(t.Context(), principal(), environmentconfig.SaveEnvironmentRequest{Environment: environmentconfig.Environment{Name: "Workspace", WorkspaceID: "team"}})
	if err != nil {
		t.Fatal(err)
	}
	handler := New(service)
	for _, id := range []string{"default", personal.ID, workspace.ID} {
		t.Run(id, func(t *testing.T) {
			value := "env.UNDEFINED"
			request := environmentconfig.SaveVariableRequest{EnvironmentID: id, Key: "KEY", Binding: binding.Value{Kind: "literal", Value: &value}}
			body, _ := json.Marshal(request)
			response := serve(t, handler, http.MethodPost, "variables/save", string(body))
			if response.Code != http.StatusOK {
				t.Fatalf("literal save %d %s", response.Code, response.Body)
			}
			for _, key := range []string{"ALIAS", "KEY"} {
				request.Key, request.Binding = key, binding.Value{Kind: "envRef", Key: "KEY"}
				if key == "KEY" {
					request.ExpectedRevision = 1
				}
				body, _ = json.Marshal(request)
				response = serve(t, handler, http.MethodPost, "variables/save", string(body))
				if response.Code != http.StatusBadRequest {
					t.Fatalf("reference %s accepted: %d %s", key, response.Code, response.Body)
				}
			}
			response = serve(t, handler, http.MethodGet, "variables?environmentId="+id, "")
			var result struct {
				Data []environmentconfig.Variable `json:"data"`
			}
			if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil || response.Code != http.StatusOK || len(result.Data) != 1 || result.Data[0].Binding.Value == nil || *result.Data[0].Binding.Value != value || result.Data[0].Revision != 1 {
				t.Fatalf("rejected write changed current value: %d %s %v", response.Code, response.Body, err)
			}
		})
	}
}
