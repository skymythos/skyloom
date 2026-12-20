package sandboxaccessv1semantic

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	pathpkg "path"
	"slices"
	"strconv"
	"strings"
	"time"

	sandboxaccessv1 "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/sandboxaccess/v1"
	"google.golang.org/protobuf/proto"
)

const tokenPrefix = "sandboxaccessv1."

var (
	ErrInvalidToken = errors.New("invalid Sandbox access token")
	ErrExpiredToken = errors.New("expired Sandbox access token")
)

type Sealer struct {
	aead cipher.AEAD
	now  func() time.Time
}

func NewSealer(key []byte) (*Sealer, error) {
	if len(key) != 32 {
		return nil, errors.New("Sandbox access key must contain exactly 32 bytes")
	}
	block, err := aes.NewCipher(append([]byte(nil), key...))
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Sealer{aead: aead, now: time.Now}, nil
}

func (s *Sealer) Seal(grant *sandboxaccessv1.SandboxAccessGrant) (string, error) {
	if s == nil || s.aead == nil || validateGrant(grant, s.now()) != nil {
		return "", ErrInvalidToken
	}
	payload, err := proto.MarshalOptions{Deterministic: true}.Marshal(grant)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, s.aead.NonceSize())
	if _, err = io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	sealed := s.aead.Seal(nonce, nonce, payload, []byte(tokenPrefix))
	return tokenPrefix + base64.RawURLEncoding.EncodeToString(sealed), nil
}

func (s *Sealer) Open(token string) (*sandboxaccessv1.SandboxAccessGrant, error) {
	if s == nil || s.aead == nil || !strings.HasPrefix(token, tokenPrefix) {
		return nil, ErrInvalidToken
	}
	sealed, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(token, tokenPrefix))
	if err != nil || len(sealed) <= s.aead.NonceSize() {
		return nil, ErrInvalidToken
	}
	nonce := sealed[:s.aead.NonceSize()]
	payload, err := s.aead.Open(nil, nonce, sealed[s.aead.NonceSize():], []byte(tokenPrefix))
	if err != nil {
		return nil, ErrInvalidToken
	}
	grant := new(sandboxaccessv1.SandboxAccessGrant)
	if err = proto.Unmarshal(payload, grant); err != nil {
		return nil, ErrInvalidToken
	}
	if err = validateGrant(grant, s.now()); err != nil {
		return nil, err
	}
	return grant, nil
}

func validateGrant(grant *sandboxaccessv1.SandboxAccessGrant, now time.Time) error {
	if grant == nil || grant.GetGrantId() == "" || grant.GetSubjectId() == "" || grant.GetWorkspaceId() == "" || grant.GetTaskId() == "" || grant.GetRuntimeGeneration() == 0 || grant.GetIssuedAtUnixMillis() <= 0 || grant.GetExpiresAtUnixMillis() <= 0 || strings.ContainsAny(grant.GetGrantId()+grant.GetSubjectId()+grant.GetWorkspaceId()+grant.GetTaskId(), "\r\n/\\") {
		return ErrInvalidToken
	}
	if len(grant.GetAllowedApps()) != 1 {
		return ErrInvalidToken
	}
	seen := make(map[sandboxaccessv1.SandboxApp]struct{}, len(grant.GetAllowedApps()))
	for _, app := range grant.GetAllowedApps() {
		if app != sandboxaccessv1.SandboxApp_SANDBOX_APP_AGENT && app != sandboxaccessv1.SandboxApp_SANDBOX_APP_TERMINAL && app != sandboxaccessv1.SandboxApp_SANDBOX_APP_SESSION_TERMINAL {
			return ErrInvalidToken
		}
		if _, exists := seen[app]; exists {
			return ErrInvalidToken
		}
		seen[app] = struct{}{}
	}
	if !ValidAppTarget(grant.GetAllowedApps()[0], grant.GetTarget()) {
		return ErrInvalidToken
	}
	issued := time.UnixMilli(grant.GetIssuedAtUnixMillis())
	expires := time.UnixMilli(grant.GetExpiresAtUnixMillis())
	if !expires.After(issued) || expires.Sub(issued) > 15*time.Minute || now.Before(issued.Add(-30*time.Second)) {
		return ErrInvalidToken
	}
	if !now.Before(expires) {
		return ErrExpiredToken
	}
	return nil
}

func TaskPath(grant *sandboxaccessv1.SandboxAccessGrant) string {
	if grant == nil {
		return ""
	}
	return TaskPathFor(grant.GetWorkspaceId(), grant.GetTaskId())
}

