package projectide

import (
	"errors"
	"net/url"

	projectideaccess "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/access/projectide"
)

func parseOrigin(raw string) (*url.URL, error) {
	u, e := url.Parse(raw)
	if e != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") || (u.Scheme != "https" && u.Scheme != "http") {
		return nil, errors.New("IDE origins must be absolute HTTP(S) origins")
	}
	u.Path = ""
	return u, nil
}

func accessScope(sc scope) projectideaccess.Scope {
	return projectideaccess.Scope{Workspace: sc.workspace, Conversation: sc.conversation}
}

func (s *Service) Close() { s.registry.Close() }
