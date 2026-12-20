// runner-start-smoke configures a real Agent Runner through its public V1
// contract so deployment smoke can verify Manifest-owned developer services.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/runner/v1"
	runnercontract "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
)

func main() {
	address := flag.String("address", "", "Runner V1 host:port")
	token := flag.String("token", "", "Runner V1 bearer")
	workspaceID := flag.String("workspace-id", "smoke-workspace", "workspace identity")
	taskID := flag.String("task-id", "smoke-task", "task identity")
	taskWorkspace := flag.String("task-workspace", "/workspace/task", "absolute Task workspace")
	routeID := flag.String("route-id", "", "opaque Runner relay route identifier")
	healthOnly := flag.Bool("health-only", false, "verify Runner Health without starting an execution")
	flag.Parse()
	if *address == "" || *token == "" {
		fmt.Fprintln(os.Stderr, "address and token are required")
		os.Exit(2)
	}
	connection, err := grpc.NewClient(*address, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer connection.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	ctx = metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+*token)
	if *routeID != "" {
		ctx = metadata.AppendToOutgoingContext(ctx, runnercontract.RouteMetadataKey, *routeID)
	}
	client := runnerv1.NewRunnerServiceClient(connection)
	if *healthOnly {
		response, healthErr := client.Health(ctx, &runnerv1.HealthRequest{})
		if healthErr != nil || !response.GetServing() {
			fmt.Fprintln(os.Stderr, "Runner Health failed:", healthErr, response.GetReasonCode())
			os.Exit(1)
		}
		return
	}
	spec, err := frozenSpec(*workspaceID, *taskID, *taskWorkspace)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	response, err := client.StartExecution(ctx, &runnerv1.StartExecutionRequest{Spec: spec, Bootstrap: &runnerv1.ExecutionBootstrap{}, IdempotencyKey: "deployment-smoke:" + *taskID})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if response.GetTaskId() != *taskID || response.GetExecutionGeneration() == 0 {
		fmt.Fprintln(os.Stderr, "Runner returned an invalid execution identity")
		os.Exit(1)
	}
}

func frozenSpec(workspaceID, taskID, taskWorkspace string) (*runnerv1.FrozenExecutionSpec, error) {
	codex, ok := agentruntime.Lookup("codex")
	if !ok {
		return nil, fmt.Errorf("agentruntime catalog missing codex")
	}
	frozenAt := time.Now().UTC().Truncate(time.Millisecond)
	manifest := executionmanifest.Manifest{
		APIVersion: executionmanifest.APIVersion,
		Kind:       executionmanifest.Kind,
		Metadata:   executionmanifest.Metadata{ID: "aem-" + taskID, Revision: 1, TaskID: taskID, WorkspaceID: workspaceID, CreatedByUserID: "deployment-smoke", GeneratedAt: frozenAt.Format(time.RFC3339Nano)},
		Spec: executionmanifest.Spec{
			Platform: executionmanifest.Platform{Observability: executionmanifest.Observability{Mode: executionmanifest.ObservabilityModeFull}},
			Task: executionmanifest.Task{
				Title: "Agent Runner Web deployment smoke", Workspace: taskWorkspace,
				Sandbox: executionmanifest.Sandbox{Services: executionmanifest.SandboxServices{
					CodeServer: executionmanifest.DeveloperService{ListenAddress: "127.0.0.1", Port: executionmanifest.DefaultCodeServerPort, Workspace: taskWorkspace},
					Terminal:   executionmanifest.TerminalService{ListenAddress: "127.0.0.1", Port: executionmanifest.DefaultTerminalPort, Transport: "websocket", WorkingDirectory: taskWorkspace},
				}},
				Repository:  executionmanifest.Repository{RepositoryID: "deployment-smoke", Provider: "local", CloneURL: "https://example.invalid/deployment-smoke.git", BaseBranch: "main", DeliveryBranch: "fusion/" + taskID, CloneBasePath: filepath.Join(taskWorkspace, "repository"), Authentication: executionmanifest.Authentication{Type: "bearer", TokenFromSystemEnv: "FUSION_GIT_TOKEN"}},
				Requirement: executionmanifest.Requirement{Title: "Verify Sandbox developer services"},
			},
			Flow: executionmanifest.Flow{Source: executionmanifest.FlowSource{Kind: "FlowRelease", Name: "deployment-smoke", Version: "1.0.0"}, Policy: executionmanifest.FlowPolicy{Recovery: executionmanifest.RecoveryPolicy{MaxAttemptsPerStage: 1}}, WorkNodes: []executionmanifest.Stage{{
				ID: "smoke", DisplayName: "Smoke", Workspace: filepath.Join(taskWorkspace, "worknodes", "smoke"), WorkspaceLayout: executionmanifest.StageWorkspaceLayoutV1,
				Outputs: []executionmanifest.StageOutput{{Name: "smoke.md", Type: "document", Required: true}},
				Agent: executionmanifest.Agent{
					Model:   executionmanifest.Model{Provider: "openai-compatible", Name: "smoke-model", Profile: "smoke-model", Gateway: executionmanifest.ModelGateway{ID: "smoke-gateway", Revision: 1, CredentialRevision: 1, Address: "http://127.0.0.1:65534/v1", APIKeyFromSystemEnv: "FUSION_LLM_GATEWAY_API_KEY"}},
					Runtime: executionmanifest.AgentRuntime{Name: "codex", Version: codex.AgentVersion, Profile: executionmanifest.VersionReference{Name: "default", Version: "1.0.0"}, Adapter: executionmanifest.VersionReference{Name: codex.AdapterPackage, Version: codex.AdapterVersion}, Resolution: executionmanifest.RuntimeResolution{ResolvedBy: "control-plane", Mapping: "deployment-smoke", MappingRevision: "1", ModelKey: "openai-compatible/smoke-model"}},
				},
				Prompt: "Write a smoke marker", AttemptBudget: executionmanifest.AttemptBudget{Timeout: "PT1M"},
			}}},
		},
	}
	content, manifestDigest, err := executionmanifest.Encode(manifest)
	if err != nil {
		return nil, err
	}
	spec := &runnerv1.FrozenExecutionSpec{ManifestSchema: executionmanifest.APIVersion, ManifestYaml: content, ManifestSha256: manifestDigest, FrozenAtUnixMillis: frozenAt.UnixMilli()}
	spec.SpecDigest, err = runnercontract.DigestFrozenExecutionSpec(spec)
	return spec, err
}
