package application

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/integrations"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/e2bpool"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
)

const (
	defaultE2BSandboxDomain    = "e2b.local"
	defaultE2BTaskClusterID    = "e2b-task-pool"
	defaultE2BTaskTemplateID   = "fusion-task-e2b"
	defaultE2BAgentsClusterID  = "e2b-automation-pool"
	defaultE2BAgentsTemplate   = "fusion-automation-e2b"
	defaultTranscriptPrefix    = "managed-transcripts"
	defaultTranscriptRetention = 30
	defaultE2BPreviewPort      = 3000
)

type managedE2BSettings struct {
	clusters                []e2bpool.ClusterConfig
	taskClusterID           string
	taskTemplateID          string
	agentsClusterID         string
	agentsTemplateID        string
	previewToken            string
	previewDefaultPort      int
	transcriptRetentionDays int
	s3UseMemory             bool
	s3                      transcriptstore.S3Config
}

func loadManagedE2BConfig(lookup func(string) (string, bool)) (managedE2BSettings, error) {
	get := func(name string) string {
		value, _ := lookup(name)
		return strings.TrimSpace(value)
	}
	if raw := get("FUSION_MANAGED_E2B_ENABLED"); strings.EqualFold(raw, "false") || raw == "0" {
		return managedE2BSettings{}, errors.New("FUSION_MANAGED_E2B_ENABLED=false is retired: Task Flow and Automations exclusively use Managed E2B")
	}
	apiKey, err := readManagedE2BAPIKey(get)
	if err != nil {
		return managedE2BSettings{}, err
	}
	settings := managedE2BSettings{
		taskClusterID:           firstNonEmptyValue(get("FUSION_MANAGED_E2B_TASK_CLUSTER_ID"), defaultE2BTaskClusterID),
		taskTemplateID:          firstNonEmptyValue(get("FUSION_MANAGED_E2B_TASK_TEMPLATE_ID"), defaultE2BTaskTemplateID),
		agentsClusterID:         firstNonEmptyValue(get("FUSION_MANAGED_E2B_AGENTS_CLUSTER_ID"), defaultE2BAgentsClusterID),
		agentsTemplateID:        firstNonEmptyValue(get("FUSION_MANAGED_E2B_AGENTS_TEMPLATE_ID"), defaultE2BAgentsTemplate),
		previewToken:            get("FUSION_MANAGED_E2B_PREVIEW_TOKEN"),
		previewDefaultPort:      parseBoundedInt(get("FUSION_MANAGED_E2B_PREVIEW_PORT"), 1, 65535, defaultE2BPreviewPort),
		transcriptRetentionDays: parseBoundedInt(get("FUSION_MANAGED_TRANSCRIPT_RETENTION_DAYS"), 0, 36500, defaultTranscriptRetention),
	}
	settings.clusters, err = parseManagedE2BClusters(get, apiKey, settings)
	if err != nil {
		return managedE2BSettings{}, err
	}
	settings.s3UseMemory, settings.s3 = loadManagedTranscriptS3Config(get)
	return settings, nil
}

func parseBoundedInt(raw string, minVal, maxVal, fallback int) int {
	if raw == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(raw)
	if err != nil || parsed < minVal || parsed > maxVal {
		return fallback
	}
	return parsed
}

func readManagedE2BAPIKey(get func(string) string) (string, error) {
	if path := get("FUSION_MANAGED_E2B_API_KEY_FILE"); path != "" {
		raw, err := os.ReadFile(filepath.Clean(path))
		if err != nil {
			return "", fmt.Errorf("read FUSION_MANAGED_E2B_API_KEY_FILE: %w", err)
		}
		return strings.TrimSpace(string(raw)), nil
	}
	return get("FUSION_MANAGED_E2B_API_KEY"), nil
}

func parseManagedE2BClusters(get func(string) string, apiKey string, settings managedE2BSettings) ([]e2bpool.ClusterConfig, error) {
	if rawJSON := get("FUSION_MANAGED_E2B_CLUSTERS_JSON"); rawJSON != "" {
		return parseManagedE2BClustersJSON(rawJSON, apiKey)
	}
	return buildDefaultE2BClusters(get, apiKey, settings)
}

func parseManagedE2BClustersJSON(rawJSON, apiKey string) ([]e2bpool.ClusterConfig, error) {
	var clusters []e2bpool.ClusterConfig
	if err := json.Unmarshal([]byte(rawJSON), &clusters); err != nil {
		return nil, fmt.Errorf("parse FUSION_MANAGED_E2B_CLUSTERS_JSON: %w", err)
	}
	if len(clusters) == 0 {
		return nil, errors.New("FUSION_MANAGED_E2B_CLUSTERS_JSON must define at least one cluster")
	}
	for i := range clusters {
		if strings.TrimSpace(clusters[i].ClientConfig.APIKey) == "" && apiKey != "" {
			clusters[i].ClientConfig.APIKey = apiKey
		}
	}
	return clusters, nil
}

