package dagrun

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/contracts/artifactschema"
)

func closeValidationRoot(root *os.Root) {
	if err := root.Close(); err != nil {
		slog.Debug("close validation directory root", "error", err)
	}
}

func validateAttempt(request StageRequest) (attemptSummary, error) {
	stage, attemptDir, outputDir := request.Stage, request.AttemptDir, request.OutputDir
	result, manifest, err := readAttemptOutputs(attemptDir)
	if err != nil {
		return attemptSummary{}, err
	}
	artifacts, err := collectValidatedArtifacts(stage, outputDir, manifest)
	if err != nil {
		return attemptSummary{}, err
	}
	decision, err := validateStageContracts(request, stage, artifacts)
	if err != nil {
		return attemptSummary{}, err
	}
	if err := validateResultSummary(string(result), artifacts); err != nil {
		return attemptSummary{}, fmt.Errorf("validate result.md summary: %w", err)
	}
	if err := freezeAttemptOutputs(attemptDir, outputDir, artifacts); err != nil {
		return attemptSummary{}, err
	}
	return attemptSummary{artifacts: artifacts, result: string(result), decision: decision}, nil
}

func readAttemptOutputs(attemptDir string) ([]byte, artifactManifest, error) {
	root, err := os.OpenRoot(attemptDir)
	if err != nil {
		return nil, artifactManifest{}, fmt.Errorf("open attempt dir: %w", err)
	}
	defer closeValidationRoot(root)

	result, err := root.ReadFile("result.md")
	if err != nil {
		return nil, artifactManifest{}, fmt.Errorf("read result.md: %w", err)
	}
	if len(strings.TrimSpace(string(result))) == 0 {
		return nil, artifactManifest{}, errors.New("result.md must not be empty")
	}
	manifestContent, err := root.ReadFile("artifacts.json")
	if err != nil {
		return nil, artifactManifest{}, fmt.Errorf("read artifacts.json: %w", err)
	}
	manifest, err := decodeArtifactManifest(manifestContent)
	if err != nil {
		return nil, artifactManifest{}, fmt.Errorf("decode artifacts.json: %w", err)
	}
	if len(manifest.Artifacts) == 0 {
		return nil, artifactManifest{}, errors.New("artifacts.json must declare at least one artifact")
	}
	return result, manifest, nil
}

func collectValidatedArtifacts(stage Stage, outputDir string, manifest artifactManifest) ([]ArtifactSnapshot, error) {
	byName := make(map[string]artifactEntry, len(manifest.Artifacts))
	artifacts := make([]ArtifactSnapshot, 0, len(manifest.Artifacts))
	for _, artifact := range manifest.Artifacts {
		if artifact.Name == "" {
			return nil, errors.New("artifact name is required")
		}
		if _, exists := byName[artifact.Name]; exists {
			return nil, fmt.Errorf("duplicate artifact name %q", artifact.Name)
		}
		size, digest, err := validateArtifactPath(outputDir, artifact.Path)
		if err != nil {
			return nil, fmt.Errorf("artifact %q: %w", artifact.Name, err)
		}
		byName[artifact.Name] = artifact
		artifacts = append(artifacts, ArtifactSnapshot{Name: artifact.Name, Path: artifact.Path, Size: size, SHA256: digest})
	}
	for _, output := range stage.Outputs {
		if _, exists := byName[output]; !exists {
			return nil, fmt.Errorf("required artifact %q is not declared", output)
		}
	}
	return artifacts, nil
}

func validateStageContracts(request StageRequest, stage Stage, artifacts []ArtifactSnapshot) (*GateDecision, error) {
	var decision *GateDecision
	for _, artifact := range artifacts {
		contract, exists := stage.OutputContracts[artifact.Name]
		if !exists {
			continue
		}
		gateDecision, err := validateArtifactContract(request, artifact, contract)
		if err != nil {
			return nil, fmt.Errorf("artifact %q contract: %w", artifact.Name, err)
		}
		if gateDecision != nil {
			if decision != nil {
				return nil, errors.New("stage declared more than one gate decision")
			}
			decision = gateDecision
		}
	}
	return decision, nil
}

