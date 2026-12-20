package sandbox

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestBootstrapPlanValidateKeepsBootstrapImmutableAndSecretFree(t *testing.T) {
	digest := "sha256:" + strings.Repeat("a", 64)
	plan := BootstrapPlan{
		Runtime: RuntimePlan{
			Image: "registry.example/fusion/runner@" + digest,
			Env:   []EnvVar{{Name: "LOG_LEVEL", Value: "info"}},
		},
		Repository: RepositoryPlan{URL: "https://github.com/SkyMythos-ai/fusion-harness.git", BaseBranch: "main", BaseRevision: strings.Repeat("a", 40)},
		Files:      []VerifiedFile{{Path: "/workspace/bootstrap/runtime.json", Digest: digest, SizeBytes: 42, SourceRef: "content://runtime", Mode: 0o600}},
		SecretLeases: []SecretLeaseRef{{
			LeaseID: "lease_opaque", Audience: "runner:sandbox-42",
			ExpiresAt: time.Date(2026, 8, 12, 12, 1, 0, 0, time.UTC), OneTime: true,
		}},
		Network:   NetworkIntent{EgressPolicy: EgressAllowList, AllowedHosts: []string{"github.com:443", "control-plane.fusion.svc:8080"}},
		Readiness: Readiness{HTTPPath: "/healthz", Port: 8081, Timeout: 30 * time.Second},
	}
	if err := plan.Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	payload, err := json.Marshal(plan)
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	if strings.Contains(string(payload), "not-logged") || strings.Contains(string(payload), `"value":"lease_opaque"`) {
		t.Fatalf("bootstrap plan exposed secret material: %s", payload)
	}

	tests := []struct {
		name   string
		mutate func(*BootstrapPlan)
		want   string
	}{
		{"floating image", func(plan *BootstrapPlan) { plan.Runtime.Image = "registry.example/fusion/runner:latest" }, "pinned"},
		{"plaintext token", func(plan *BootstrapPlan) { plan.Runtime.Env = []EnvVar{{Name: "API_TOKEN", Value: "not-logged"}} }, "lease"},
		{"repository credentials", func(plan *BootstrapPlan) {
			plan.Repository.URL = "https://user:password@github.com/SkyMythos-ai/fusion-harness.git"
		}, "credential-free HTTPS"},
		{"missing branch", func(plan *BootstrapPlan) { plan.Repository.BaseBranch = "" }, "named base branch"},
		{"HEAD is not a branch", func(plan *BootstrapPlan) { plan.Repository.BaseBranch = "HEAD" }, "named base branch"},
		{"commit is not a branch", func(plan *BootstrapPlan) { plan.Repository.BaseBranch = strings.Repeat("a", 40) }, "named base branch"},
		{"relative file", func(plan *BootstrapPlan) { plan.Files[0].Path = "runtime.json" }, "absolute clean path"},
		{"invalid digest", func(plan *BootstrapPlan) { plan.Files[0].Digest = "sha256:abc" }, "sha256"},
		{"missing lease audience", func(plan *BootstrapPlan) { plan.SecretLeases[0].Audience = "" }, "audience"},
		{"allow list without hosts", func(plan *BootstrapPlan) { plan.Network.AllowedHosts = nil }, "allowed host"},
		{"invalid readiness", func(plan *BootstrapPlan) { plan.Readiness.HTTPPath = "healthz" }, "readiness"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			candidate := plan
			candidate.Runtime.Env = append([]EnvVar(nil), plan.Runtime.Env...)
			candidate.Files = append([]VerifiedFile(nil), plan.Files...)
			candidate.SecretLeases = append([]SecretLeaseRef(nil), plan.SecretLeases...)
			candidate.Network.AllowedHosts = append([]string(nil), plan.Network.AllowedHosts...)
			test.mutate(&candidate)
			if err := candidate.Validate(); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("Validate() error = %v, want %q", err, test.want)
			}
		})
	}
}

