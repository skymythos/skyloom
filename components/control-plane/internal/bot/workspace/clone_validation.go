package conversationworkspace

import (
	"path"
	"regexp"
	"strings"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

var cloneParentPattern = regexp.MustCompile(`^repo-[0-9a-f]{16}$`)
var cloneSCPPattern = regexp.MustCompile(`^(?:[A-Za-z0-9._-]+@)?[A-Za-z0-9.-]+:[^\s?#]+$`)

// RepositoryCloneDirectory validates a clone before its request is persisted.
// It returns the same directory that the runtime reserves, so idempotency and
// active-destination conflicts cannot disagree with the filesystem operation.
func RepositoryCloneDirectory(request RepositoryCloneRequest) (string, error) {
	if !validCloneURL(request.URL) || len(request.ConnectorID) > 128 || strings.ContainsAny(request.ConnectorID, "\x00\r\n") {
		return "", ErrInvalid
	}
	for _, r := range request.URL {
		if r <= 32 || r == 127 {
			return "", ErrInvalid
		}
	}
	if !strings.Contains(request.URL, "://") && !cloneSCPPattern.MatchString(request.URL) {
		return "", ErrInvalid
	}
	remote, err := parseCloneRemote(request.URL)
	if err != nil || remote.Hostname() == "" || remote.Opaque != "" || remote.ForceQuery {
		return "", ErrInvalid
	}
	directory := request.Directory
	if directory == "" {
		directory = strings.TrimSuffix(path.Base(strings.TrimRight(remote.Path, "/")), ".git")
	}
	parts := strings.Split(directory, "/")
	if len(parts) > 2 || (len(parts) == 2 && !cloneParentPattern.MatchString(parts[0])) || !api.ValidRepositoryDirectoryName(parts[len(parts)-1]) {
		return "", ErrInvalid
	}
	branch := request.Branch
	if branch != "" && (branch != strings.TrimSpace(branch) || len(branch) > 255 || strings.HasPrefix(branch, "-") || strings.ContainsAny(branch, "\x00\r\n\t ~^:?*[\\") || strings.Contains(branch, "..") || strings.Contains(branch, "@{") || strings.Contains(branch, "//") || strings.HasPrefix(branch, "/") || strings.HasSuffix(branch, "/") || strings.HasSuffix(branch, ".") || strings.HasSuffix(branch, ".lock")) {
		return "", ErrInvalid
	}
	if remote.Scheme == "ssh" && request.ConnectorID != "" {
		return "", ErrInvalid
	}
	return directory, nil
}
