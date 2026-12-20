// Package e2bclient implements a dependency-light Go client for the standard E2B
// Sandbox Lifecycle REST API, Template Build v2 API, and :49983 envd data plane.
package e2bclient

import (
	"errors"
	"fmt"
	"maps"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	// DefaultEnvdPort is the standard E2B envd daemon port inside sandboxes.
	DefaultEnvdPort = 49983
	// DefaultControlTimeout bounds control-plane HTTP API calls without affecting long streams.
	DefaultControlTimeout = 30 * time.Second
	// DefaultSandboxTimeout is used when Create/Connect omits an explicit timeout.
	DefaultSandboxTimeout = 300 * time.Second
	// DefaultMaxReadFileBytes caps in-memory file downloads via envd GET /files (64 MiB).
	DefaultMaxReadFileBytes int64 = 64 << 20

	metaInstallationID = "fusion.installation_id"
	metaRunID          = "fusion.run_id"
	metaIncarnation    = "fusion.incarnation"
)

var (
	// ErrInvalidArgument indicates invalid caller inputs or configuration.
	ErrInvalidArgument = errors.New("e2bclient: invalid argument")
	// ErrNotFound indicates the target sandbox, template, build, or file does not exist.
	ErrNotFound = errors.New("e2bclient: not found")
	// ErrUnauthorized indicates invalid or missing API or envd access credentials.
	ErrUnauthorized = errors.New("e2bclient: unauthorized")
	// ErrConflict indicates a state conflict (for example, template or state transition lock).
	ErrConflict = errors.New("e2bclient: conflict")
	// ErrRateLimited indicates backend API rate limiting.
	ErrRateLimited = errors.New("e2bclient: rate limited")
	// ErrUnsupportedCapability indicates the configured backend does not support the requested operation.
	ErrUnsupportedCapability = errors.New("e2bclient: unsupported backend capability")
)

// SandboxState mirrors the standard E2B sandbox lifecycle states.
type SandboxState string

const (
	StateRunning SandboxState = "running"
	StatePaused  SandboxState = "paused"
	StateKilling SandboxState = "killing"
)

// Capabilities declares backend-supported features so upper layers never silently degrade semantics.
type Capabilities struct {
	SupportsPauseResume           bool   `json:"supportsPauseResume"`
	SupportsEgressHeaderInjection bool   `json:"supportsEgressHeaderInjection"`
	SupportsPersistentVolumes     bool   `json:"supportsPersistentVolumes"`
	SupportsTemplateBuildV2       bool   `json:"supportsTemplateBuildV2"`
	IsolationRuntime              string `json:"isolationRuntime,omitempty"`
}

// Config configures a Client bound to one E2B-compatible sandbox cluster.
type Config struct {
	APIURL           string
	APIKey           string
	SandboxDomain    string
	DataScheme       string
	DataProxyAddr    string
	EnvdPort         int
	MaxReadFileBytes int64
	DefaultUser      string
	ControlTimeout   time.Duration
	Transport        http.RoundTripper
	Capabilities     Capabilities
}

// NetworkConfig defines optional L3/L4 and L7 egress controls supported by E2B APIs.
type NetworkConfig struct {
	AllowOut      []string `json:"allowOut,omitempty"`
	DenyOut       []string `json:"denyOut,omitempty"`
	AllowPublic   *bool    `json:"allowPublicTraffic,omitempty"`
	MaskRequest   string   `json:"maskRequestHost,omitempty"`
	CustomHeaders any      `json:"headers,omitempty"`
}

// CreateRequest models POST /sandboxes.
type CreateRequest struct {
	TemplateID          string            `json:"templateID"`
	TimeoutSeconds      int               `json:"timeout,omitempty"`
	AutoPause           bool              `json:"autoPause,omitempty"`
	Secure              *bool             `json:"secure,omitempty"`
	AllowInternetAccess *bool             `json:"allow_internet_access,omitempty"`
	Metadata            map[string]string `json:"metadata,omitempty"`
	EnvVars             map[string]string `json:"envVars,omitempty"`
	Network             *NetworkConfig    `json:"network,omitempty"`
}

// IdempotencyKey correlates an E2B sandbox instance with a specific Run attempt incarnation.
type IdempotencyKey struct {
	WorkspaceID        string
	WriterEpoch        uint64
	InstallationID     string
	RunID              string
	SandboxIncarnation int
}

// Validate verifies required idempotency fields are present and positive.
func (k IdempotencyKey) Validate() error {
	if strings.TrimSpace(k.InstallationID) == "" {
		return fmt.Errorf("%w: installation_id is required", ErrInvalidArgument)
	}
	if strings.TrimSpace(k.RunID) == "" {
		return fmt.Errorf("%w: run_id is required", ErrInvalidArgument)
	}
	if k.SandboxIncarnation < 0 {
		return fmt.Errorf("%w: sandbox_incarnation must be non-negative", ErrInvalidArgument)
	}
	return nil
}