func TestBootstrapPlanAllowsReadinessEndpointToBeAManagedAccessPort(t *testing.T) {
	plan := BootstrapPlan{
		Runtime:     RuntimePlan{Image: "registry.example/fusion/runner@sha256:" + strings.Repeat("a", 64)},
		Repository:  RepositoryPlan{URL: "https://github.com/SkyMythos-ai/fusion-harness.git", BaseBranch: "main", BaseRevision: strings.Repeat("b", 40)},
		Network:     NetworkIntent{EgressPolicy: EgressDenyAll},
		Readiness:   Readiness{HTTPPath: "/healthz", Port: 8081, Timeout: 30 * time.Second},
		AccessPorts: []AccessPort{{Name: "workspace-api", Port: 8081, Exposure: AccessInternal}},
	}
	if err := plan.Validate(); err != nil {
		t.Fatalf("managed readiness access Validate() error = %v", err)
	}
	plan.AccessPorts = append(plan.AccessPorts, AccessPort{Name: "duplicate", Port: 8081, Exposure: AccessInternal})
	if err := plan.Validate(); err == nil || !strings.Contains(err.Error(), "duplicate access port 8081") {
		t.Fatalf("duplicate access Validate() error = %v", err)
	}
}

func TestNetworkIntentAllowsDirectEgressWithoutHosts(t *testing.T) {
	if err := (NetworkIntent{EgressPolicy: EgressAllowAll}).Validate(); err != nil {
		t.Fatalf("allow-all network intent Validate() error = %v", err)
	}
	if err := (NetworkIntent{EgressPolicy: EgressAllowAll, AllowedHosts: []string{"github.com:443"}}).Validate(); err == nil || !strings.Contains(err.Error(), "allow-all") {
		t.Fatalf("allow-all network intent with hosts Validate() error = %v", err)
	}
}

func TestLooksLikeSecretValueDistinguishesPricingJSONFromJWT(t *testing.T) {
	pricing := `{"releaseId":"local-fixture@4/claude-multi","currency":"USD","unit":"USD/1M tokens","prices":{"inputUsdPerMillion":3,"outputUsdPerMillion":15,"cacheReadUsdPerMillion":0.3,"cacheWriteUsdPerMillion":3.75}}`
	if looksLikeSecretValue(pricing) {
		t.Fatal("pricing JSON with two decimal points was classified as credential material")
	}

	jwt := strings.Repeat("a", 30) + "." + strings.Repeat("b", 30) + "." + strings.Repeat("c", 30)
	if !looksLikeSecretValue(jwt) {
		t.Fatal("three-segment base64url token was not classified as credential material")
	}
}

func TestRunnerAccessValidateSeparatesDirectAndRelayRoutes(t *testing.T) {
	direct := RunnerAccess{Mode: RunnerAccessDirect, Endpoint: "http://10.244.2.37:8081", WebEndpoint: "http://10.244.2.37:8082", Generation: 1}
	if err := direct.Validate(); err != nil {
		t.Fatalf("direct Validate() error = %v", err)
	}
	relay := RunnerAccess{Mode: RunnerAccessRelay, Endpoint: "https://control-plane.example/internal/runners", RouteID: "route_task-42", Generation: 2}
	if err := relay.Validate(); err != nil {
		t.Fatalf("relay Validate() error = %v", err)
	}

	tests := []struct {
		name   string
		access RunnerAccess
		want   string
	}{
		{"unknown mode", RunnerAccess{Mode: "tunnel", Endpoint: direct.Endpoint, Generation: 1}, "mode"},
		{"credential endpoint", RunnerAccess{Mode: RunnerAccessDirect, Endpoint: "http://token@runner.example:8081", Generation: 1}, "credential-free"},
		{"credential web endpoint", RunnerAccess{Mode: RunnerAccessDirect, Endpoint: direct.Endpoint, WebEndpoint: "http://token@runner.example:8082", Generation: 1}, "web endpoint"},
		{"direct route", RunnerAccess{Mode: RunnerAccessDirect, Endpoint: direct.Endpoint, RouteID: "route", Generation: 1}, "direct"},
		{"missing relay route", RunnerAccess{Mode: RunnerAccessRelay, Endpoint: relay.Endpoint, Generation: 1}, "route ID"},
		{"zero generation", RunnerAccess{Mode: RunnerAccessRelay, Endpoint: relay.Endpoint, RouteID: "route", Generation: 0}, "generation"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if err := test.access.Validate(); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("Validate() error = %v, want %q", err, test.want)
			}
		})
	}
}

