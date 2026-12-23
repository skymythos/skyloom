package taskruntime

import (
	"context"

	dagrun "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/dag"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/model"
	sandboxprovider "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/workdir"
)

// ManagedEvent carries a runtime event emitted during a single managed-role turn.
type ManagedEvent struct {
	WorkNodeID string
	Attempt    int
	Data       []byte
}

// ManagedVersionRef identifies a pinned capability version for a managed execution.
type ManagedVersionRef struct {
	Name    string
	Version string
}

// ManagedMCPServer describes an isolated MCP endpoint exposed to a managed role.
type ManagedMCPServer struct {
	Name      string
	Version   string
	Transport string
	Command   string
	Args      []string
	EnvKeys   []string
	Address   string
}

// ManagedStageRequest describes the single-stage runtime request for a managed role.
type ManagedStageRequest struct {
	ExecutionID     string
	WorkNodeID      string
	Title           string
	Prompt          string
	Outputs         []string
	RuntimeID       string
	AdapterVersion  string
	AgentVersion    string
	ProtocolVersion uint32
	Skills          []ManagedVersionRef
	MCPServers      []ManagedMCPServer
	Model           model.Resolved
	WorkDir         string
	RuntimeDir      string
	AttemptDir      string
	OutputDir       string
}

// ManagedRuntime executes a single managed-role stage without supervisor/DAG orchestration.
type ManagedRuntime interface {
	ExecuteManaged(context.Context, ManagedStageRequest) error
	Close() error
}

// StartManagedACP starts an ACP runtime adapted for direct single-stage managed execution.
func StartManagedACP(ctx context.Context, sandbox sandboxprovider.Sandbox, resolved model.Resolved, config ACPConfig, emit func(ManagedEvent)) (ManagedRuntime, error) {
	var forward func(dagrun.Event)
	if emit != nil {
		forward = func(event dagrun.Event) {
			emit(ManagedEvent{WorkNodeID: event.WorkNodeID, Attempt: event.Attempt, Data: event.Data})
		}
	}
	return StartACP(ctx, sandbox, resolved, config, forward)
}

// ExecuteManaged translates a single managed-role request into the ACP driver's stage call.
func (r *ACPRuntime) ExecuteManaged(ctx context.Context, request ManagedStageRequest) error {
	stage := dagrun.Stage{
		ID:      request.WorkNodeID,
		Title:   request.Title,
		Prompt:  request.Prompt,
		Outputs: append([]string(nil), request.Outputs...),
		AgentRuntime: dagrun.AgentRuntimeSelection{
			RuntimeID:       request.RuntimeID,
			AdapterVersion:  request.AdapterVersion,
			AgentVersion:    request.AgentVersion,
			ProtocolVersion: request.ProtocolVersion,
		},
	}
	for _, skill := range request.Skills {
		stage.Skills = append(stage.Skills, dagrun.VersionReference{Name: skill.Name, Version: skill.Version})
	}
	for _, server := range request.MCPServers {
		stage.MCPServers = append(stage.MCPServers, dagrun.MCPServer{
			Name:      server.Name,
			Version:   server.Version,
			Transport: server.Transport,
			Command:   server.Command,
			Args:      append([]string(nil), server.Args...),
			EnvKeys:   append([]string(nil), server.EnvKeys...),
			Address:   server.Address,
		})
	}
	return r.Driver().Execute(ctx, dagrun.StageRequest{
		TaskID:            request.ExecutionID,
		Attempt:           1,
		RuntimeGeneration: 1,
		Stage:             stage,
		Model: dagrun.ModelSelection{
			GatewayID:          request.Model.GatewayID,
			GatewayRevision:    request.Model.GatewayRevision,
			CredentialRevision: request.Model.CredentialRevision,
			Profile:            request.Model.Model,
			ProviderID:         request.Model.ProviderID,
			ModelID:            request.Model.ModelID,
			Protocol:           request.Model.Protocol,
		},
		WorkDir:    request.WorkDir,
		RuntimeDir: request.RuntimeDir,
		AttemptDir: request.AttemptDir,
		OutputDir:  request.OutputDir,
	})
}
