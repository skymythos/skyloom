// Package developmentagentcli compiles platform-managed Developer Agent CLI
// profiles into one immutable, non-secret Development Environment plan and
// short-lived secret leases.
package developmentagentcli

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/llmproxy"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	modelv1 "github.com/SkyMythos-ai/fusion-harness/contracts/model/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentcli"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

const secretLeaseTTL = 2 * time.Hour

const (
	StatusAvailable   = "available"
	StatusUnavailable = "unavailable"
)

type Status struct {
	CLIID      string `json:"cliId"`
	State      string `json:"state"`
	Code       string `json:"code,omitempty"`
	Generation string `json:"generation,omitempty"`
}

type Provisioning struct {
	Plan         agentcli.Plan
	SecretLeases []sandbox.SecretLeaseRef
	Statuses     []Status
}

// Provisioner is the only seam the Development Environment service needs.
// Implementations own profile resolution and secret leasing as one operation.
type Provisioner interface {
	Provision(context.Context, string, string) (Provisioning, error)
}

type ProfileSource interface {
	ConfiguredDeveloperAgentCLIProfiles(context.Context) ([]llmgateway.DeveloperAgentCLIProfile, error)
	ResolveForUser(context.Context, string, llmgateway.ModelRef) (llmgateway.ResolvedModel, error)
}

type Config struct {
	Profiles     ProfileSource
	Adapters     *agentcli.Registry
	Leases       sandbox.SecretLeaseBroker
	LeaseTTL     time.Duration
	ProxyBaseURL string
	TokenKey     []byte
}

type Compiler struct {
	profiles     ProfileSource
	adapters     *agentcli.Registry
	leases       sandbox.SecretLeaseBroker
	ttl          time.Duration
	proxyBaseURL string
	tokenKey     []byte
}

func New(config Config) (*Compiler, error) {
	if config.Profiles == nil || config.Adapters == nil || config.Leases == nil {
		return nil, errors.New("invalid Development Agent CLI provisioner configuration")
	}
	ttl := config.LeaseTTL
	if ttl == 0 {
		ttl = secretLeaseTTL
	}
	if ttl <= 0 {
		return nil, errors.New("Development Agent CLI secret lease TTL must be positive")
	}
	return &Compiler{profiles: config.Profiles, adapters: config.Adapters, leases: config.Leases, ttl: ttl, proxyBaseURL: strings.TrimRight(strings.TrimSpace(config.ProxyBaseURL), "/"), tokenKey: append([]byte(nil), config.TokenKey...)}, nil
}

