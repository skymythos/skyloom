package development

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentsession"
	acpbot "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentsession/acp"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/bootstrap/servergroup"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
)

type groupConfig struct {
	id, environment, root, workdir, credentialDir string
	generation                                    uint64
	sessions                                      agentsession.Config
}

// RunGroup 启动群资源；身份三项必须显式提供，真人身份只来自每次受管请求。
// 群文件共享，原生 profile/凭据按 actor 分开；同一系统用户下不提供 OS 级隔离。
func RunGroup(parent context.Context) error {
	cfg, err := groupEnvironment(os.LookupEnv)
	if err != nil {
		return err
	}
	port, err := managedServicePort(os.LookupEnv, "FUSION_WORKSPACE_API_PORT", defaultWorkspaceAPIPort)
	if err != nil {
		return err
	}
	daemonToken, err := loadDaemonToken()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(parent, os.Interrupt, syscall.SIGTERM)
	defer stop()
	host, err := newGroupHost(ctx, cfg)
	if err != nil {
		return err
	}
	defer host.Close()
	handler, closeRPC := host.handler(daemonToken) //nolint:contextcheck // grpc stream interceptor reads ss.Context()
	defer closeRPC()
	server := newGroupHTTPServer("0.0.0.0:"+port, requireDaemonBearer(daemonToken, handler))
	return servergroup.Run(ctx, func() { stop(); closeRPC(); host.Close() }, server)
}

func newGroupHTTPServer(address string, handler http.Handler) *http.Server {
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	protocols.SetUnencryptedHTTP2(true)
	return &http.Server{Addr: address, Handler: handler, Protocols: protocols, ReadHeaderTimeout: 5 * time.Second}
}

func groupEnvironment(lookup func(string) (string, bool)) (groupConfig, error) {
	id, _ := lookup("FUSION_GROUP_SANDBOX_ID")
	environment, _ := lookup("FUSION_GROUP_SANDBOX_ENVIRONMENT_ID")
	raw, _ := lookup("FUSION_RUNTIME_GENERATION")
	generation, err := strconv.ParseUint(raw, 10, 64)
	if !validGroupIdentity(id) || !validGroupIdentity(environment) || err != nil || generation == 0 {
		return groupConfig{}, errors.New("group sandbox identity and authoritative generation are required")
	}
	return groupConfig{id: id, environment: environment, generation: generation,
		root: "/workspace/.fusion/group-executors", workdir: "/workspace/group",
		sessions: agentsession.Config{NativeFactory: acpbot.New, Commands: agentruntime.Commands(), NativeCommands: agentruntime.NativeCommands(), CodexModelCatalogPath: "/etc/fusion/codex-models.json"}}, nil
}

func validGroupIdentity(value string) bool {
	if value == "" || len(value) > 200 {
		return false
	}
	for _, c := range value {
		if !strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-", c) {
			return false
		}
	}
	return true
}
