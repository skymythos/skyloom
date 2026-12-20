package devspec

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	sandboxsettings "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/settings"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
	"github.com/google/uuid"
)

const ManagedServiceHealthUnknown = "unknown"

type ManagedServiceHealth struct {
	State     string     `json:"state"`
	CheckedAt *time.Time `json:"checkedAt,omitempty"`
	Code      string     `json:"code,omitempty"`
}

type ManagedService struct {
	ID          string               `json:"id"`
	DisplayName string               `json:"displayName"`
	Port        int32                `json:"port"`
	Protocol    string               `json:"protocol"`
	Exposure    string               `json:"exposure"`
	UserVisible bool                 `json:"userVisible"`
	Health      ManagedServiceHealth `json:"health"`
}

// ValidEnvironmentDisplayName validates a single-line personal environment display name (1–63 runes, no control chars).
func ValidEnvironmentDisplayName(name string) bool {
	if name == "" || !utf8.ValidString(name) || utf8.RuneCountInString(name) > 63 {
		return false
	}
	return !strings.ContainsFunc(name, func(r rune) bool {
		return unicode.IsControl(r) || r == '\u2028' || r == '\u2029'
	})
}

func ApplyFallbackLimit(persisted, request, inspected int) int {
	if persisted > 0 {
		return persisted
	}
	return max(request, inspected)
}

func ConfirmDevelopmentResources(
	resources sandbox.ResourceRequirements,
	resolveLimits func(sandbox.ResourceRequirements) (int, int, error),
	errInvalid error,
) (int, int, int, int, error) {
	confirmedCPU, confirmedMemory, err := sandbox.ConfirmedAllocation(resources)
	if err != nil {
		return 0, 0, 0, 0, fmt.Errorf("confirm development resource request: %w", err)
	}
	cpuLimitMillis, memoryLimitMiB, err := resolveLimits(resources)
	if err != nil {
		return 0, 0, 0, 0, err
	}
	if cpuLimitMillis < int(confirmedCPU) || memoryLimitMiB < int(confirmedMemory) {
		return 0, 0, 0, 0, fmt.Errorf("%w: resource limits below requests", errInvalid)
	}
	return int(confirmedCPU), int(confirmedMemory), cpuLimitMillis, memoryLimitMiB, nil
}

func ManagedServicesFromJSON(encoded json.RawMessage) []ManagedService {
	definitions := sandboxsettings.DefaultManagedServices()
	if len(encoded) > 0 {
		if err := json.Unmarshal(encoded, &definitions); err != nil {
			definitions = sandboxsettings.DefaultManagedServices()
		}
	}
	services := make([]ManagedService, 0, len(definitions))
	for _, definition := range definitions {
		services = append(services, ManagedService{
			ID:          definition.ID,
			DisplayName: definition.DisplayName,
			Port:        definition.Port,
			Protocol:    definition.Protocol,
			Exposure:    definition.Exposure,
			UserVisible: definition.UserVisible,
			Health:      ManagedServiceHealth{State: ManagedServiceHealthUnknown},
		})
	}
	return services
}

func ManagedServiceAccessPorts(definitions []sandboxsettings.ManagedServiceDefinition) []sandbox.AccessPort {
	ports := make([]sandbox.AccessPort, 0, len(definitions))
	for _, definition := range definitions {
		exposure := sandbox.AccessInternal
		if definition.Exposure == "node" {
			exposure = sandbox.AccessNode
		}
		ports = append(ports, sandbox.AccessPort{Name: definition.ID, Port: definition.Port, Exposure: exposure})
	}
	return ports
}

func ManagedServicePort(definitions []sandboxsettings.ManagedServiceDefinition, id string) int32 {
	for _, definition := range definitions {
		if definition.ID == id {
			return definition.Port
		}
	}
	for _, definition := range sandboxsettings.DefaultManagedServices() {
		if definition.ID == id {
			return definition.Port
		}
	}
	return 0
}

func ResourcesFor(value string) (sandbox.ResourceRequirements, string, bool) {
	switch strings.TrimSpace(value) {
	case "companion-slim":
		return sandbox.ResourceRequirements{Requests: map[string]string{"cpu": "250m", "memory": "768Mi", "ephemeral-storage": "8Gi"}, Limits: map[string]string{"cpu": "1000m", "memory": "2048Mi", "ephemeral-storage": "8Gi"}}, "companion-slim", true
	case "standard", "":
		return sandbox.ResourceRequirements{Requests: map[string]string{"cpu": "2", "memory": "4Gi", "ephemeral-storage": "8Gi"}, Limits: map[string]string{"cpu": "2", "memory": "4Gi", "ephemeral-storage": "8Gi"}}, "standard", true
	case "enhanced":
		return sandbox.ResourceRequirements{Requests: map[string]string{"cpu": "4", "memory": "8Gi", "ephemeral-storage": "8Gi"}, Limits: map[string]string{"cpu": "4", "memory": "8Gi", "ephemeral-storage": "8Gi"}}, "enhanced", true
	default:
		return sandbox.ResourceRequirements{}, "", false
	}
}

func ResourcesFromTemplate(value sandboxsettings.ResourceTemplate) sandbox.ResourceRequirements {
	return sandbox.ResourceRequirements{
		Requests: map[string]string{"cpu": fmt.Sprintf("%dm", value.CPURequestMillis), "memory": fmt.Sprintf("%dMi", value.MemoryRequestMiB), "ephemeral-storage": "8Gi"},
		Limits:   map[string]string{"cpu": fmt.Sprintf("%dm", value.CPULimitMillis), "memory": fmt.Sprintf("%dMi", value.MemoryLimitMiB), "ephemeral-storage": "8Gi"},
	}
}

func ComputeAmounts(size string) (int, int) {
	switch size {
	case "companion-slim":
		return 250, 768
	case "enhanced":
		return 4000, 8192
	default:
		return 2000, 4096
	}
}

func DevelopmentEnvironmentID(userID, actionID string, errInvalid error) (string, error) {
	actionID = strings.TrimSpace(actionID)
	if actionID != "" {
		validProposal := strings.HasPrefix(actionID, "agent-proposal-") && len(actionID) == len("agent-proposal-")+24
		_, onboardingErr := uuid.Parse(strings.TrimPrefix(actionID, "onboarding-"))
		validOnboarding := strings.HasPrefix(actionID, "onboarding-") && len(actionID) == len("onboarding-")+36 && onboardingErr == nil
		if !validProposal && !validOnboarding {
			return "", fmt.Errorf("%w: actionId", errInvalid)
		}
		digest := sha256.Sum256([]byte(userID + "\x00" + actionID))
		return hex.EncodeToString(digest[:8]), nil
	}
	value := make([]byte, 8)
	if _, err := rand.Read(value); err != nil {
		return "", err
	}
	return hex.EncodeToString(value), nil
}

func DecodeHandle(value string) (sandbox.Handle, error) {
	var handle sandbox.Handle
	if err := json.Unmarshal([]byte(value), &handle); err != nil || handle.ID == "" {
		return sandbox.Handle{}, errors.New("stored development Sandbox handle is invalid")
	}
	return handle, nil
}

func MinutesFromSeconds(seconds *int64) *int {
	if seconds == nil {
		return nil
	}
	minutes := int(*seconds / 60)
	return &minutes
}
