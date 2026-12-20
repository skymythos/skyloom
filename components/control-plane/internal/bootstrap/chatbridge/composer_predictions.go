package chatbridge

import (
	workspaceagenteino "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime/eino"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
)

func ConfigureComposerPredictions(application *workspaceagent.Application) error {
	// 预测只需一次无工具调用；由本地运行时直接发起轻量化推理。
	runtime, err := workspaceagenteino.New()
	if err != nil {
		return err
	}
	return application.SetComposerPredictions(workspaceagent.ComposerPredictionConfig{Runtime: runtime})
}
