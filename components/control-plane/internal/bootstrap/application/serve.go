package application

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/edition"
)

// 本文件只放组合根 Serve：它把已经测试过的各层接在一起，并阻塞到收到停止信号。
// 单元测试无法运行到它的末尾，接线由真实 e2e 验证，所以改动行覆盖率不统计本文件。

// Serve 装配 Control Plane 并持有进程生命周期，直到收到停止信号。
// 装配分层进行：运行时层、协作层、工作力层、HTTP 层，然后启动服务器和后台任务。
func Serve(opts Options) error {
	life := newLifecycle()
	defer life.Close()
	taskMode, developmentMode, err := resolveSandboxProviderModes(opts)
	if err != nil {
		return err
	}
	rt, err := assembleRuntime(life, &opts, sandboxProviderModes{task: taskMode, development: developmentMode}, false, newInClusterAgentSandbox)
	if err != nil {
		return reportStartup(err)
	}
	c, err := assembleCollaboration(life, rt.foundation, rt.services, rt.execution)
	if err != nil {
		return reportStartup(err)
	}
	mux := http.NewServeMux()
	w, err := assembleWorkforce(mux, rt, c)
	if err != nil {
		return reportStartup(err)
	}
	h, err := assembleHTTP(life, mux, rt, c)
	if err != nil {
		return reportStartup(err)
	}
	sv, err := startServing(life, rt.foundation, rt.execution, c, h.servers)
	if err != nil {
		return reportStartup(err)
	}
	if err = startCollaborationLoops(life, sv, h.cowork, rt.foundation, rt.services, rt.execution, c, w.employees, w.groups); err != nil {
		return reportStartup(err)
	}
	startPlatformLoops(life, sv, rt.foundation, rt.services, rt.execution, c, h.servers)
	return reportStartup(serveConsole(h.servers.console, rt.foundation))
}

// Work mode selects product entry points, not authorization. Cowork and
// Workflow retain independent definitions, run IDs and execution protocols.
func validateWorkMode(mode string) error {
	switch mode {
	case "all", "workflow", "cowork":
		return nil
	}
	return fmt.Errorf("unsupported work mode %q; use all, workflow or cowork", mode)
}

func workModeConfigScript(mode string) string {
	value, _ := json.Marshal(map[string]string{"workMode": mode, "edition": edition.Current()})
	return fmt.Sprintf("window.__FUSION_CONFIG__ = %s;\n", value)
}

func workModeConfigHandler(mode string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write([]byte(workModeConfigScript(mode)))
	}
}
