// Package localconnector 管理轻量云电脑（companion）与用户本机 local-connector 的配对、目录授权与 WSS 控制隧道。
package localconnector

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"path"
	"slices"
	"strings"
	"time"
)

const (
	StateUnpaired            = "unpaired"
	StateOffline             = "offline"
	StateOnline              = "online"
	StateDisabledWorkstation = "disabled_workstation"

	TierCompanion   = "companion"
	TierWorkstation = "workstation"

	pairingTTL            = 5 * time.Minute
	importStagingTTL      = 30 * time.Minute
	maxImportStagingItems = 256
)

var (
	ErrInvalid                 = errors.New("invalid local-connector request")
	ErrUnauthorized            = errors.New("unauthorized local-connector device")
	ErrNotFound                = errors.New("local-connector binding not found")
	ErrRevisionConflict        = errors.New("local-connector workspaces revision conflict")
	ErrOffline                 = errors.New("local-connector is offline")
	ErrWorkstationMutuallyExcl = errors.New("local-connector is disabled on workstation tier")
	ErrForbiddenDirectory      = errors.New("directory violates local-connector security red lines")
	ErrPairingInvalid          = errors.New("pairing code is invalid or expired")
	ErrHeadlessEnvironment     = errors.New("local host has no desktop GUI for native folder picker")
	ErrUnsupportedMethod       = errors.New("local-connector method is unsupported")
	ErrUnavailable             = errors.New("local-connector service unavailable")
)

type DispatchedDirectory struct {
	ID           string     `json:"id"`
	Path         string     `json:"path"`
	Label        string     `json:"label"`
	Branch       string     `json:"branch,omitempty"`
	AuthorizedAt *time.Time `json:"authorizedAt,omitempty"`
}

type Status struct {
	State                  string                `json:"state"`
	EnvironmentTier        string                `json:"environmentTier"`
	Paired                 bool                  `json:"paired"`
	Online                 bool                  `json:"online"`
	DeviceID               string                `json:"deviceId,omitempty"`
	DeviceName             string                `json:"deviceName,omitempty"`
	OS                     string                `json:"os,omitempty"`
	Arch                   string                `json:"arch,omitempty"`
	Version                string                `json:"version,omitempty"`
	Revision               uint64                `json:"revision"`
	LastSeenAt             *time.Time            `json:"lastSeenAt,omitempty"`
	DisabledReason         string                `json:"disabledReason,omitempty"`
	BrowserMode            string                `json:"browserMode,omitempty"`
	DesktopVSCodeAvailable bool                  `json:"desktopVSCodeAvailable,omitempty"`
	VSCodeWebAvailable     bool                  `json:"vscodeWebAvailable,omitempty"`
	VSCodeWebSource        string                `json:"vscodeWebSource,omitempty"`
	DispatchedDirectories  []DispatchedDirectory `json:"dispatchedDirectories"`
}

type PairingCode struct {
	Code      string    `json:"code"`
	ExpiresAt time.Time `json:"expiresAt"`
}

type DeviceMeta struct {
	DeviceID   string `json:"deviceId"`
	DeviceName string `json:"deviceName"`
	OS         string `json:"os"`
	Arch       string `json:"arch"`
	Version    string `json:"version"`
}

type ExchangeResult struct {
	DeviceID   string `json:"deviceId"`
	Token      string `json:"token"`
	TunnelPath string `json:"tunnelPath"`
}

type PickedDirectory struct {
	Cancelled                bool   `json:"cancelled"`
	HeadlessFallbackRequired bool   `json:"headlessFallbackRequired"`
	Path                     string `json:"path,omitempty"`
	Label                    string `json:"label,omitempty"`
	Branch                   string `json:"branch,omitempty"`
}

type BrowseDirectoryEntry struct {
	Name   string `json:"name"`
	Path   string `json:"path"`
	Branch string `json:"branch,omitempty"`
}

type BrowseDirectoriesResult struct {
	ParentPath  string                 `json:"parentPath"`
	CurrentPath string                 `json:"currentPath"`
	Entries     []BrowseDirectoryEntry `json:"entries"`
}

type Binding struct {
	UserID                string
	DeviceID              string
	DeviceName            string
	OS                    string
	Arch                  string
	Version               string
	TokenHash             string
	DispatchedDirectories []DispatchedDirectory
	Revision              uint64
	Online                bool
	LastSeenAt            *time.Time
	DisabledReason        string
	CreatedAt             time.Time
	UpdatedAt             time.Time
}

type ImportStaging struct {
	UserID     string
	StagingID  string
	DeviceName string
	ItemCount  int
	Manifest   json.RawMessage
	CreatedAt  time.Time
	ExpiresAt  time.Time
}

type ImportStagingReceipt struct {
	StagingID  string    `json:"stagingId"`
	DeviceName string    `json:"deviceName"`
	ItemCount  int       `json:"itemCount"`
	CreatedAt  time.Time `json:"createdAt"`
	ExpiresAt  time.Time `json:"expiresAt"`
}

