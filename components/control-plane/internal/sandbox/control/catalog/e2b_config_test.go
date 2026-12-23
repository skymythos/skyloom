package sandboxcatalog_test

import (
	"errors"
	"testing"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	sandboxcatalog "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/catalog"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/sandboxcatalogtest"
)

func TestHTTPSEndpointsAndE2BClusterConfigValidationAndNormalization(t *testing.T) {
	repository := sandboxcatalogtest.NewMemoryRepository()
	service, err := sandboxcatalog.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	if err = service.SetTokenKey([]byte("e2b-catalog-key")); err != nil {
		t.Fatal(err)
	}
	admin := identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}}
	e2bFeatures := []sandboxcatalog.Feature{{Name: "bootstrap", Version: 1}, {Name: "lifecycle", Version: 1}, {Name: "runner-access", Version: 1}}
	e2bDef := sandboxcatalog.ProviderDefinition{
		ID: "e2b", Name: "Standard E2B Sandbox", ProtocolVersions: []string{sandboxcatalog.ProtocolVersion},
		Features: e2bFeatures, ArtifactKinds: []sandboxcatalog.ArtifactKind{sandboxcatalog.ArtifactOCIImage}, Platforms: []string{"linux/arm64"},
	}
	if _, err = service.SaveDefinition(t.Context(), admin, sandboxcatalog.SaveDefinitionRequest{Definition: e2bDef}); err != nil {
		t.Fatal(err)
	}
	if _, err = service.SaveDefinition(t.Context(), admin, sandboxcatalog.SaveDefinitionRequest{Definition: fixtureDefinition()}); err != nil {
		t.Fatal(err)
	}

	baseE2B := sandboxcatalog.ProviderInstance{
		ID: "e2b-ext", Name: "Cube E2B Gateway", ProviderID: "e2b",
		Endpoint:         "http://cube-e2b.sandbox-system.svc.cluster.local:8080",
		ProtocolVersions: e2bDef.ProtocolVersions, Features: e2bFeatures,
		ArtifactKinds: e2bDef.ArtifactKinds, Platforms: e2bDef.Platforms,
		RunnerAccessModes: []sandboxcatalog.RunnerAccessMode{sandboxcatalog.RunnerAccessDirect},
		State:             sandboxcatalog.InstanceEnabled, Capacity: sandboxcatalog.CapacityAvailable,
		E2BConfig: &sandboxcatalog.E2BClusterConfig{
			SandboxDomain:                 " cube.local ",
			DataProxyAddr:                 " cube-gateway.sandbox-system.svc:7788 ",
			DataScheme:                    " HTTPS ",
			DefaultTemplate:               " fusion-cube-e2b ",
			SupportsPauseResume:           true,
			SupportsTemplateBuildV2:       true,
			SupportsEgressHeaderInjection: true,
			IsolationRuntime:              " kata ",
		},
	}
	saved, err := service.SaveInstance(t.Context(), admin, sandboxcatalog.SaveInstanceRequest{
		Instance: baseE2B, ConnectionToken: "e2b-tok-1",
	})
	if err != nil {
		t.Fatalf("SaveInstance(http e2b): %v", err)
	}
	if saved.E2BConfig == nil || saved.E2BConfig.SandboxDomain != "cube.local" ||
		saved.E2BConfig.DataProxyAddr != "cube-gateway.sandbox-system.svc:7788" ||
		saved.E2BConfig.DataScheme != "https" ||
		saved.E2BConfig.DefaultTemplate != "fusion-cube-e2b" ||
		saved.E2BConfig.IsolationRuntime != "kata" ||
		!saved.E2BConfig.SupportsPauseResume ||
		!saved.E2BConfig.SupportsTemplateBuildV2 ||
		!saved.E2BConfig.SupportsEgressHeaderInjection {
		t.Fatalf("normalized E2BConfig = %#v", saved.E2BConfig)
	}

	// Empty E2BClusterConfig normalizes to nil.
	emptyCfgInst := baseE2B
	emptyCfgInst.ID = "e2b-https"
	emptyCfgInst.Endpoint = "https://e2b.example.com"
	emptyCfgInst.E2BConfig = &sandboxcatalog.E2BClusterConfig{SandboxDomain: "  "}
	savedHTTPS, err := service.SaveInstance(t.Context(), admin, sandboxcatalog.SaveInstanceRequest{
		Instance: emptyCfgInst, ConnectionToken: "e2b-tok-2",
	})
	if err != nil {
		t.Fatalf("SaveInstance(https e2b): %v", err)
	}
	if savedHTTPS.E2BConfig != nil {
		t.Fatalf("expected blank E2BConfig normalized to nil, got %#v", savedHTTPS.E2BConfig)
	}

	// Invalid endpoints and invalid E2BConfig values must fail with ErrInvalid.
	for _, ep := range []string{"http://", "http://user@host:8080", "https://host/path?token=1", "http://host#frag"} {
		bad := baseE2B
		bad.ID = "e2b-bad-ep"
		bad.Endpoint = ep
		if _, err = service.SaveInstance(t.Context(), admin, sandboxcatalog.SaveInstanceRequest{Instance: bad, ConnectionToken: "tok"}); !errors.Is(err, sandboxcatalog.ErrInvalid) {
			t.Fatalf("endpoint %q expected ErrInvalid, got %v", ep, err)
		}
	}
	for _, cfg := range []*sandboxcatalog.E2BClusterConfig{
		{DataScheme: "ftp"},
		{SandboxDomain: "https://bad.local"},
		{DataProxyAddr: "proxy.local/path"},
		{DefaultTemplate: "bad template"},
		{IsolationRuntime: "bad runtime"},
	} {
		bad := baseE2B
		bad.ID = "e2b-bad-cfg"
		bad.E2BConfig = cfg
		if _, err = service.SaveInstance(t.Context(), admin, sandboxcatalog.SaveInstanceRequest{Instance: bad, ConnectionToken: "tok"}); !errors.Is(err, sandboxcatalog.ErrInvalid) {
			t.Fatalf("E2BConfig %#v expected ErrInvalid, got %v", cfg, err)
		}
	}

	// Non-e2b provider must not carry E2BConfig.
	nonE2B := fixtureInstance("non-e2b")
	nonE2B.E2BConfig = &sandboxcatalog.E2BClusterConfig{SandboxDomain: "bad.local"}
	if _, err = service.SaveInstance(t.Context(), admin, sandboxcatalog.SaveInstanceRequest{Instance: nonE2B}); !errors.Is(err, sandboxcatalog.ErrInvalid) {
		t.Fatalf("non-e2b with E2BConfig expected ErrInvalid, got %v", err)
	}
}
