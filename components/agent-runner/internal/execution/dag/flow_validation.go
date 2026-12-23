package dagrun

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"
	"strings"

	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
)

// ValidateFlow rejects malformed executable input before a Sandbox or Agent
// Runtime is created. The Runner repeats the safety checks while executing so
// restored state cannot bypass this pre-side-effect validation.
func ValidateFlow(flow Flow) error {
	if err := validateFlowHeader(flow); err != nil {
		return err
	}
	stageByID, outputProducer, dependencies, err := collectFlowTopology(flow.WorkNodes)
	if err != nil {
		return err
	}
	if err := validateFlowEdges(flow.WorkNodes, stageByID, outputProducer, dependencies); err != nil {
		return err
	}
	return validateFlowAcyclic(flow.WorkNodes)
}

func validateFlowHeader(flow Flow) error {
	if len(flow.WorkNodes) == 0 {
		return errors.New("flow requires at least one stage")
	}
	r := flow.Recovery
	if r.MaxAttemptsPerStage < 0 || r.MaxRetriesPerAttempt < 0 || r.MaxReworksPerTarget < 0 || r.MaxTotalReworks < 0 || r.MaxGateRepairsPerAttempt < 0 {
		return errors.New("recovery policy limits must not be negative")
	}
	return nil
}

func collectFlowTopology(stages []Stage) (map[string]Stage, map[string]string, map[string][]string, error) {
	stageByID := make(map[string]Stage, len(stages))
	outputProducer := make(map[string]string)
	dependencies := make(map[string][]string, len(stages))
	for _, stage := range stages {
		if err := registerStageContracts(stage, stageByID, outputProducer, dependencies); err != nil {
			return nil, nil, nil, err
		}
	}
	return stageByID, outputProducer, dependencies, nil
}

func registerStageContracts(stage Stage, stageByID map[string]Stage, outputProducer map[string]string, dependencies map[string][]string) error {
	if strings.TrimSpace(stage.ID) == "" {
		return errors.New("stage ID is required")
	}
	if _, exists := stageByID[stage.ID]; exists {
		return fmt.Errorf("duplicate stage ID %q", stage.ID)
	}
	stageByID[stage.ID] = stage
	dependencies[stage.ID] = stage.DependsOn
	if err := validateStageOutputs(stage, outputProducer); err != nil {
		return err
	}
	return validateStageApproval(stage)
}

func validateStageOutputs(stage Stage, outputProducer map[string]string) error {
	for _, output := range stage.Outputs {
		if strings.TrimSpace(output) == "" {
			return fmt.Errorf("stage %q declares an empty artifact output", stage.ID)
		}
		if producer, exists := outputProducer[output]; exists {
			return fmt.Errorf("artifact output %q is declared by both %q and %q", output, producer, stage.ID)
		}
		outputProducer[output] = stage.ID
	}
	for output, contract := range stage.OutputContracts {
		if !validOutputContract(outputProducer, output, contract) {
			return fmt.Errorf("stage %q has an invalid output contract for %q", stage.ID, output)
		}
	}
	return nil
}

func validOutputContract(outputProducer map[string]string, output string, contract ArtifactContract) bool {
	_, declared := outputProducer[output]
	return declared && contract.MediaType == "application/json" && contract.SchemaRef != "" && len(contract.SchemaDigest) == sha256.Size*2 && contract.GateKind != ""
}

func validateStageApproval(stage Stage) error {
	approval := stage.CompletionApproval
	if approval == nil {
		return nil
	}
	if approval.Timeout <= 0 || approval.OnTimeout != "fail-task" {
		return fmt.Errorf("stage %q has invalid completion approval policy", stage.ID)
	}
	if !slices.Contains(stage.Outputs, approval.Artifact) {
		return fmt.Errorf("stage %q approval artifact %q is not a declared output", stage.ID, approval.Artifact)
	}
	return nil
}

func validateFlowEdges(stages []Stage, stageByID map[string]Stage, outputProducer map[string]string, dependencies map[string][]string) error {
	for _, stage := range stages {
		for _, dependency := range stage.DependsOn {
			if dependency == stage.ID {
				return fmt.Errorf("stage %q depends on itself", stage.ID)
			}
			if _, exists := stageByID[dependency]; !exists {
				return fmt.Errorf("stage %q depends on unknown stage %q", stage.ID, dependency)
			}
		}
		for _, input := range stage.Inputs {
			if err := executionmanifest.ValidateArtifactInput(dependencies, outputProducer, stage.ID, input); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateFlowAcyclic(stages []Stage) error {
	states := make(map[string]StageStatus, len(stages))
	for _, stage := range stages {
		states[stage.ID] = StagePending
	}
	for completed := 0; completed < len(stages); {
		ready, err := readyStages(stages, states)
		if err != nil {
			return err
		}
		if len(ready) == 0 {
			return errors.New("flow contains a dependency cycle")
		}
		for _, stage := range ready {
			states[stage.ID] = StageCompleted
			completed++
		}
	}
	return nil
}