func TestSandboxSpecDigestIsStableForEquivalentProviderNeutralInput(t *testing.T) {
	plan := validBootstrapPlan()
	spec := SandboxSpec{
		InstallationID:  "fusion-local",
		SandboxID:       "sandbox-42",
		TaskID:          "task-42",
		WorkspaceID:     "payments",
		RuntimeRevision: 7,
		TemplateRef:     "fusion-runner-v1",
		Resources: ResourceRequirements{
			Requests: map[string]string{"memory": "1Gi", "cpu": "500m"},
			Limits:   map[string]string{"memory": "4Gi", "cpu": "2"},
		},
		Bootstrap:        plan,
		RequiredFeatures: []Feature{FeatureLifecycle, FeatureBootstrap, FeatureRunnerAccess, FeatureSecretLease},
	}
	first, err := spec.SpecDigest()
	if err != nil {
		t.Fatalf("SpecDigest() error = %v", err)
	}
	if !strings.HasPrefix(string(first), "sha256:") || len(first) != len("sha256:")+64 {
		t.Fatalf("SpecDigest() = %q", first)
	}

	equivalent := spec
	equivalent.RequiredFeatures = []Feature{FeatureSecretLease, FeatureRunnerAccess, FeatureBootstrap, FeatureLifecycle}
	equivalent.Bootstrap.Files = []VerifiedFile{plan.Files[1], plan.Files[0]}
	equivalent.Bootstrap.SecretLeases = []SecretLeaseRef{plan.SecretLeases[1], plan.SecretLeases[0]}
	equivalent.Bootstrap.Network.AllowedHosts = []string{plan.Network.AllowedHosts[1], plan.Network.AllowedHosts[0]}
	second, err := equivalent.SpecDigest()
	if err != nil {
		t.Fatalf("equivalent SpecDigest() error = %v", err)
	}
	if second != first {
		t.Fatalf("equivalent digest = %q, want %q", second, first)
	}

	changed := spec
	changed.RuntimeRevision++
	third, err := changed.SpecDigest()
	if err != nil {
		t.Fatalf("changed SpecDigest() error = %v", err)
	}
	if third == first {
		t.Fatalf("changed digest = %q, want a new digest", third)
	}
}

func TestSandboxSpecValidateRejectsUnfencedOrAmbiguousInput(t *testing.T) {
	valid := SandboxSpec{
		InstallationID: "fusion-local", SandboxID: "sandbox-42", TaskID: "task-42", WorkspaceID: "payments",
		RuntimeRevision: 7, TemplateRef: "fusion-runner-v1", Bootstrap: validBootstrapPlan(),
		RequiredFeatures: []Feature{FeatureLifecycle, FeatureBootstrap},
	}
	tests := []struct {
		name   string
		mutate func(*SandboxSpec)
		want   string
	}{
		{"missing installation", func(spec *SandboxSpec) { spec.InstallationID = "" }, "installation ID"},
		{"missing sandbox", func(spec *SandboxSpec) { spec.SandboxID = "" }, "sandbox ID"},
		{"zero revision", func(spec *SandboxSpec) { spec.RuntimeRevision = 0 }, "runtime revision"},
		{"duplicate feature", func(spec *SandboxSpec) { spec.RequiredFeatures = append(spec.RequiredFeatures, FeatureLifecycle) }, "duplicate required feature"},
		{"invalid resource", func(spec *SandboxSpec) { spec.Resources.Requests = map[string]string{"cpu": ""} }, "resource"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			candidate := valid
			candidate.RequiredFeatures = append([]Feature(nil), valid.RequiredFeatures...)
			test.mutate(&candidate)
			if err := candidate.Validate(); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("Validate() error = %v, want %q", err, test.want)
			}
		})
	}
}

