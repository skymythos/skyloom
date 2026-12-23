package environmentconfighttp

import (
	"encoding/json"
	"net/http"
	"testing"

	environmentconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	sandboxprofiletest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/sandboxprofiletest"
	api "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/generated"
)

func TestGeneratedEnvironmentDTOsRoundTripThroughRealHTTPService(t *testing.T) {
	service, err := environmentconfig.New(sandboxprofiletest.NewMemoryRepository(), cipher{}, authorizer{})
	if err != nil {
		t.Fatal(err)
	}
	handler := New(service)
	personal := serve(t, handler, "GET", "personal-environment", "")
	var environmentResponse api.Envelope
	if err = json.Unmarshal(personal.Body.Bytes(), &environmentResponse); err != nil || personal.Code != 200 {
		t.Fatal(personal.Code, err)
	}
	environment, err := environmentResponse.Data.AsEnvironment()
	if err != nil || environment.Scope == nil || *environment.Scope != api.EnvironmentScopePersonal || !environment.Scope.Valid() {
		t.Fatal(environment, err)
	}
	secret := "private-token"
	save := api.VariableSaveRequest{EnvironmentId: environment.Id, Key: "TOKEN", Secret: true}
	save.Binding.Kind = api.VariableSaveRequestBindingKindLiteral
	save.Binding.Value = &secret
	encoded, err := json.Marshal(save)
	if err != nil {
		t.Fatal(err)
	}
	saved := serve(t, handler, "POST", "variables/save", string(encoded))
	var response api.Envelope
	if err = json.Unmarshal(saved.Body.Bytes(), &response); err != nil || saved.Code != 200 {
		t.Fatal(saved.Code, err)
	}
	variable, err := response.Data.AsVariable()
	if err != nil || variable.Binding.Value != nil || variable.Key != "TOKEN" || variable.Revision != 1 || !variable.Resolution.Status.Valid() {
		t.Fatal(variable, err)
	}
	// Generated save DTO uses the omitted read value as an intentional keep, not a blank overwrite.
	save.Binding.Value, save.ExpectedRevision = variable.Binding.Value, variable.Revision
	encoded, _ = json.Marshal(save)
	if kept := serve(t, handler, "POST", "variables/save", string(encoded)); kept.Code != 200 {
		t.Fatal(kept.Code, kept.Body)
	}
	params := api.EnvironmentConfigVariableListParams{EnvironmentId: environment.Id}
	listed := serve(t, handler, "GET", "variables?environmentId="+params.EnvironmentId, "")
	var collection api.ListEnvelope
	if err = json.Unmarshal(listed.Body.Bytes(), &collection); err != nil || listed.Code != 200 || len(collection.Data) != 1 {
		t.Fatal(listed.Code, err)
	}
	variable, err = collection.Data[0].AsVariable()
	if err != nil || variable.Binding.Value != nil || variable.Revision != 2 {
		t.Fatal(variable, err)
	}
	deletion := api.VariableDeleteRequest{EnvironmentId: environment.Id, Key: variable.Key, ExpectedRevision: variable.Revision}
	encoded, _ = json.Marshal(deletion)
	deleted := serve(t, handler, "POST", "variables/delete", string(encoded))
	if err = json.Unmarshal(deleted.Body.Bytes(), &response); err != nil || deleted.Code != 200 {
		t.Fatal(deleted.Code, err)
	}
	acknowledgement, err := response.Data.AsVariableDeleted()
	if err != nil || acknowledgement.Key != "TOKEN" {
		t.Fatal(acknowledgement, err)
	}
	if retried := serve(t, handler, "POST", "variables/delete", string(encoded)); retried.Code != 404 {
		t.Fatal(retried.Code)
	}
}

func TestGeneratedBindingsRejectInvalidHTTPKindsAndMethods(t *testing.T) {
	service, _ := environmentconfig.New(sandboxprofiletest.NewMemoryRepository(), cipher{}, authorizer{})
	handler := New(service)
	personal, err := service.PersonalEnvironment(t.Context(), principal())
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []api.VariableSaveRequestBindingKind{"envRef", "unknown"} {
		invalid := api.VariableSaveRequest{EnvironmentId: personal.ID, Key: "TOKEN"}
		invalid.Binding.Kind = kind
		if invalid.Binding.Kind.Valid() {
			t.Fatal("SDK allowed an unsupported variable value source", kind)
		}
		body, _ := json.Marshal(invalid)
		if response := serve(t, handler, "POST", "variables/save", string(body)); response.Code != 400 {
			t.Fatal(response.Code)
		}
	}
	for _, sample := range []struct {
		method, path string
		status       int
	}{
		{"POST", "personal-environment", 405}, {"POST", "variables?environmentId=" + personal.ID, 405},
		{"GET", "variables/save", 405}, {"GET", "variables/delete", 405}, {"GET", "variables", 400},
		{"GET", "variables?environmentId=" + personal.ID + "&unknown=true", 400},
	} {
		if response := serve(t, handler, sample.method, sample.path, ""); response.Code != sample.status {
			t.Fatal(sample, response.Code)
		}
	}
}

func TestGeneratedEnvironmentScopeCommandsMatchServerOwnership(t *testing.T) {
	service, _ := environmentconfig.New(sandboxprofiletest.NewMemoryRepository(), cipher{}, authorizer{})
	handler := New(service)
	for _, scope := range []api.EnvironmentSaveRequestEnvironmentScope{api.EnvironmentSaveRequestEnvironmentScopePersonal, api.EnvironmentSaveRequestEnvironmentScopeWorkspace, api.EnvironmentSaveRequestEnvironmentScopePlatform} {
		if !scope.Valid() {
			t.Fatal(scope)
		}
		// HTTP request ownership is decoded separately from the response's derived scope.
		body, _ := json.Marshal(map[string]any{"environment": map[string]any{"scope": scope, "name": string(scope), "workspaceId": map[bool]string{true: "w", false: ""}[scope == api.EnvironmentSaveRequestEnvironmentScopeWorkspace]}, "expectedRevision": 0})
		response := serve(t, handler, http.MethodPost, "environments/save", string(body))
		var envelope api.Envelope
		if err := json.Unmarshal(response.Body.Bytes(), &envelope); err != nil || response.Code != 200 {
			t.Fatal(response.Code, err)
		}
		environment, err := envelope.Data.AsEnvironment()
		if err != nil || environment.Scope == nil || !environment.Scope.Valid() || string(*environment.Scope) != string(scope) {
			t.Fatal(environment, err)
		}
	}
	if api.EnvironmentSaveRequestEnvironmentScope("unknown").Valid() {
		t.Fatal("SDK cannot detect an unsupported scope")
	}
}