func TaskPathFor(workspaceID, taskID string) string {
	if strings.TrimSpace(workspaceID) == "" || strings.TrimSpace(taskID) == "" || strings.ContainsAny(workspaceID+taskID, "\r\n/\\") {
		return ""
	}
	return fmt.Sprintf("/sandboxes/%s/%s/", workspaceID, taskID)
}

func AppPath(grant *sandboxaccessv1.SandboxAccessGrant, app sandboxaccessv1.SandboxApp) string {
	name := AppName(app)
	if grant == nil || name == "" {
		return ""
	}
	return TaskPath(grant) + name + "/"
}

func AppName(app sandboxaccessv1.SandboxApp) string {
	switch app {
	case sandboxaccessv1.SandboxApp_SANDBOX_APP_AGENT:
		return "agent"
	case sandboxaccessv1.SandboxApp_SANDBOX_APP_TERMINAL:
		return "terminal"
	case sandboxaccessv1.SandboxApp_SANDBOX_APP_SESSION_TERMINAL:
		return "session-terminal"
	default:
		return ""
	}
}

// GrantedPath is the narrowest public route sealed into a grant. Callers may
// request resources below this prefix but cannot switch app or Attempt target.
func GrantedPath(grant *sandboxaccessv1.SandboxAccessGrant, app sandboxaccessv1.SandboxApp) string {
	if !Allows(grant, app) || !ValidAppTarget(app, grant.GetTarget()) {
		return ""
	}
	return AppPath(grant, app) + grant.GetTarget()
}

// AgentTarget is the task-relative route for one immutable runtime/stage
// attempt. It contains no query or authority component.
func AgentTarget(runtimeGeneration uint64, workNodeID string, attempt uint32) string {
	workNodeID = strings.TrimSpace(workNodeID)
	if runtimeGeneration == 0 || attempt == 0 || !validRouteSegment(workNodeID) {
		return ""
	}
	return fmt.Sprintf("g/%d/worknodes/%s/attempts/%d/", runtimeGeneration, workNodeID, attempt)
}

func ValidAppTarget(app sandboxaccessv1.SandboxApp, target string) bool {
	if target == "" {
		return app != sandboxaccessv1.SandboxApp_SANDBOX_APP_SESSION_TERMINAL
	}
	if (app != sandboxaccessv1.SandboxApp_SANDBOX_APP_AGENT && app != sandboxaccessv1.SandboxApp_SANDBOX_APP_SESSION_TERMINAL) || !strings.HasSuffix(target, "/") || strings.Contains(target, "\\") {
		return false
	}
	parts := strings.Split(strings.TrimSuffix(target, "/"), "/")
	if len(parts) != 6 || parts[0] != "g" || parts[2] != "worknodes" || parts[4] != "attempts" || !validRouteSegment(parts[3]) {
		return false
	}
	generation, generationErr := strconv.ParseUint(parts[1], 10, 64)
	attempt, attemptErr := strconv.ParseUint(parts[5], 10, 32)
	return generationErr == nil && attemptErr == nil && generation > 0 && attempt > 0 && AgentTarget(generation, parts[3], uint32(attempt)) == target
}

func validRouteSegment(value string) bool {
	if value == "" || value == "." || value == ".." {
		return false
	}
	for _, character := range value {
		if character >= 'a' && character <= 'z' || character >= 'A' && character <= 'Z' || character >= '0' && character <= '9' || character == '-' || character == '_' || character == '.' {
			continue
		}
		return false
	}
	return true
}

func Allows(grant *sandboxaccessv1.SandboxAccessGrant, app sandboxaccessv1.SandboxApp) bool {
	return grant != nil && slices.Contains(grant.GetAllowedApps(), app)
}

func AppFromPath(grant *sandboxaccessv1.SandboxAccessGrant, path string) (sandboxaccessv1.SandboxApp, bool) {
	clean := pathpkg.Clean(path)
	if strings.HasSuffix(path, "/") && clean != "/" {
		clean += "/"
	}
	if path == "" || clean != path || strings.Contains(path, "\\") {
		return sandboxaccessv1.SandboxApp_SANDBOX_APP_UNSPECIFIED, false
	}
	for _, app := range []sandboxaccessv1.SandboxApp{sandboxaccessv1.SandboxApp_SANDBOX_APP_AGENT, sandboxaccessv1.SandboxApp_SANDBOX_APP_TERMINAL, sandboxaccessv1.SandboxApp_SANDBOX_APP_SESSION_TERMINAL} {
		if prefix := GrantedPath(grant, app); prefix != "" && strings.HasPrefix(path, prefix) {
			return app, true
		}
	}
	return sandboxaccessv1.SandboxApp_SANDBOX_APP_UNSPECIFIED, false
}
