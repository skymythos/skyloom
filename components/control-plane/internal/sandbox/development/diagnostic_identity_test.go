package developmentenvironment

import (
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	diagnostics "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/diagnostics"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/identity"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func TestDevelopmentDiagnosticIdentityUsesPrivateLeaseAndInternalPort(t *testing.T) {
	now := time.Now()
	provider := &personalFakeProvider{status: sandbox.Status{Phase: sandbox.PhaseRunning, Ready: true, PodIP: "10.0.0.8"}}
	service := newPersonalService(t, newMemoryPersonalEnvironmentRepository(), provider, &now)
	authority, err := diagnostics.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	broker := sandbox.NewMemorySecretLeaseBroker(func() time.Time { return now })
	service.diagnostics, service.secretLeases = authority, broker
	created, err := service.Create(t.Context(), iam.Principal{SubjectID: "user-a"}, CreateRequest{Name: "diagnostic-machine", IdleTimeoutMinutes: new(60)})
	if err != nil {
		t.Fatal(err)
	}
	if err := provider.created.Validate(); err != nil {
		t.Fatal(err)
	}
	expected := sandboxidentity.Identity{Kind: "development", ID: created.ID, Generation: 1}
	root, key, err := authority.Provision(expected)
	if err != nil {
		t.Fatal(err)
	}
	var gotIdentity sandboxidentity.Identity
	for _, env := range provider.created.Bootstrap.Runtime.Env {
		if env.Name == diagnostics.EnvBootstrapKey || strings.Contains(env.Value, "PRIVATE KEY") {
			t.Fatal("private diagnostic identity leaked to public env")
		}
		if env.Name == diagnostics.EnvIdentityJSON {
			if err = json.Unmarshal([]byte(env.Value), &gotIdentity); err != nil {
				t.Fatal(err)
			}
		}
		if env.Name == diagnostics.EnvRootPEM && env.Value != string(root) {
			t.Fatal("wrong trust root")
		}
	}
	if gotIdentity != expected {
		t.Fatalf("identity=%+v", gotIdentity)
	}
	found := false
	for _, lease := range provider.created.Bootstrap.SecretLeases {
		if !slices.Contains(lease.Bindings, diagnostics.EnvBootstrapKey) {
			continue
		}
		material, err := broker.Exchange(t.Context(), lease, lease.Audience)
		if err != nil {
			t.Fatal(err)
		}
		found = string(material[diagnostics.EnvBootstrapKey]) == hex.EncodeToString(key) && string(material[diagnostics.EnvRootPEM]) == string(root)
	}
	if !found {
		t.Fatal("bootstrap proof key not issued through one-time lease")
	}
	ports := provider.created.Bootstrap.AccessPorts
	if len(ports) != 3 || ports[2].Port != 17690 || ports[2].Exposure != sandbox.AccessInternal {
		t.Fatalf("ports=%+v", ports)
	}
}