type ImportStagingStatus struct {
	Available  bool            `json:"available"`
	StagingID  string          `json:"stagingId,omitempty"`
	DeviceName string          `json:"deviceName,omitempty"`
	ItemCount  *int            `json:"itemCount,omitempty"`
	CreatedAt  *time.Time      `json:"createdAt,omitempty"`
	ExpiresAt  *time.Time      `json:"expiresAt,omitempty"`
	Manifest   json.RawMessage `json:"manifest,omitempty"`
}

func hashSecret(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func randomHexToken(byteLen int) (string, error) {
	buf := make([]byte, byteLen)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

// ValidateDirectoryPath 在控制面复核本机目录白名单红线：拒绝系统根、家目录根以及高敏凭据目录。
func ValidateDirectoryPath(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", ErrForbiddenDirectory
	}
	normalized := strings.ReplaceAll(trimmed, "\\", "/")
	if normalized == "~" || normalized == "~/" || normalized == "/" || isWindowsDriveRoot(normalized) {
		return "", ErrForbiddenDirectory
	}
	if !strings.HasPrefix(normalized, "/") && !strings.HasPrefix(normalized, "~/") && !hasWindowsDrivePrefix(normalized) {
		return "", ErrForbiddenDirectory
	}
	cleaned := cleanPosixish(normalized)
	if isBlockedDirectory(cleaned) {
		return "", ErrForbiddenDirectory
	}
	return trimmed, nil
}

func ValidateDispatchedDirectories(dirs []DispatchedDirectory, now time.Time) ([]DispatchedDirectory, error) {
	seen := make(map[string]struct{}, len(dirs))
	out := make([]DispatchedDirectory, 0, len(dirs))
	for _, dir := range dirs {
		validatedPath, err := ValidateDirectoryPath(dir.Path)
		if err != nil {
			return nil, err
		}
		key := strings.ToLower(strings.TrimRight(strings.ReplaceAll(validatedPath, "\\", "/"), "/"))
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		id := strings.TrimSpace(dir.ID)
		if id == "" {
			id = "dir-" + hashSecret(key)[:12]
		}
		label := strings.TrimSpace(dir.Label)
		if label == "" {
			label = path.Base(strings.TrimRight(strings.ReplaceAll(validatedPath, "\\", "/"), "/"))
		}
		ts := dir.AuthorizedAt
		if ts == nil {
			copyNow := now.UTC()
			ts = &copyNow
		}
		out = append(out, DispatchedDirectory{
			ID: id, Path: validatedPath, Label: label,
			Branch: strings.TrimSpace(dir.Branch), AuthorizedAt: ts,
		})
	}
	return out, nil
}

func isWindowsDriveRoot(p string) bool {
	return len(p) >= 2 && len(p) <= 3 && ((p[0] >= 'A' && p[0] <= 'Z') || (p[0] >= 'a' && p[0] <= 'z')) && p[1] == ':' && (len(p) == 2 || p[2] == '/')
}

func hasWindowsDrivePrefix(p string) bool {
	return len(p) >= 4 && ((p[0] >= 'A' && p[0] <= 'Z') || (p[0] >= 'a' && p[0] <= 'z')) && p[1] == ':' && p[2] == '/'
}

func cleanPosixish(normalized string) string {
	if rest, ok := strings.CutPrefix(normalized, "~/"); ok {
		return "~/" + strings.TrimPrefix(path.Clean("/"+rest), "/")
	}
	if hasWindowsDrivePrefix(normalized) {
		return strings.ToLower(normalized[:2]) + path.Clean(normalized[2:])
	}
	return path.Clean(normalized)
}

func isBlockedDirectory(cleaned string) bool {
	lower := strings.ToLower(cleaned)
	if slices.Contains([]string{"/", "~"}, lower) || hasBlockedSystemPrefix(lower) {
		return true
	}
	if hasBlockedCredentialSegment(lower) {
		return true
	}
	return isUserHomeRoot(lower)
}

func hasBlockedSystemPrefix(lower string) bool {
	blockedPrefixes := []string{"/etc", "/system", "/usr", "/var/log", "/var/run", "/var/db", "/var/root", "/bin", "/sbin", "/lib", "/lib64", "/private/etc", "/private/var/log", "/private/var/run", "/private/var/db", "/private/var/root", "c:/windows", "c:/program files", "c:/program files (x86)"}
	for _, prefix := range blockedPrefixes {
		if lower == prefix || strings.HasPrefix(lower, prefix+"/") {
			return true
		}
	}
	return false
}

func hasBlockedCredentialSegment(lower string) bool {
	for seg := range strings.SplitSeq(lower, "/") {
		switch seg {
		case ".ssh", ".aws", ".kube", ".gnupg", ".docker", ".skymythos", ".skybot", "keychains":
			return true
		}
	}
	return strings.Contains(lower, "/.config/gcloud") || strings.Contains(lower, "/library/keychains") || strings.Contains(lower, "/google/chrome/user data")
}

func isUserHomeRoot(lower string) bool {
	return (strings.HasPrefix(lower, "/users/") || strings.HasPrefix(lower, "/home/")) && strings.Count(lower, "/") <= 2
}
