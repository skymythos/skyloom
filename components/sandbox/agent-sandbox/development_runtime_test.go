package agentsandbox

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	source "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/source/v1"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func runtimeTestImage(hex string) string {
	return "registry.example/runner@sha256:" + strings.Repeat(hex, 64)
}

func newRuntimeProjectionFixture(t *testing.T) (*Adapter, *fencingAPI, sandbox.Handle) {
	t.Helper()
	a, api, handle, _ := newFencingFixture(t)
	container := func(name string) map[string]any {
		c := map[string]any{"name": name, "image": runtimeTestImage("a")}
		setRuntimeDefault(c)
		return c
	}
	object := api.objects[a.sandboxResourcePath(handle.Properties["sandbox"])]["spec"].(map[string]any)
	object["podTemplate"] = map[string]any{"spec": map[string]any{"containers": []any{container("runner")}, "initContainers": []any{container(source.InitContainerName), container("development-home-init")}}}
	return a, api, handle
}

// 镜像与 profile 必须通过同一次带 resourceVersion 的模板写入；重试只读回并复用 fence。
func TestDevelopmentUpgradeChangesImageAndProfileAtomically(t *testing.T) {
	a, api, handle := newRuntimeProjectionFixture(t)
	from, err := a.InspectDevelopmentRuntime(t.Context(), handle)
	if err != nil {
		t.Fatalf("from=%+v err=%v", from, err)
	}
	writes := 0
	api.before = func(method, path string, body map[string]any) {
		if method != http.MethodPatch {
			return
		}
		writes++
		raw, _ := json.Marshal(body)
		if !strings.Contains(string(raw), runtimeTestImage("b")) || body["metadata"].(map[string]any)["resourceVersion"] != from.ResourceVersion {
			t.Errorf("non-atomic patch: %s", raw)
		}
	}
	if err := a.UpgradeDevelopmentRuntime(t.Context(), handle, from, runtimeTestImage("b")); err != nil {
		t.Fatal(err)
	}
	if err := a.UpgradeDevelopmentRuntime(t.Context(), handle, from, runtimeTestImage("b")); err != nil {
		t.Fatal(err)
	}
	actual, err := a.InspectDevelopmentRuntime(t.Context(), handle)
	if err != nil || writes != 1 || actual.RunnerImage != runtimeTestImage("b") {
		t.Fatalf("actual=%+v writes=%d err=%v", actual, writes, err)
	}

}

func TestDevelopmentUpgradeRejectsMixedOrUnfencedProjection(t *testing.T) {
	for _, scenario := range []string{"image only", "foreign profile", "init profile", "duplicate runner", "source init image"} {
		t.Run(scenario, func(t *testing.T) {
			a, api, handle := newRuntimeProjectionFixture(t)
			from, err := a.InspectDevelopmentRuntime(t.Context(), handle)
			if err != nil {
				t.Fatal(err)
			}
			object := api.objects[a.sandboxResourcePath(handle.Properties["sandbox"])]
			spec := object["spec"].(map[string]any)["podTemplate"].(map[string]any)["spec"].(map[string]any)
			runner := spec["containers"].([]any)[0].(map[string]any)
			inits := spec["initContainers"].([]any)
			switch scenario {
			case "image only":
				runner["image"] = runtimeTestImage("b")
				for _, c := range inits {
					c.(map[string]any)["image"] = runtimeTestImage("b")
				}
			case "foreign profile":
				runner["securityContext"] = map[string]any{"seccompProfile": map[string]any{"type": "Unconfined"}}
			case "init profile":
				inits[0].(map[string]any)["securityContext"] = map[string]any{"seccompProfile": map[string]any{"type": "Unconfined"}}
			case "duplicate runner":
				spec["containers"] = []any{runner, runner}
			case "source init image":
				inits[0].(map[string]any)["image"] = runtimeTestImage("c")
			}
			before := api.mutationCount()
			if err := a.UpgradeDevelopmentRuntime(t.Context(), handle, from, runtimeTestImage("b")); err == nil {
				t.Fatal("unsafe projection accepted")
			}
			if api.mutationCount() != before {
				t.Fatal("rejected projection was mutated")
			}
		})
	}
}

