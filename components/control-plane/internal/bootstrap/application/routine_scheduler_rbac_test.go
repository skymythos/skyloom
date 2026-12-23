package application

import (
	"errors"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// The routine reconciler writes six object kinds per routine with server-side
// apply and reads none of them back except the CronJob index. Its Role must not
// grant more than that: get/list on secrets in namespace fusion would expose
// every other component's credentials to one Agent Cowork feature.
//
// The expectation is derived from what internal/agents/routine/kubeapply.go
// actually calls:
//   - Apply           → PATCH (apply-patch) on a named object → create + patch
//   - DeleteGeneration→ DELETE on a named object               → delete
//   - DeleteRoutine   → DELETE on a collection by label        → deletecollection
//   - ListRoutineIDs  → GET on the CronJob collection by label → list (CronJob only)
var routineSchedulerVerbs = map[string][]string{
	"batch/cronjobs":                         {"create", "delete", "deletecollection", "list", "patch"},
	"batch/jobs":                             {"get"},
	"/configmaps":                            {"create", "delete", "deletecollection", "patch"},
	"/secrets":                               {"create", "delete", "deletecollection", "patch"},
	"/serviceaccounts":                       {"create", "delete", "deletecollection", "patch"},
	"rbac.authorization.k8s.io/roles":        {"create", "delete", "deletecollection", "patch"},
	"rbac.authorization.k8s.io/rolebindings": {"create", "delete", "deletecollection", "patch"},
}

// The Kubernetes sandbox adapters create task-private Secrets, GET by name for
// digest and ownership checks, and DELETE by name on seal and teardown.
// Lifecycle fencing also PATCHes operation-version annotations on Secrets and
// NetworkPolicies, guarded by resourceVersion. It does not list or watch them;
// list on Secrets in namespace fusion would expose other components' credentials.
//
// The expectation is derived from what the adapters actually call:
//   - components/sandbox/agent-sandbox/adapter.go   → post/verifyExisting/delete
//   - components/sandbox/agent-sandbox/lifecycle_fencing.go → claimLifecycleResourceOnce → GET + PATCH by name
var sandboxManagerVerbs = map[string][]string{
	"/pods":                             {"create", "delete", "get", "list", "patch"},
	"/services":                         {"create", "delete", "get", "list", "patch"},
	"/persistentvolumeclaims":           {"create", "delete", "get", "list", "patch"},
	"/secrets":                          {"create", "delete", "get", "patch"},
	"/configmaps":                       {"create", "get"},
	"agents.x-k8s.io/sandboxes":         {"create", "delete", "get", "list", "patch"},
	"networking.k8s.io/networkpolicies": {"create", "delete", "get", "patch"},
}

type rbacManifest struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Name      string `yaml:"name"`
		Namespace string `yaml:"namespace"`
	} `yaml:"metadata"`
	Rules []struct {
		APIGroups []string `yaml:"apiGroups"`
		Resources []string `yaml:"resources"`
		Verbs     []string `yaml:"verbs"`
	} `yaml:"rules"`
}

const helmChart = "../../../../../deploy/helm/fusion-harness"
const helmValues = helmChart + "/ci/test-values.yaml"

func TestRoutineSchedulerRoleGrantsOnlyTheVerbsTheReconcilerUses(t *testing.T) {
	t.Parallel()
	granted, err := grantedVerbs(renderHelmChart(t), "fusion-routine-scheduler")
	if err != nil {
		t.Fatal(err)
	}
	assertGrantedVerbs(t, granted, routineSchedulerVerbs)
}

func TestSandboxManagerRoleGrantsOnlyTheVerbsTheAdaptersUse(t *testing.T) {
	t.Parallel()
	granted, err := grantedVerbs(renderHelmChart(t), "fusion-sandbox-manager")
	if err != nil {
		t.Fatal(err)
	}
	assertGrantedVerbs(t, granted, sandboxManagerVerbs)
}