func freezeAttemptOutputs(attemptDir, outputDir string, artifacts []ArtifactSnapshot) error {
	outRoot, err := os.OpenRoot(outputDir)
	if err != nil {
		return fmt.Errorf("open output dir: %w", err)
	}
	defer closeValidationRoot(outRoot)
	for _, artifact := range artifacts {
		if err := outRoot.Chmod(filepath.Clean(artifact.Path), 0o400); err != nil {
			return fmt.Errorf("freeze artifact %q: %w", artifact.Name, err)
		}
	}
	attemptRoot, err := os.OpenRoot(attemptDir)
	if err != nil {
		return fmt.Errorf("open attempt dir: %w", err)
	}
	defer closeValidationRoot(attemptRoot)
	for _, fileName := range []string{"artifacts.json", "result.md"} {
		if err := attemptRoot.Chmod(fileName, 0o400); err != nil {
			return fmt.Errorf("freeze %s: %w", fileName, err)
		}
	}
	return nil
}

func validateArtifactContract(request StageRequest, artifact ArtifactSnapshot, contract ArtifactContract) (*GateDecision, error) {
	if !validArtifactContractSpec(contract) {
		return nil, errors.New("invalid frozen output contract")
	}
	content, err := readArtifactContractBytes(request.OutputDir, artifact.Path)
	if err != nil {
		return nil, err
	}
	if err := artifactschema.Validate(contract.SchemaRef, contract.SchemaDigest, content); err != nil {
		return nil, err
	}
	var document map[string]json.RawMessage
	if err := json.Unmarshal(content, &document); err != nil || document == nil {
		return nil, fmt.Errorf("decode JSON object: %w", err)
	}
	if err := validateContractDocumentHeader(request, contract, document); err != nil {
		return nil, err
	}
	return validateGateKind(contract.GateKind, document)
}

func validArtifactContractSpec(contract ArtifactContract) bool {
	return contract.MediaType == "application/json" && contract.SchemaRef != "" && len(contract.SchemaDigest) == sha256.Size*2 && contract.GateKind != ""
}

func readArtifactContractBytes(outputDir, relPath string) ([]byte, error) {
	outRoot, err := os.OpenRoot(outputDir)
	if err != nil {
		return nil, fmt.Errorf("open output dir: %w", err)
	}
	defer closeValidationRoot(outRoot)
	content, err := outRoot.ReadFile(filepath.Clean(relPath))
	if err != nil {
		return nil, fmt.Errorf("read JSON artifact: %w", err)
	}
	return content, nil
}

func validateContractDocumentHeader(request StageRequest, contract ArtifactContract, document map[string]json.RawMessage) error {
	for _, pair := range []struct{ key, want, msg string }{
		{"schemaDigest", contract.SchemaDigest, "schemaDigest does not match the frozen contract"},
		{"taskId", request.TaskID, "taskId does not match the current task"},
		{"workNodeId", request.Stage.ID, "workNodeId does not match the current stage"},
	} {
		if value, err := jsonString(document, pair.key); err != nil || value != pair.want {
			return errors.New(pair.msg)
		}
	}
	if value, err := jsonInt(document, "attempt"); err != nil || value != request.Attempt {
		return errors.New("attempt does not match the current attempt")
	}
	return validateContractTimingAndDigests(request, document)
}

func validateContractTimingAndDigests(request StageRequest, document map[string]json.RawMessage) error {
	generatedAt, err := jsonString(document, "generatedAt")
	if err != nil {
		return err
	}
	if parsed, parseErr := time.Parse(time.RFC3339, generatedAt); parseErr != nil || parsed.IsZero() {
		return errors.New("generatedAt must be an RFC3339 timestamp")
	}
	inputDigests, err := jsonStringMap(document, "inputDigests")
	if err != nil {
		return err
	}
	expectedDigests, err := expectedInputDigests(request)
	if err != nil {
		return err
	}
	if !sameStringMap(inputDigests, expectedDigests) {
		return errors.New("inputDigests do not match the resolved stage inputs")
	}
	return nil
}

func validateGateKind(kind string, document map[string]json.RawMessage) (*GateDecision, error) {
	switch kind {
	case "review-gate", "backend-e2e-gate":
		return decodeGateDecision(document)
	case "mr-publication":
		ready, err := jsonBool(document, "publicationReady")
		if err != nil || !ready {
			return nil, errors.New("publicationReady must be true")
		}
		for _, field := range []string{"finalRevision", "title", "body"} {
			if value, valueErr := jsonString(document, field); valueErr != nil || strings.TrimSpace(value) == "" {
				return nil, fmt.Errorf("%s is required for publication", field)
			}
		}
	}
	return nil, nil
}

