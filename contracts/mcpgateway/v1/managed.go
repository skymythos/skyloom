package mcpgateway

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

type ManagedToolScope struct {
	WorkspaceID       string                  `json:"workspaceId"`
	SessionID         string                  `json:"sessionId"`
	ServerName        string                  `json:"serverName"`
	DefaultPolicy     string                  `json:"defaultPolicy"`
	ToolPolicies      map[string]string       `json:"toolPolicies,omitempty"`
	GroupRuntimeScope *GroupRuntimeScope      `json:"groupRuntimeScope,omitempty"`
	LarkCaller        *LarkCallerIdentity     `json:"larkCaller,omitempty"`
	CallerIdentity    *VerifiedCallerIdentity `json:"callerIdentity,omitempty"`
}

type ManagedToolCall struct {
	WorkspaceID      string `json:"workspaceId"`
	SessionID        string `json:"sessionId"`
	ServerName       string `json:"serverName"`
	ToolName         string `json:"toolName"`
	ArgumentsHash    string `json:"argumentsHash"`
	RequiresApproval bool   `json:"requiresApproval"`
}

var managedToolName = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,128}$`)

func validScopeIdentity(values ...string) bool {
	for _, v := range values {
		if v == "" || len(v) > 256 || strings.TrimSpace(v) != v || !utf8.ValidString(v) || strings.IndexFunc(v, unicode.IsControl) >= 0 {
			return false
		}
	}
	return true
}

func (s ManagedToolScope) Valid() bool {
	if !validScopeIdentity(s.WorkspaceID, s.SessionID, s.ServerName) || !validToolDecision(s.DefaultPolicy) || len(s.ToolPolicies) > 1000 {
		return false
	}
	for tool, rule := range s.ToolPolicies {
		if !managedToolName.MatchString(tool) || !validToolDecision(rule) {
			return false
		}
	}
	if s.GroupRuntimeScope != nil && (!s.GroupRuntimeScope.Valid() || s.GroupRuntimeScope.WorkspaceID != s.WorkspaceID) {
		return false
	}
	if s.LarkCaller != nil && !s.LarkCaller.Valid() {
		return false
	}
	if s.CallerIdentity != nil {
		if !s.CallerIdentity.Valid() {
			return false
		}
		if s.CallerIdentity.WorkspaceID != "" && s.CallerIdentity.WorkspaceID != s.WorkspaceID {
			return false
		}
		if s.CallerIdentity.SessionID != "" && s.CallerIdentity.SessionID != s.SessionID {
			return false
		}
	}
	return true
}

func validToolDecision(rule string) bool { return rule == "allow" || rule == "ask" || rule == "deny" }

func (s ManagedToolScope) Policy(name string) string {
	if rule, ok := s.ToolPolicies[name]; ok {
		return rule
	}
	return s.DefaultPolicy
}

func (c ManagedToolCall) Valid() bool {
	if !validScopeIdentity(c.WorkspaceID, c.SessionID, c.ServerName) || !managedToolName.MatchString(c.ToolName) || len(c.ArgumentsHash) != 2*sha256.Size {
		return false
	}
	_, err := hex.DecodeString(c.ArgumentsHash)
	return err == nil
}

var errInvalidArguments = errors.New("invalid MCP tool arguments")

func ToolArgumentsHash(raw json.RawMessage) (string, error) {
	_, hash, err := CanonicalToolCall(raw)
	return hash, err
}

func CanonicalToolCall(raw json.RawMessage) (json.RawMessage, string, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		raw = []byte("{}")
	}
	if raw[0] != '{' || !utf8.Valid(raw) {
		return nil, "", errInvalidArguments
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	v, err := decodeArguments(d, 0)
	if err != nil {
		return nil, "", err
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, "", errInvalidArguments
	}
	canonical, err := json.Marshal(v)
	if err != nil {
		return nil, "", err
	}
	digest := sha256.Sum256(canonical)
	return canonical, hex.EncodeToString(digest[:]), nil
}

func decodeArguments(d *json.Decoder, depth int) (any, error) {
	if depth > 128 {
		return nil, errInvalidArguments
	}
	token, err := d.Token()
	if err != nil {
		return nil, err
	}
	delim, ok := token.(json.Delim)
	if !ok {
		return token, nil
	}
	switch delim {
	case '{':
		return decodeArgumentObject(d, depth)
	case '[':
		arr := []any{}
		for d.More() {
			v, err := decodeArguments(d, depth+1)
			if err != nil {
				return nil, err
			}
			arr = append(arr, v)
		}
		_, err = d.Token()
		return arr, err
	default:
		return nil, errInvalidArguments
	}
}

func decodeArgumentObject(d *json.Decoder, depth int) (any, error) {
	obj := map[string]any{}
	for d.More() {
		key, err := d.Token()
		name, ok := key.(string)
		if err != nil || !ok {
			return nil, errInvalidArguments
		}
		if _, exists := obj[name]; exists {
			return nil, errInvalidArguments
		}
		obj[name], err = decodeArguments(d, depth+1)
		if err != nil {
			return nil, err
		}
	}
	_, err := d.Token()
	return obj, err
}