// TestRenderedHelmChartRetainsControlPlaneDeploymentBoundaries keeps the
// deployment contracts that previously lived in local and cloud YAML together
// at their single Helm authority. These assertions deliberately inspect the
// rendered chart, rather than template source, because values and helper
// branches determine what a cluster receives.
func TestRenderedHelmChartRetainsControlPlaneDeploymentBoundaries(t *testing.T) {
	t.Parallel()
	rendered := renderHelmChart(t)
	for _, required := range []string{
		// 开发机默认复用 images.runtime。
		"-development-environment-image=registry.example/fusion-runtime@sha256:",
		"-sandbox-gateway-proxy-upstream=http://fusion-sandbox-gateway.fusion.svc:8083",
		"name: fusion-ministack-data",
	} {
		if !strings.Contains(rendered, required) {
			t.Fatalf("rendered Helm chart is missing required deployment boundary %q", required)
		}
	}
	assertMinistackDataClaim(t, rendered)
	if strings.Contains(rendered, "-sandbox-node-host=") {
		t.Fatal("rendered Control Plane must not configure native SSH NodePorts")
	}
	if strings.Contains(rendered, "fusion-control-plane-data") {
		t.Fatal("rendered Control Plane must not mount a business-state PVC")
	}
}

// 检查实际卷引用，不把 Helm 对 claimName 的引号或排版当作部署边界。
func assertMinistackDataClaim(t *testing.T, rendered string) {
	t.Helper()
	for document := range strings.SplitSeq(rendered, "\n---\n") {
		var manifest struct {
			Kind     string `yaml:"kind"`
			Metadata struct {
				Name string `yaml:"name"`
			} `yaml:"metadata"`
			Spec struct {
				Template struct {
					Spec struct {
						Volumes []struct {
							Name  string `yaml:"name"`
							Claim struct {
								Name string `yaml:"claimName"`
							} `yaml:"persistentVolumeClaim"`
						} `yaml:"volumes"`
					} `yaml:"spec"`
				} `yaml:"template"`
			} `yaml:"spec"`
		}
		if err := yaml.Unmarshal([]byte(document), &manifest); err != nil {
			t.Fatal(err)
		}
		if manifest.Kind != "Deployment" || manifest.Metadata.Name != "fusion-ministack" {
			continue
		}
		for _, volume := range manifest.Spec.Template.Spec.Volumes {
			if volume.Name == "data" && volume.Claim.Name == "fusion-ministack-data" {
				return
			}
		}
		t.Fatal("Ministack Deployment does not mount its data PVC")
	}
	t.Fatal("Ministack Deployment is missing")
}

// renderHelmChart renders the real chart with its offline CI fixture. RBAC must
// be checked after Helm has resolved values and template branches; source YAML
// alone cannot prove the objects an operator will apply.
func renderHelmChart(t *testing.T) string {
	t.Helper()
	chart := filepath.Clean(helmChart)
	values := filepath.Clean(helmValues)
	result := exec.Command("helm", "template", "fusion", chart, "--namespace", "fusion", "--values", values)
	body, err := result.CombinedOutput()
	if err != nil {
		t.Fatalf("render %s: %v\n%s", chart, err, body)
	}
	return string(body)
}

// grantedVerbs collects the sorted verbs the named namespaced Role grants per
// apiGroup/resource pair, so a Role expectation reads as one flat map.
func grantedVerbs(rendered, role string) (map[string][]string, error) {
	granted, found := map[string][]string{}, false
	for _, document := range strings.Split(rendered, "\n---\n") {
		var value rbacManifest
		if yaml.Unmarshal([]byte(document), &value) != nil {
			continue
		}
		if value.Kind != "Role" || value.Metadata.Name != role {
			continue
		}
		found = true
		for _, rule := range value.Rules {
			for _, group := range rule.APIGroups {
				for _, resource := range rule.Resources {
					verbs := append([]string{}, rule.Verbs...)
					sort.Strings(verbs)
					granted[group+"/"+resource] = verbs
				}
			}
		}
	}
	if !found {
		return nil, errors.New("the " + role + " Role is missing from rendered Helm chart")
	}
	return granted, nil
}

func assertGrantedVerbs(t *testing.T, granted, want map[string][]string) {
	t.Helper()
	if len(granted) != len(want) {
		t.Fatalf("granted=%v want=%v", granted, want)
	}
	for key, expected := range want {
		if strings.Join(granted[key], ",") != strings.Join(expected, ",") {
			t.Fatalf("%s granted %v, want %v", key, granted[key], expected)
		}
	}
}