func TestSandboxSpecValidatesPersistentWorkspaceOnlyForDevelopment(t *testing.T) {
	development := SandboxSpec{
		Purpose: PurposeDevelopment, InstallationID: "fusion-local", SandboxID: "sandbox-42", TaskID: "task-42", OwnerID: "user-a",
		RuntimeRevision: 7, TemplateRef: "fusion-development-v1", PersistentWorkspace: &PersistentWorkspace{Reference: "dev-user-a"}, Bootstrap: developmentBootstrapPlanForTest(),
		RequiredFeatures: []Feature{FeatureLifecycle, FeatureBootstrap},
	}
	if err := development.Validate(); err != nil {
		t.Fatalf("development persistent workspace Validate() error = %v", err)
	}
	first, err := development.SpecDigest()
	if err != nil {
		t.Fatalf("development SpecDigest() error = %v", err)
	}
	changedClaim := development
	changedClaim.PersistentWorkspace = &PersistentWorkspace{Reference: "dev-user-b"}
	second, err := changedClaim.SpecDigest()
	if err != nil {
		t.Fatalf("changed claim SpecDigest() error = %v", err)
	}
	if first == second {
		t.Fatalf("persistent workspace claim must affect digest: %q", first)
	}
	for _, test := range []struct {
		name   string
		mutate func(*SandboxSpec)
		want   string
	}{
		{"missing reference", func(spec *SandboxSpec) { spec.PersistentWorkspace = &PersistentWorkspace{} }, "reference"},
		{"task sandbox", func(spec *SandboxSpec) { spec.Purpose, spec.OwnerID, spec.WorkspaceID = PurposeTask, "", "payments" }, "only for development"},
		{"development workspace identity", func(spec *SandboxSpec) { spec.WorkspaceID = "payments" }, "must not declare a workspace"},
		{"missing development owner", func(spec *SandboxSpec) { spec.OwnerID = "" }, "owner ID"},
	} {
		t.Run(test.name, func(t *testing.T) {
			candidate := development
			candidate.PersistentWorkspace = &PersistentWorkspace{Reference: development.PersistentWorkspace.Reference}
			test.mutate(&candidate)
			if err := candidate.Validate(); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("Validate() error = %v, want %q", err, test.want)
			}
		})
	}
}

func developmentBootstrapPlanForTest() BootstrapPlan {
	plan := validBootstrapPlan()
	plan.Repository = RepositoryPlan{}
	return plan
}

func validBootstrapPlan() BootstrapPlan {
	digestA := "sha256:" + strings.Repeat("a", 64)
	digestB := "sha256:" + strings.Repeat("b", 64)
	return BootstrapPlan{
		Runtime:    RuntimePlan{Image: "registry.example/fusion/runner@" + digestA, Env: []EnvVar{{Name: "LOG_LEVEL", Value: "info"}}},
		Repository: RepositoryPlan{URL: "https://github.com/SkyMythos-ai/fusion-harness.git", BaseBranch: "main", BaseRevision: strings.Repeat("a", 40)},
		Files: []VerifiedFile{
			{Path: "/workspace/bootstrap/runtime.json", Digest: digestA, SizeBytes: 42, SourceRef: "content://runtime", Mode: 0o600},
			{Path: "/workspace/bootstrap/capabilities.json", Digest: digestB, SizeBytes: 84, SourceRef: "content://capabilities", Mode: 0o600},
		},
		SecretLeases: []SecretLeaseRef{
			{LeaseID: "lease_runner", Audience: "runner:sandbox-42", ExpiresAt: time.Date(2026, 8, 12, 12, 1, 0, 0, time.UTC), OneTime: true},
			{LeaseID: "lease_git", Audience: "git:sandbox-42", ExpiresAt: time.Date(2026, 8, 12, 12, 1, 0, 0, time.UTC), OneTime: true},
		},
		Network:   NetworkIntent{EgressPolicy: EgressAllowList, AllowedHosts: []string{"github.com:443", "control-plane.fusion.svc:8080"}},
		Readiness: Readiness{HTTPPath: "/healthz", Port: 8081, Timeout: 30 * time.Second},
	}
}
