package runtimeext

import (
	"embed"
	"io/fs"
	"net/http"
	"sync"
	"sync/atomic"

	"github.com/SkyMythos-ai/fusion-harness/components/lark-mcp/internal/skills"
	"github.com/larksuite/cli/cmd"
	"github.com/larksuite/cli/extension/credential"
	"github.com/larksuite/cli/extension/fileio"
	"github.com/larksuite/cli/extension/transport"
)

//go:embed affordance/*.md
var affordanceFS embed.FS

var (
	registerOnce sync.Once
	registerErr  error
	activeProxy  atomic.Pointer[LoopbackProxy]
	activeClient atomic.Pointer[http.Client]
)

func InitOnce(proxy *LoopbackProxy, fileClient *http.Client, skillCatalog *skills.Catalog) error {
	if proxy != nil {
		activeProxy.Store(proxy)
	}
	if fileClient != nil {
		activeClient.Store(fileClient)
	}
	registerOnce.Do(func() {
		affordance, err := fs.Sub(affordanceFS, "affordance")
		if err != nil {
			registerErr = err
			return
		}
		if skillCatalog != nil {
			cmd.SetEmbeddedSkillContent(skillCatalog.EmbeddedFS())
		}
		cmd.SetEmbeddedAffordanceContent(affordance)
		credential.Register(&ManagedCredentialProvider{})
		transport.Register(&ManagedTransportProvider{})
		fileio.Register(&ManagedFileIOProvider{})
	})
	return registerErr
}