func buildDefaultE2BClusters(get func(string) string, apiKey string, settings managedE2BSettings) ([]e2bpool.ClusterConfig, error) {
	apiURL := get("FUSION_MANAGED_E2B_API_URL")
	if apiURL == "" {
		return nil, errors.New("FUSION_MANAGED_E2B_API_URL is required for Managed E2B")
	}
	dataProxy := get("FUSION_MANAGED_E2B_DATA_PROXY_ADDR")
	dataScheme := defaultDataScheme(get("FUSION_MANAGED_E2B_DATA_SCHEME"), dataProxy)
	baseClient := e2bclient.Config{
		APIURL:        apiURL,
		APIKey:        apiKey,
		SandboxDomain: firstNonEmptyValue(get("FUSION_MANAGED_E2B_SANDBOX_DOMAIN"), defaultE2BSandboxDomain),
		DataProxyAddr: dataProxy,
		DataScheme:    dataScheme,
		DefaultUser:   firstNonEmptyValue(get("FUSION_MANAGED_E2B_ENVD_USER"), "fusion"),
		Capabilities: e2bclient.Capabilities{
			SupportsPauseResume: strings.EqualFold(get("FUSION_MANAGED_E2B_SUPPORTS_PAUSE"), "true"),
		},
	}
	clusters := []e2bpool.ClusterConfig{{
		ClusterID:       settings.taskClusterID,
		Role:            e2bpool.RoleTask,
		DefaultTemplate: settings.taskTemplateID,
		ClientConfig:    baseClient,
	}}
	if settings.agentsClusterID != settings.taskClusterID {
		clusters = append(clusters, e2bpool.ClusterConfig{
			ClusterID:       settings.agentsClusterID,
			Role:            e2bpool.RoleAutomation,
			DefaultTemplate: settings.agentsTemplateID,
			ClientConfig:    baseClient,
		})
	}
	return clusters, nil
}

func defaultDataScheme(explicit, dataProxy string) string {
	if explicit != "" {
		return explicit
	}
	if dataProxy != "" {
		return "http"
	}
	return "https"
}

func loadManagedTranscriptS3Config(get func(string) string) (bool, transcriptstore.S3Config) {
	if strings.EqualFold(get("FUSION_MANAGED_TRANSCRIPT_S3_MEMORY"), "true") {
		return true, transcriptstore.S3Config{}
	}
	rawEndpoint := get("FUSION_MANAGED_TRANSCRIPT_S3_ENDPOINT")
	insecure := strings.EqualFold(get("FUSION_MANAGED_TRANSCRIPT_S3_SECURE"), "false") || get("FUSION_MANAGED_TRANSCRIPT_S3_SECURE") == "0"
	if rawEndpoint == "" {
		rawEndpoint = get("FUSION_CAPABILITY_S3_ENDPOINT")
		capSecure := get("FUSION_CAPABILITY_S3_SECURE")
		insecure = strings.EqualFold(capSecure, "false") || capSecure == "0"
	}
	usePathStyle := integrations.ResolveS3UsePathStyle(get("FUSION_MANAGED_TRANSCRIPT_S3_USE_PATH_STYLE"), rawEndpoint)
	return false, transcriptstore.S3Config{
		Endpoint:        normalizeS3EndpointURL(rawEndpoint, insecure),
		Bucket:          firstNonEmptyValue(get("FUSION_MANAGED_TRANSCRIPT_S3_BUCKET"), get("FUSION_CAPABILITY_S3_BUCKET")),
		Prefix:          firstNonEmptyValue(get("FUSION_MANAGED_TRANSCRIPT_S3_PREFIX"), defaultTranscriptPrefix),
		Region:          firstNonEmptyValue(get("FUSION_MANAGED_TRANSCRIPT_S3_REGION"), get("FUSION_CAPABILITY_S3_REGION"), "us-east-1"),
		AccessKeyID:     firstNonEmptyValue(get("FUSION_MANAGED_TRANSCRIPT_S3_ACCESS_KEY"), get("FUSION_CAPABILITY_S3_ACCESS_KEY")),
		SecretAccessKey: firstNonEmptyValue(get("FUSION_MANAGED_TRANSCRIPT_S3_SECRET_KEY"), get("FUSION_CAPABILITY_S3_SECRET_KEY")),
		SessionToken:    firstNonEmptyValue(get("FUSION_MANAGED_TRANSCRIPT_S3_SESSION_TOKEN"), get("FUSION_CAPABILITY_S3_SESSION_TOKEN")),
		UsePathStyle:    usePathStyle,
	}
}

func normalizeS3EndpointURL(raw string, insecure bool) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.HasPrefix(trimmed, "http://") || strings.HasPrefix(trimmed, "https://") {
		return trimmed
	}
	if insecure {
		return "http://" + trimmed
	}
	return "https://" + trimmed
}

func firstNonEmptyValue(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