func decodeGateDecision(document map[string]json.RawMessage) (*GateDecision, error) {
	content, err := json.Marshal(document)
	if err != nil {
		return nil, err
	}
	var decision GateDecision
	if err := json.Unmarshal(content, &decision); err != nil {
		return nil, fmt.Errorf("decode gate decision: %w", err)
	}
	if strings.TrimSpace(decision.Reason) == "" {
		return nil, errors.New("gate decision reason is required")
	}
	blockingFindings, err := countBlockingFindings(decision.Findings)
	if err != nil {
		return nil, err
	}
	if err := validateGateDecisionOutcome(decision, blockingFindings); err != nil {
		return nil, err
	}
	return &decision, nil
}

func countBlockingFindings(findings []GateFinding) (int, error) {
	blocking := 0
	for _, finding := range findings {
		if strings.TrimSpace(finding.ID) == "" || strings.TrimSpace(finding.Reason) == "" {
			return 0, errors.New("gate finding id and reason are required")
		}
		if err := validateFindingSeverity(finding); err != nil {
			return 0, err
		}
		if finding.Blocking {
			blocking++
		}
	}
	return blocking, nil
}

func validateFindingSeverity(finding GateFinding) error {
	switch finding.Severity {
	case "critical", "high":
		if !finding.Blocking {
			return fmt.Errorf("%s findings must be blocking", finding.Severity)
		}
	case "medium":
	case "low":
		if finding.Blocking {
			return errors.New("low findings must not be blocking")
		}
	default:
		return fmt.Errorf("unknown finding severity %q", finding.Severity)
	}
	return nil
}

func validateGateDecisionOutcome(decision GateDecision, blockingFindings int) error {
	switch decision.Decision {
	case "pass":
		if decision.TargetWorkNodeID != "" || blockingFindings != 0 {
			return errors.New("pass decision must not target a stage or include blocking findings")
		}
	case "rework":
		if strings.TrimSpace(decision.TargetWorkNodeID) == "" || blockingFindings == 0 {
			return errors.New("rework decision requires a target stage and blocking finding")
		}
	case "fail":
		if decision.TargetWorkNodeID != "" || blockingFindings == 0 {
			return errors.New("fail decision must not target a stage and requires a blocking finding")
		}
	default:
		return fmt.Errorf("unknown gate decision %q", decision.Decision)
	}
	return nil
}

func validateArtifactPath(outputDir, artifactPath string) (int64, string, error) {
	cleanPath, err := sanitizeArtifactRelPath(artifactPath)
	if err != nil {
		return 0, "", err
	}
	outRoot, err := os.OpenRoot(outputDir)
	if err != nil {
		return 0, "", fmt.Errorf("inspect path: %w", err)
	}
	defer closeValidationRoot(outRoot)
	info, err := outRoot.Lstat(cleanPath)
	if err != nil {
		return 0, "", fmt.Errorf("inspect path: %w", err)
	}
	if err := validateArtifactInfo(info); err != nil {
		return 0, "", err
	}
	digest, err := hashRootFile(outRoot, cleanPath)
	if err != nil {
		return 0, "", err
	}
	return info.Size(), digest, nil
}

func sanitizeArtifactRelPath(artifactPath string) (string, error) {
	if artifactPath == "" {
		return "", errors.New("path is required")
	}
	cleanPath := filepath.Clean(artifactPath)
	if filepath.IsAbs(artifactPath) || cleanPath == "." || cleanPath == ".." || strings.HasPrefix(cleanPath, ".."+string(filepath.Separator)) {
		return "", errors.New("path must stay within the attempt output directory")
	}
	return cleanPath, nil
}

func validateArtifactInfo(info os.FileInfo) error {
	if info.Mode()&os.ModeSymlink != 0 {
		return errors.New("symbolic links are not allowed")
	}
	if !info.Mode().IsRegular() {
		return errors.New("artifact must be a regular file")
	}
	if info.Size() == 0 {
		return errors.New("artifact must not be empty")
	}
	return nil
}

func hashRootFile(root *os.Root, cleanPath string) (string, error) {
	file, err := root.Open(cleanPath)
	if err != nil {
		return "", fmt.Errorf("open path: %w", err)
	}
	hash := sha256.New()
	_, copyErr := io.Copy(hash, file)
	closeErr := file.Close()
	if copyErr != nil {
		return "", fmt.Errorf("hash path: %w", copyErr)
	}
	if closeErr != nil {
		return "", fmt.Errorf("close path: %w", closeErr)
	}
	return fmt.Sprintf("%x", hash.Sum(nil)), nil
}
