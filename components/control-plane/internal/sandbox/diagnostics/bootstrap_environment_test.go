package diagnostics

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/identity"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func TestBootstrapEnvironmentPassesCreationContract(t *testing.T) {
	service, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	environment, material, err := service.Bootstrap(sandboxidentity.Identity{Kind: "task", ID: "task-1", Generation: 2})
	if err != nil {
		t.Fatal(err)
	}
	plan := sandbox.BootstrapPlan{
		Runtime:    sandbox.RuntimePlan{Image: "registry.example/runner@sha256:" + strings.Repeat("a", 64), Env: environment},
		Repository: sandbox.RepositoryPlan{URL: "https://github.com/example/project.git", BaseBranch: "main", BaseRevision: strings.Repeat("a", 40)},
		Network:    sandbox.NetworkIntent{EgressPolicy: sandbox.EgressAllowAll},
		Readiness:  sandbox.Readiness{HTTPPath: "/healthz", Port: 8081, Timeout: time.Second},
	}
	if err := plan.Validate(); err != nil {
		t.Fatalf("bootstrap public environment rejected by creation contract: %v", err)
	}
	// 根证书仍必须被现有公共 Env 检测拒绝，不能靠放宽材料检测恢复创建。
	plan.Runtime.Env = append(plan.Runtime.Env, sandbox.EnvVar{Name: EnvRootPEM, Value: string(material[EnvRootPEM])})
	if err := plan.Validate(); err == nil || !strings.Contains(err.Error(), EnvRootPEM) {
		t.Fatalf("public root PEM should remain rejected: %v", err)
	}
}

func TestBootstrapSeparatesPublicEnvironmentFromSecretMaterial(t *testing.T) {
	service, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"development", "task", "automation"} {
		t.Run(kind, func(t *testing.T) {
			identity := sandboxidentity.Identity{Kind: kind, ID: "resource-1", Generation: 9}
			environment, material, err := service.Bootstrap(identity)
			if err != nil {
				t.Fatal(err)
			}
			if len(environment) != 1 || len(material) != 2 {
				t.Fatalf("environment=%d secrets=%d", len(environment), len(material))
			}
			root, rawKey, err := service.Provision(identity)
			if err != nil {
				t.Fatal(err)
			}
			decoded, err := hex.DecodeString(string(material[EnvBootstrapKey]))
			if err != nil || !bytes.Equal(decoded, rawKey) {
				t.Fatal("bootstrap secret does not match provisioned identity")
			}
			public := make(map[string]string)
			for _, value := range environment {
				public[value.Name] = value.Value
				if value.Name != EnvIdentityJSON || strings.Contains(value.Value, string(material[EnvBootstrapKey])) || strings.Contains(value.Value, "-----BEGIN") {
					t.Fatal("secret leaked into public environment")
				}
			}
			if !bytes.Equal(material[EnvRootPEM], root) {
				t.Fatal("root certificate missing from secret projection")
			}
			var fields map[string]json.RawMessage
			if json.Unmarshal([]byte(public[EnvIdentityJSON]), &fields) != nil || len(fields) != 3 {
				t.Fatal("invalid public identity JSON")
			}
			for _, field := range []string{"kind", "id", "generation"} {
				if _, ok := fields[field]; !ok {
					t.Fatalf("missing identity field %s", field)
				}
			}
			if _, err := sandboxidentity.NewRuntime(identity, material[EnvRootPEM], decoded); err != nil {
				t.Fatal(err)
			}
		})
	}
	if Port != 17690 || Path != A2APath {
		t.Fatal("incorrect public listener constants")
	}
	environment, material, err := service.Bootstrap(sandboxidentity.Identity{})
	if err == nil || environment != nil || material != nil {
		t.Fatal("invalid identity produced partial bootstrap material")
	}
}
