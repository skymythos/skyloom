package dagrun

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

type stageResult struct {
	id        string
	outputDir string
	summary   attemptSummary
	revision  string
	decision  *GateDecision
	err       error
}

func resolveInputArtifacts(stage Stage, available map[string]ResolvedArtifact) ([]ResolvedArtifact, error) {
	inputs := make([]ResolvedArtifact, 0, len(stage.Inputs))
	for _, input := range stage.Inputs {
		if strings.HasPrefix(input, "task.") {
			continue
		}
		if artifact, exists := available[input]; exists {
			inputs = append(inputs, artifact)
			continue
		}
		return nil, fmt.Errorf("input artifact %q is not available from a completed dependency", input)
	}
	return inputs, nil
}

type attemptSummary struct {
	artifacts []ArtifactSnapshot
	result    string
	decision  *GateDecision
}

type artifactManifest struct {
	Artifacts []artifactEntry `json:"artifacts"`
}

type artifactEntry struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

func decodeArtifactManifest(content []byte) (artifactManifest, error) {
	trimmed := bytes.TrimSpace(content)
	if len(trimmed) == 0 {
		return artifactManifest{}, errors.New("artifacts.json must not be empty")
	}
	if trimmed[0] == '[' {
		var entries []artifactEntry
		if err := json.Unmarshal(trimmed, &entries); err != nil {
			return artifactManifest{}, err
		}
		return artifactManifest{Artifacts: entries}, nil
	}
	var manifest artifactManifest
	if err := json.Unmarshal(trimmed, &manifest); err != nil {
		return artifactManifest{}, err
	}
	return manifest, nil
}

func expectedInputDigests(request StageRequest) (map[string]string, error) {
	digests := make(map[string]string, len(request.InputArtifacts)+1)
	for _, input := range request.InputArtifacts {
		digests[input.Name] = input.SHA256
	}
	for _, input := range request.Stage.Inputs {
		if input != "task.requirements" {
			continue
		}
		digest := strings.TrimPrefix(request.TaskContext.RequirementSHA256, "sha256:")
		if len(digest) != sha256.Size*2 {
			return nil, errors.New("task.requirements input requires a frozen requirement digest")
		}
		if _, err := hex.DecodeString(digest); err != nil {
			return nil, errors.New("task.requirements input has an invalid frozen requirement digest")
		}
		digests[input] = digest
	}
	return digests, nil
}

func jsonStringMap(document map[string]json.RawMessage, field string) (map[string]string, error) {
	raw, exists := document[field]
	if !exists {
		return nil, fmt.Errorf("%s is required", field)
	}
	var values map[string]string
	if err := json.Unmarshal(raw, &values); err != nil || values == nil {
		return nil, fmt.Errorf("%s must be an object", field)
	}
	return values, nil
}

func sameStringMap(left, right map[string]string) bool {
	if len(left) != len(right) {
		return false
	}
	for key, value := range left {
		if right[key] != value {
			return false
		}
	}
	return true
}

func jsonString(document map[string]json.RawMessage, field string) (string, error) {
	var value string
	raw, exists := document[field]
	if !exists || json.Unmarshal(raw, &value) != nil || value == "" {
		return "", fmt.Errorf("%s is required", field)
	}
	return value, nil
}

func jsonInt(document map[string]json.RawMessage, field string) (int, error) {
	var value int
	raw, exists := document[field]
	if !exists || json.Unmarshal(raw, &value) != nil {
		return 0, fmt.Errorf("%s is required", field)
	}
	return value, nil
}

func jsonBool(document map[string]json.RawMessage, field string) (bool, error) {
	var value bool
	raw, exists := document[field]
	if !exists || json.Unmarshal(raw, &value) != nil {
		return false, fmt.Errorf("%s is required", field)
	}
	return value, nil
}