func TestDevelopmentUpgradeCASFailureRetainsSourceProjection(t *testing.T) {
	a, api, handle := newRuntimeProjectionFixture(t)
	from, err := a.InspectDevelopmentRuntime(t.Context(), handle)
	if err != nil {
		t.Fatal(err)
	}
	writes := 0
	api.before = func(method, path string, _ map[string]any) {
		if method == http.MethodPatch {
			writes++
			api.objects[path]["metadata"].(map[string]any)["resourceVersion"] = "999"
		}
	}
	if err := a.UpgradeDevelopmentRuntime(t.Context(), handle, from, runtimeTestImage("b")); err == nil {
		t.Fatal("CAS failure accepted")
	}
	actual, err := a.InspectDevelopmentRuntime(t.Context(), handle)
	if err != nil || writes != 1 || actual.RunnerImage != from.RunnerImage {
		t.Fatalf("actual=%+v writes=%d err=%v", actual, writes, err)
	}
}

func TestDevelopmentInspectionRejectsUnsupportedSeccomp(t *testing.T) {
	a, api, handle := newRuntimeProjectionFixture(t)
	object := api.objects[a.sandboxResourcePath(handle.Properties["sandbox"])]
	runner := object["spec"].(map[string]any)["podTemplate"].(map[string]any)["spec"].(map[string]any)["containers"].([]any)[0].(map[string]any)
	runner["securityContext"] = map[string]any{"seccompProfile": map[string]any{"type": "Unconfined"}}
	if _, err := a.InspectDevelopmentRuntime(t.Context(), handle); err == nil {
		t.Fatal("Unconfined snapshot accepted")
	}
}

// API 已提交但响应超时，读回完整镜像/profile/fence 后才能返回成功。
func TestDevelopmentUpgradeConvergesAfterUncertainProfileWrite(t *testing.T) {
	a, api, handle := newRuntimeProjectionFixture(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPatch {
			api.serve(w, r)
			return
		}
		captured := httptest.NewRecorder()
		api.serve(captured, r)
		if captured.Code != http.StatusOK {
			t.Errorf("patch status=%d", captured.Code)
		}
		http.Error(w, "response uncertain", http.StatusGatewayTimeout)
	}))
	t.Cleanup(server.Close)
	a.apiURL, _ = url.Parse(server.URL)
	from, err := a.InspectDevelopmentRuntime(t.Context(), handle)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.UpgradeDevelopmentRuntime(t.Context(), handle, from, runtimeTestImage("b")); err != nil {
		t.Fatal(err)
	}
	result, err := a.InspectDevelopmentRuntime(t.Context(), handle)
	if err != nil || result.RunnerImage != runtimeTestImage("b") {
		t.Fatalf("result=%+v err=%v", result, err)
	}
}

func TestDevelopmentUpgradeMigratesLegacyIsolationWithCAS(t *testing.T) {
	a, api, handle := newRuntimeProjectionFixture(t)
	object := api.objects[a.sandboxResourcePath(handle.Properties["sandbox"])]
	runner := object["spec"].(map[string]any)["podTemplate"].(map[string]any)["spec"].(map[string]any)["containers"].([]any)[0].(map[string]any)
	legacy := "fusion/writer-" + strings.Repeat("a", 64) + ".json"
	runner["securityContext"] = map[string]any{"seccompProfile": map[string]any{"type": "Localhost", "localhostProfile": legacy}}
	from, err := a.InspectDevelopmentRuntime(t.Context(), handle)
	if err != nil || from.RuntimeIsolationRevision != "Localhost:"+legacy {
		t.Fatalf("from=%+v err=%v", from, err)
	}
	// 模拟旧升级日志反序列化后恢复同一 source 身份。
	old, err := json.Marshal(map[string]string{"writerSeccompProfile": legacy, "runnerImage": from.RunnerImage, "homeInitImage": from.HomeInitImage, "resourceUid": from.ResourceUID, "resourceVersion": from.ResourceVersion})
	if err != nil {
		t.Fatal(err)
	}
	var restored sandbox.DevelopmentRuntimeImages
	if err := json.Unmarshal(old, &restored); err != nil {
		t.Fatal(err)
	}
	from = restored
	stale := from
	stale.RuntimeIsolationRevision = "Localhost:fusion/writer-" + strings.Repeat("b", 64) + ".json"
	if err := a.UpgradeDevelopmentRuntime(t.Context(), handle, stale, from.RunnerImage); err == nil {
		t.Fatal("stale isolation snapshot accepted")
	}

	if err := a.UpgradeDevelopmentRuntime(t.Context(), handle, from, from.RunnerImage); err != nil {
		t.Fatal(err)
	}
	actual, err := a.InspectDevelopmentRuntime(t.Context(), handle)
	if err != nil || actual.RuntimeIsolationRevision != "RuntimeDefault" {
		t.Fatalf("actual=%+v err=%v", actual, err)
	}
}
