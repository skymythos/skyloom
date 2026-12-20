package agentsession

import (
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

const gitCredentialEnvironment = "FUSION_AGENT_GIT_CREDENTIALS"
const gitCredentialHelperEnvironment = "FUSION_AGENT_GIT_CREDENTIAL_HELPER"

// gitCredentialHelperSource contains no credentials. The current authorized
// set is supplied to the child process in gitCredentialEnvironment.
const gitCredentialHelperSource = `#!/usr/bin/env python3
import json
import os
import sys
from urllib.parse import unquote, urlsplit

def authority(value):
    parsed = urlsplit("https://" + value)
    if parsed.scheme != "https" or not parsed.hostname or parsed.username is not None or parsed.password is not None or parsed.path not in ("", "/") or parsed.query or parsed.fragment:
        return None
    try:
        port = parsed.port or 443
    except ValueError:
        return None
    return parsed.hostname.lower(), port

def clean_path(value):
    try:
        decoded = unquote(value or "").strip("/")
    except Exception:
        return None
    parts = decoded.split("/") if decoded else []
    if any(part in (".", "..") or "\\" in part or "\x00" in part for part in parts):
        return None
    return "/".join(parts)

def scope(value):
    try:
        parsed = urlsplit(value)
        if parsed.scheme != "https" or not parsed.hostname or parsed.username is not None or parsed.password is not None or parsed.query or parsed.fragment:
            return None
        port = parsed.port or 443
    except (TypeError, ValueError):
        return None
    path = clean_path(parsed.path)
    if path is None:
        return None
    return parsed.hostname.lower(), port, path

if len(sys.argv) < 2 or sys.argv[1] != "get":
    sys.exit(0)

request = {}
for line in sys.stdin:
    line = line.rstrip("\r\n")
    if not line:
        break
    if "=" in line:
        key, value = line.split("=", 1)
        request[key] = value

if request.get("protocol") != "https":
    sys.exit(0)
target = authority(request.get("host", ""))
path = clean_path(request.get("path", ""))
if target is None or path is None:
    sys.exit(0)

try:
    credentials = json.loads(os.environ.get("FUSION_AGENT_GIT_CREDENTIALS", "[]"))
except Exception:
    sys.exit(0)

matches = []
for credential in credentials:
    parsed = scope(credential.get("scopeUrl", ""))
    if parsed is None or target != parsed[:2]:
        continue
    prefix = parsed[2]
    if prefix and path != prefix and not path.startswith(prefix + "/"):
        continue
    requested_username = request.get("username", "")
    username = credential.get("username", "")
    if requested_username and requested_username != username:
        continue
    matches.append(credential)

if len(matches) != 1:
    sys.exit(0)
credential = matches[0]
sys.stdout.write("username=" + credential["username"] + "\n")
sys.stdout.write("password=" + credential["token"] + "\n")
`

func (m *Manager) gitCredentialHelperPath() string {
	return filepath.Join(m.cfg.Root, ".agent-sessions", "git-credential-helper.py")
}

func (m *Manager) prepareGitCredentialHelper() error {
	directory := filepath.Dir(m.gitCredentialHelperPath())
	temporary, err := os.CreateTemp(directory, ".git-credential-helper-*")
	if err != nil {
		return err
	}
	temporaryPath := temporary.Name()
	defer os.Remove(temporaryPath)
	if err := temporary.Chmod(0700); err != nil {
		_ = temporary.Close()
		return err
	}
	if _, err := temporary.WriteString(gitCredentialHelperSource); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Sync(); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	return os.Rename(temporaryPath, m.gitCredentialHelperPath())
}

func gitConfigParameters(values ...string) string {
	quoted := make([]string, 0, len(values))
	for _, value := range values {
		quoted = append(quoted, "'"+strings.ReplaceAll(value, "'", "'\\''")+"'")
	}
	return strings.Join(quoted, " ")
}

func validateGitCredentials(credentials []agentbotv1.GitCredential) error {
	if len(credentials) > 64 {
		return errors.New("too many Git credentials")
	}
	seen := make(map[string]struct{}, len(credentials))
	for _, credential := range credentials {
		if len(credential.Token) < 4 || len(credential.Token) > 16<<10 || credential.Username == "" || len(credential.Username) > 1024 || credential.Identity == "" || len(credential.Identity) > 2048 || len(credential.ScopeURL) > 8192 {
			return errors.New("invalid Git credential")
		}
		if strings.ContainsAny(credential.Username+credential.Token+credential.Identity, "\x00\r\n") {
			return errors.New("invalid Git credential")
		}
		parsed, err := url.Parse(credential.ScopeURL)
		if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.Hostname() == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
			return errors.New("invalid Git credential scope")
		}
		if port := parsed.Port(); port != "" {
			value, err := strconv.Atoi(port)
			if err != nil || value < 1 || value > 65535 {
				return errors.New("invalid Git credential scope port")
			}
		}
		if _, err := url.ParseRequestURI(credential.ScopeURL); err != nil {
			return errors.New("invalid Git credential scope")
		}
		path, err := url.PathUnescape(parsed.EscapedPath())
		if err != nil || strings.Contains(path, "\\") {
			return errors.New("invalid Git credential scope path")
		}
		for _, part := range strings.Split(strings.Trim(path, "/"), "/") {
			if part == "." || part == ".." || strings.ContainsRune(part, 0) {
				return errors.New("invalid Git credential scope path")
			}
		}
		host := strings.ToLower(parsed.Hostname())
		port := parsed.Port()
		if port == "" {
			port = "443"
		}
		identity := host + "\x00" + port + "\x00" + strings.Trim(path, "/")
		if _, exists := seen[identity]; exists {
			return errors.New("duplicate Git credential scope")
		}
		seen[identity] = struct{}{}
	}
	return nil
}
