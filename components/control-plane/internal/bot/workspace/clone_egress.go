package conversationworkspace

import (
	"net/url"
	"strings"
)

// parseCloneRemote normalizes Git's SCP syntax for repository validation.
func parseCloneRemote(value string) (*url.URL, error) {
	if strings.Contains(value, "://") {
		return url.Parse(value)
	}
	host, repository, ok := strings.Cut(value, ":")
	if !ok {
		return nil, ErrInvalid
	}
	return url.Parse("ssh://" + host + "/" + repository)
}
