package application

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/records"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/projectmemory"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
)

// 项目正文与开发环境的生命周期分离。主密钥只留在控制面，开发机仅收到
// 自己的派生凭据；内部监听端口不挂载到公共 Console 路由。
type projectMemoryRuntime struct {
	backend  *projectmemory.StoreBackend
	store    store.Store
	records  *records.Store
	epoch    time.Time
	guard    projectmemory.ScopeAuthorizer
	server   *http.Server
	endpoint string
	master   []byte
}

func newProjectMemoryRuntime(ctx context.Context, memStore store.Store, records *records.Store, endpoint, tokenFile, address string) (*projectMemoryRuntime, error) {
	endpoint, tokenFile = strings.TrimSpace(endpoint), strings.TrimSpace(tokenFile)
	if !configuredProjectMemory(memStore, records, endpoint, tokenFile) {
		return nil, errors.New("project memory requires a memory store, records, endpoint and master token file")
	}
	if !validMemoryEndpoint(endpoint) {
		return nil, errors.New("invalid project memory endpoint")
	}
	master, err := readMemoryServiceToken(tokenFile)
	if err != nil {
		return nil, err
	}
	backend, err := projectmemory.NewStoreBackend(memStore, records.WithMemoryLock)
	if err != nil {
		return nil, err
	}
	epoch, err := records.MemoryEpoch(ctx)
	if err != nil {
		return nil, err
	}
	runtime := &projectMemoryRuntime{backend: backend, store: memStore, records: records, epoch: epoch, endpoint: strings.TrimRight(endpoint, "/"), master: master}
	handler, err := projectmemory.NewAuthorizedHTTPHandler(backend, master, func(ctx context.Context, scope projectmemory.Scope) error {
		if runtime.guard == nil {
			return projectmemory.ErrUnavailable
		}
		return runtime.guard(ctx, scope)
	})
	if err != nil {
		return nil, err
	}
	if address == "" {
		address = ":8085"
	}
	server := &http.Server{Addr: address, Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16 << 10}
	runtime.server = server
	return runtime, nil
}

func (r *projectMemoryRuntime) tokenForUser(userID string) (string, error) {
	return projectmemory.TokenForUser(r.master, userID)
}

func readMemoryServiceToken(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, errors.New("memory service token file unavailable")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0007 != 0 || info.Size() > 4096 {
		return nil, errors.New("memory service token must be a private regular file")
	}
	data, err := io.ReadAll(io.LimitReader(f, 4097))
	if err != nil || len(data) > 4096 {
		return nil, errors.New("memory service token file unreadable")
	}
	token := strings.TrimSpace(string(data))
	if len(token) < 32 {
		return nil, errors.New("memory service token must contain at least 32 characters")
	}
	return []byte(token), nil
}

func projectMemoryAccess(identities *identity.Service) projectmemory.ScopeAuthorizer {
	return func(ctx context.Context, scope projectmemory.Scope) error {
		if identities == nil {
			return projectmemory.ErrUnavailable
		}
		principal, err := identities.ResolveActivePrincipal(ctx, scope.UserID)
		if err != nil {
			return projectmemory.ErrUnavailable
		}
		if principal.SubjectID != scope.UserID || principal.IsService() || principal.Status != identity.UserActive || !principal.CanAccessWorkspace(scope.WorkspaceID) {
			return projectmemory.ErrForbidden
		}
		if err = identities.CanUseWorkspaceOrganization(ctx, scope.WorkspaceID); err != nil {
			if errors.Is(err, identity.ErrOrganizationInactive) || errors.Is(err, identity.ErrNotFound) {
				return projectmemory.ErrForbidden
			}
			return projectmemory.ErrUnavailable
		}
		return nil
	}
}

func validMemoryEndpoint(endpoint string) bool {
	u, err := url.Parse(endpoint)
	if err != nil {
		return false
	}
	return (u.Scheme == "http" || u.Scheme == "https") && validMemoryOrigin(u)
}
func validMemoryOrigin(u *url.URL) bool {
	return u.Host != "" && u.User == nil && u.RawQuery == "" && u.Fragment == "" && (u.Path == "" || u.Path == "/")
}

func configuredProjectMemory(s store.Store, r *records.Store, endpoint, tokenFile string) bool {
	return s != nil && r != nil && endpoint != "" && tokenFile != ""
}
