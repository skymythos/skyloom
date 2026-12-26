package group

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"time"

	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

type Service struct {
	cfg        Config
	lifecycle  sandbox.LifecycleProvider
	workspaces sandbox.PersistentWorkspaceProvider
}

// New 要求真实 Provider 具备休眠及持久卷能力，缺失依赖直接拒绝装配。
func New(cfg Config) (*Service, error) {
	lifecycle, ok := cfg.Provider.(sandbox.LifecycleProvider)
	if !ok {
		return nil, errors.New("group sandbox requires lifecycle provider")
	}
	workspaces, ok := cfg.Provider.(sandbox.PersistentWorkspaceProvider)
	if !ok {
		return nil, errors.New("group sandbox requires persistent workspace provider")
	}
	if cfg.Repository == nil || cfg.Authorization == nil || cfg.Cleanup == nil || cfg.Activity == nil {
		return nil, ErrInvalid
	}
	cfg = runtimeDefaults(cfg)
	service := &Service{cfg: cfg, lifecycle: lifecycle, workspaces: workspaces}
	record := service.newRecord("validation-group")
	record.Workspace.Identity = "validation-identity"
	record.Spec = service.spec(record)
	if err := record.Spec.Validate(); err != nil {
		return nil, fmt.Errorf("group runtime configuration: %w", err)
	}
	return service, nil
}

func runtimeDefaults(cfg Config) Config {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.IdleTimeout <= 0 {
		cfg.IdleTimeout = 30 * time.Minute
	}
	if cfg.LeaseTTL <= 0 {
		cfg.LeaseTTL = 2 * time.Minute
	}
	if cfg.Runtime.WorkspaceAPIPort == 0 {
		cfg.Runtime.WorkspaceAPIPort = 8081
	}
	if cfg.Runtime.TerminalPort == 0 {
		cfg.Runtime.TerminalPort = 17681
	}
	if cfg.Runtime.Revision == 0 {
		cfg.Runtime.Revision = 1
	}
	if cfg.PostRestore == nil {
		cfg.PostRestore = newHTTPPostRestoreNotifier()
	}
	return cfg
}

func (s *Service) newRecord(groupID string) Record {
	hash := sha256.Sum256([]byte(string(s.cfg.Runtime.InstallationID) + "\x00" + groupID))
	id := "group-" + hex.EncodeToString(hash[:20])
	return Record{GroupChatID: groupID, EnvironmentID: id, Generation: 1, State: Provisioning,
		Workspace:      sandbox.PersistentWorkspace{Reference: "group-pvc-" + hex.EncodeToString(hash[:20]), BootstrapOwnerID: groupID, BootstrapEnvironmentID: id},
		LastActivityAt: s.cfg.Now(), Leases: map[string]Lease{}}
}

func (s *Service) spec(r Record) sandbox.SandboxSpec {
	runtime := s.cfg.Runtime
	env := []sandbox.EnvVar{
		{Name: "FUSION_GROUP_SANDBOX_ID", Value: r.GroupChatID},
		{Name: "FUSION_GROUP_SANDBOX_ENVIRONMENT_ID", Value: r.EnvironmentID},
		{Name: "FUSION_RUNTIME_GENERATION", Value: strconv.FormatUint(r.Generation, 10)},
		{Name: "FUSION_WORKSPACE_API_PORT", Value: strconv.Itoa(int(runtime.WorkspaceAPIPort))},
		{Name: "FUSION_TERMINAL_PORT", Value: strconv.Itoa(int(runtime.TerminalPort))},
	}
	workspace := r.Workspace
	return sandbox.SandboxSpec{Purpose: sandbox.PurposeGroup, InstallationID: runtime.InstallationID,
		SandboxID: r.EnvironmentID, TaskID: r.EnvironmentID, OwnerID: r.GroupChatID, RuntimeRevision: runtime.Revision,
		TemplateRef: runtime.TemplateRef, Resources: runtime.Resources, PersistentWorkspace: &workspace,
		RequiredFeatures: []sandbox.Feature{sandbox.FeatureLifecycle, sandbox.FeatureBootstrap},
		Bootstrap: sandbox.BootstrapPlan{Runtime: sandbox.RuntimePlan{Image: runtime.Image, Command: []string{"/app/fusion-harness", "sandbox"}, Env: env},
			Network:     sandbox.NetworkIntent{EgressPolicy: sandbox.EgressAllowAll},
			Readiness:   sandbox.Readiness{HTTPPath: "/healthz", Port: runtime.WorkspaceAPIPort, Timeout: time.Minute},
			AccessPorts: []sandbox.AccessPort{{Name: "workspace-api", Port: runtime.WorkspaceAPIPort, Exposure: sandbox.AccessInternal}, {Name: "terminal", Port: runtime.TerminalPort, Exposure: sandbox.AccessInternal}}}}
}

func (s *Service) access(r Record, status sandbox.Status) Access {
	endpoint := status.Endpoint
	if status.RunnerAccess.Endpoint != "" {
		endpoint = status.RunnerAccess.Endpoint
	}
	if status.PodIP != "" {
		endpoint = "http://" + net.JoinHostPort(status.PodIP, strconv.Itoa(int(r.Spec.Bootstrap.Readiness.Port)))
	}
	return Access{GroupChatID: r.GroupChatID, OwnerID: r.GroupChatID, EnvironmentID: r.EnvironmentID, Generation: r.Generation,
		State: r.State, Handle: r.Handle, RuntimeEndpoint: endpoint, BearerToken: s.daemonToken(r), RunnerAccess: status.RunnerAccess}
}

func ready(status sandbox.Status) bool {
	if !status.Ready {
		return false
	}
	endpoint := status.Endpoint
	if status.RunnerAccess.Endpoint != "" {
		endpoint = status.RunnerAccess.Endpoint
	}
	if status.PodIP != "" {
		return true
	}
	parsed, err := url.Parse(endpoint)
	return err == nil && parsed.Host != "" && (parsed.Scheme == "http" || parsed.Scheme == "https")
}

func newLeaseID() (string, error) {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(value[:]), nil
}