func (compiler *Compiler) Provision(ctx context.Context, userID, sandboxID string) (Provisioning, error) {
	userID, sandboxID = strings.TrimSpace(userID), strings.TrimSpace(sandboxID)
	if userID == "" || sandboxID == "" {
		return Provisioning{}, errors.New("Development Agent CLI user and sandbox are required")
	}
	profiles, err := compiler.profiles.ConfiguredDeveloperAgentCLIProfiles(ctx)
	if err != nil {
		return Provisioning{}, fmt.Errorf("list Developer Agent CLI profiles: %w", err)
	}
	sort.Slice(profiles, func(i, j int) bool { return profiles[i].CLIID < profiles[j].CLIID })
	result := Provisioning{Plan: agentcli.Plan{Version: agentcli.SchemaV1}}
	for _, profile := range profiles {
		if !profile.Enabled {
			continue
		}
		if profile.Revision == 0 && (profile.GatewayID == "" || profile.Model == "") {
			result.Statuses = append(result.Statuses, Status{CLIID: profile.CLIID, State: StatusUnavailable, Code: "model_unavailable"})
			continue
		}
		adapter, registered := compiler.adapters.Adapter(profile.CLIID)
		if !registered {
			result.Statuses = append(result.Statuses, Status{CLIID: profile.CLIID, State: StatusUnavailable, Code: "adapter_unavailable"})
			continue
		}
		resolved, resolveErr := compiler.profiles.ResolveForUser(ctx, userID, llmgateway.ModelRef{GatewayID: profile.GatewayID, Model: profile.Model})
		if resolveErr != nil {
			if errors.Is(resolveErr, llmgateway.ErrNotFound) || errors.Is(resolveErr, llmgateway.ErrSecretUnavailable) {
				result.Statuses = append(result.Statuses, Status{CLIID: profile.CLIID, State: StatusUnavailable, Code: unavailableCode(resolveErr)})
				continue
			}
			compiler.revoke(ctx, result.SecretLeases)
			return Provisioning{}, fmt.Errorf("resolve Developer Agent CLI %q: %w", profile.CLIID, resolveErr)
		}
		selectedProtocol, compatible := llmgateway.SelectCLIProtocol(resolved.SupportedProtocols, adapter.Protocols())
		if !compatible {
			clearString(&resolved.Secret)
			result.Statuses = append(result.Statuses, Status{CLIID: profile.CLIID, State: StatusUnavailable, Code: "protocol_unsupported"})
			continue
		}
		protocol := string(selectedProtocol)
		if agentruntime.RequiresTokenCapacities(profile.CLIID) && (resolved.ContextWindowTokens <= 0 || resolved.MaxOutputTokens <= 0) {
			clearString(&resolved.Secret)
			result.Statuses = append(result.Statuses, Status{CLIID: profile.CLIID, State: StatusUnavailable, Code: "model_capabilities_missing"})
			continue
		}
		generation := fmt.Sprintf("p%d-g%d-c%d", profile.Revision, resolved.GatewayRevision, resolved.CredentialRevision)
		baseURL := resolved.BaseURL
		if resolved.RawBaseURL != "" {
			baseURL = llmgateway.RuntimeBaseURL(resolved.RawBaseURL, selectedProtocol)
		}
		apiKey := resolved.Secret
		clearString(&resolved.Secret)
		if compiler.proxyBaseURL != "" && len(compiler.tokenKey) >= 32 {
			tok, signErr := llmproxy.Sign(compiler.tokenKey, llmproxy.Claims{
				Kind: "dev-cli", UserID: userID, SandboxID: sandboxID,
				CLI: profile.CLIID, GatewayID: profile.GatewayID, Model: profile.Model, Protocol: protocol,
			})
			if signErr != nil {
				clearString(&apiKey)
				compiler.revoke(ctx, result.SecretLeases)
				return Provisioning{}, fmt.Errorf("sign Developer Agent CLI %q proxy token: %w", profile.CLIID, signErr)
			}
			baseURL = llmgateway.RuntimeBaseURL(llmproxy.ProxyBaseURL(compiler.proxyBaseURL, tok), selectedProtocol)
			apiKey = tok
		}
		entry := agentcli.Entry{CLI: profile.CLIID, Generation: generation, ModelID: resolved.ModelID, BaseURL: baseURL, Protocol: protocol, APIKeyEnv: agentcli.APIKeyEnvFor(profile.CLIID), RuntimeCapabilities: modelv1.RuntimeCapabilities{ContextWindowTokens: uint64(max(resolved.ContextWindowTokens, 0)), MaxOutputTokens: uint64(max(resolved.MaxOutputTokens, 0)), InputModalities: slices.Clone(resolved.InputModalities)}}
		if validateErr := entry.Validate(); validateErr != nil {
			clearString(&apiKey)
			compiler.revoke(ctx, result.SecretLeases)
			return Provisioning{}, fmt.Errorf("compile Developer Agent CLI %q: %w", profile.CLIID, validateErr)
		}
		material := sandbox.SecretMaterial{entry.APIKeyEnv: []byte(apiKey)}
		clearString(&apiKey)
		lease, issueErr := compiler.leases.Issue(ctx, "runner:"+sandboxID+":agent-cli:"+profile.CLIID, compiler.ttl, true, material)
		clearMaterial(material)
		if issueErr != nil {
			compiler.revoke(ctx, result.SecretLeases)
			return Provisioning{}, fmt.Errorf("issue Developer Agent CLI %q secret lease: %w", profile.CLIID, issueErr)
		}
		result.Plan.Entries = append(result.Plan.Entries, entry)
		result.SecretLeases = append(result.SecretLeases, lease)
		result.Statuses = append(result.Statuses, Status{CLIID: profile.CLIID, State: StatusAvailable, Generation: generation})
	}
	return result, nil
}

func (compiler *Compiler) revoke(ctx context.Context, leases []sandbox.SecretLeaseRef) {
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	for _, lease := range leases {
		_ = compiler.leases.Revoke(cleanupCtx, lease.LeaseID)
	}
}

func unavailableCode(err error) string {
	if errors.Is(err, llmgateway.ErrSecretUnavailable) {
		return "credential_unavailable"
	}
	return "model_unavailable"
}

func clearMaterial(material sandbox.SecretMaterial) {
	for name, value := range material {
		for i := range value {
			value[i] = 0
		}
		delete(material, name)
	}
}

func clearString(value *string) { *value = "" }
