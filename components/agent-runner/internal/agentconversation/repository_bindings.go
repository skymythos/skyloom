package agentconversation

import (
	"encoding/hex"
	"net/url"
	"path"
	"strings"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func validRepositoryBindings(bindings []api.RepositoryBinding) bool {
	if len(bindings) > 20 {
		return false
	}
	seen := map[string]bool{}
	for _, binding := range bindings {
		if !validRepositoryBinding(binding) || seen[binding.RepositoryURL] {
			return false
		}
		seen[binding.RepositoryURL] = true
	}
	return true
}

func validRepositoryBinding(binding api.RepositoryBinding) bool {
	return validID(binding.ConnectorID) && binding.FullName != "" && binding.Provider != "" && validRepositoryBindingURL(binding.RepositoryURL) && validRepositoryBindingDirectory(binding.Directory) && (binding.DirectoryName == "" || api.ValidRepositoryDirectoryName(binding.DirectoryName) && binding.DirectoryName == path.Base(binding.Directory))
}

func validRepositoryBindingURL(raw string) bool {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || parsed.ForceQuery {
		return false
	}
	return parsed.Scheme == "https" || parsed.Scheme == "http"
}

func validRepositoryBindingDirectory(directory string) bool {
	parts := strings.Split(directory, "/")
	if len(parts) > 2 || !strings.HasPrefix(parts[0], "repo-") || len(parts[0]) != 21 || parts[0] != strings.ToLower(parts[0]) {
		return false
	}
	if _, err := hex.DecodeString(strings.TrimPrefix(parts[0], "repo-")); err != nil {
		return false
	}
	return len(parts) == 1 || api.ValidRepositoryDirectoryName(parts[1])
}

func validLocalDirectoryBindings(bindings []api.LocalDirectoryBinding) bool {
	if len(bindings) > 20 {
		return false
	}
	seen := make(map[string]struct{}, len(bindings))
	for _, binding := range bindings {
		if !api.ValidLocalDirectoryBinding(binding) {
			return false
		}
		key := strings.ToLower(strings.TrimRight(strings.ReplaceAll(binding.Path, "\\", "/"), "/"))
		if _, dup := seen[key]; dup {
			return false
		}
		seen[key] = struct{}{}
	}
	return true
}
