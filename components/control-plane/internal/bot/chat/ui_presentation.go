package workspaceagent

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	chatcontentv1 "github.com/SkyMythos-ai/fusion-harness/contracts/chatcontent/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/sessiontools"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/chatcontent"
)

type UIArtifact = chatcontentv1.Artifact

// presentationContent 由一次执行拥有；并行工具调用通过同一个正文组合器去重。
type presentationContent struct {
	mu   sync.Mutex
	body chatcontent.Composer
}

func (c *presentationContent) collect(value UIArtifact) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.body.Present(value.ToolCallID, value.Candidate)
}

func (c *presentationContent) complete(text string) []chatcontentv1.Part {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.body.AppendText(text)
	return c.body.Parts()
}

// presentationTools 只回传声明式展示结果，不读取网络或执行写操作。
func presentationTools(collect func(UIArtifact)) ([]agentruntime.RuntimeTool, error) {
	return agentruntime.NewRuntimeTools([]agentruntime.RuntimeToolDefinition{{Kind: agentruntime.RuntimeToolQuery, Name: "skymythos_ui_present", Version: "v1", Description: sessiontools.PresentationDescription, InputSchema: json.RawMessage(sessiontools.PresentationInputSchema), OutputSchema: json.RawMessage(sessiontools.PresentationOutputSchema), Timeout: time.Second, MaxOutputBytes: 64 << 10}}, agentruntime.RuntimeToolExecutorFunc(func(_ context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		result, valid := sessiontools.ValidatePresentation(call.Arguments)
		if !valid {
			return nil, errors.New("invalid UI envelope")
		}

		if collect != nil {
			collect(UIArtifact{ToolCallID: call.SourceCallID, Candidate: result})
		}
		return result, nil
	}))
}