// Metadata returns the canonical Fusion metadata map attached to E2B sandboxes.
func (k IdempotencyKey) Metadata() map[string]string {
	m := map[string]string{
		metaInstallationID: strings.TrimSpace(k.InstallationID),
		metaRunID:          strings.TrimSpace(k.RunID),
		metaIncarnation:    strconv.Itoa(k.SandboxIncarnation),
	}
	if k.WorkspaceID != "" {
		m["fusion.workspace_id"] = k.WorkspaceID
		m["fusion.writer_epoch"] = strconv.FormatUint(k.WriterEpoch, 10)
	}
	return m
}

func cloneWithIdempotency(base map[string]string, key IdempotencyKey) map[string]string {
	merged := make(map[string]string, len(base)+3)
	maps.Copy(merged, base)
	maps.Copy(merged, key.Metadata())
	return merged
}

// Sandbox represents an active E2B sandbox returned by Create or Connect.
// Tokens must remain restricted to control-plane memory and encrypted stores.
type Sandbox struct {
	SandboxID          string            `json:"sandboxID"`
	TemplateID         string            `json:"templateID"`
	ClientID           string            `json:"clientID,omitempty"`
	Alias              string            `json:"alias,omitempty"`
	EnvdVersion        string            `json:"envdVersion,omitempty"`
	EnvdAccessToken    string            `json:"envdAccessToken,omitempty"`
	TrafficAccessToken string            `json:"trafficAccessToken,omitempty"`
	Domain             string            `json:"domain,omitempty"`
	Metadata           map[string]string `json:"metadata,omitempty"`
}

// Redacted returns a log-safe copy of Sandbox without access tokens.
func (s Sandbox) Redacted() Sandbox {
	s.EnvdAccessToken = ""
	s.TrafficAccessToken = ""
	if s.Metadata != nil {
		s.Metadata = maps.Clone(s.Metadata)
	}
	return s
}

// EnvdTarget builds a data-plane addressing target from a Sandbox handle.
func (s Sandbox) EnvdTarget(directURL string) EnvdTarget {
	return EnvdTarget{
		SandboxID:          s.SandboxID,
		Domain:             s.Domain,
		DirectURL:          directURL,
		EnvdAccessToken:    s.EnvdAccessToken,
		TrafficAccessToken: s.TrafficAccessToken,
	}
}

// SandboxInfo represents GET /sandboxes and GET /sandboxes/{id} metadata.
type SandboxInfo struct {
	SandboxID   string            `json:"sandboxID"`
	TemplateID  string            `json:"templateID"`
	ClientID    string            `json:"clientID,omitempty"`
	Alias       string            `json:"alias,omitempty"`
	State       SandboxState      `json:"state"`
	CPUCount    int               `json:"cpuCount,omitempty"`
	MemoryMB    int               `json:"memoryMB,omitempty"`
	EnvdVersion string            `json:"envdVersion,omitempty"`
	Domain      string            `json:"domain,omitempty"`
	Metadata    map[string]string `json:"metadata,omitempty"`
	StartedAt   time.Time         `json:"startedAt,omitzero"`
	EndAt       time.Time         `json:"endAt,omitzero"`
}

// EnvdTarget identifies the sandbox envd endpoint and data-plane credentials.
type EnvdTarget struct {
	SandboxID          string
	Domain             string
	Port               int
	DirectURL          string
	Username           string
	EnvdAccessToken    string
	TrafficAccessToken string
}

// TemplateBuildRequest models POST /v2/templates.
type TemplateBuildRequest struct {
	Alias     string `json:"alias,omitempty"`
	FromImage string `json:"fromImage"`
	CPUCount  int    `json:"cpuCount,omitempty"`
	MemoryMB  int    `json:"memoryMB,omitempty"`
	StartCmd  string `json:"startCmd,omitempty"`
	ReadyCmd  string `json:"readyCmd,omitempty"`
	Force     bool   `json:"force,omitempty"`
}

// TemplateBuildTicket is returned when requesting a v2 template build.
type TemplateBuildTicket struct {
	TemplateID string `json:"templateID"`
	BuildID    string `json:"buildID"`
	Public     bool   `json:"public,omitempty"`
}

// BuildStatus represents the status values of an E2B v2 template build.
type BuildStatus string

const (
	BuildStatusBuilding BuildStatus = "building"
	BuildStatusWaiting  BuildStatus = "waiting"
	BuildStatusReady    BuildStatus = "ready"
	BuildStatusError    BuildStatus = "error"
)

// TemplateBuildInfo represents GET /v2/templates/{templateID}/builds/{buildID}/status.
type TemplateBuildInfo struct {
	TemplateID string      `json:"templateID"`
	BuildID    string      `json:"buildID"`
	Status     BuildStatus `json:"status"`
	Reason     string      `json:"reason,omitempty"`
	Logs       []string    `json:"logs,omitempty"`
}

// APIError captures normalized HTTP/ConnectRPC failures without leaking credentials.
type APIError struct {
	Op         string
	StatusCode int
	Code       string
	Message    string
	Err        error
}

// Error formats a concise error message.
func (e *APIError) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("e2bclient %s (status=%d code=%s): %s", e.Op, e.StatusCode, e.Code, e.Message)
	}
	return fmt.Sprintf("e2bclient %s (status=%d code=%s)", e.Op, e.StatusCode, e.Code)
}

// Unwrap returns the underlying sentinel error for errors.Is/As inspection.
func (e *APIError) Unwrap() error {
	return e.Err
}
