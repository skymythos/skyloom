package acpdriver

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	dagrun "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/dag"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/systemskills"
)

func (d *Driver) taskCLIEnvironment(ctx context.Context, request dagrun.StageRequest, runtime string, environment []string) ([]string, error) {
	// 每次执行都覆盖继承变量，避免上一执行或本机全局登录成为隐式凭据来源。
	environment = replaceEnvironment(environment, "FUSION_LARK_CLI_CONNECTIONS", "")
	environment = replaceEnvironment(environment, "FUSION_LARK_CLI_CONNECTION_ID", "")
	if d.config.TaskCLI == nil {
		return environment, nil
	}
	scope := runnerv1.TaskCLIRequest{TaskID: request.TaskID, WorkNodeID: request.Stage.ID, Attempt: request.Attempt, RuntimeGeneration: request.RuntimeGeneration, ExecutionGeneration: request.ExecutionGeneration}
	if request.Continuation != nil {
		scope.SessionID, scope.MessageID = request.Continuation.NativeSessionID, request.SessionMessageID
	}
	connections, err := d.config.TaskCLI.Resolve(ctx, scope)
	if err != nil {
		return nil, err
	}
	if len(connections) == 0 {
		return environment, nil
	}
	if err := prepareTaskCLIHome(environment, runtime); err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(connections)
	if err != nil {
		return nil, err
	}
	d.mu.Lock()
	for _, connection := range connections {
		d.cliSecrets = append(d.cliSecrets, connection.URL, connection.Token)
	}
	d.mu.Unlock()
	environment = replaceEnvironment(environment, "FUSION_LARK_CLI_CONNECTIONS", string(encoded))
	return replaceEnvironment(environment, "FUSION_LARK_CLI_CONNECTION_ID", d.config.TaskCLI.ConnectionID), nil
}

func prepareTaskCLIHome(environment []string, runtime string) error {
	home := ""
	for _, entry := range environment {
		if value, ok := strings.CutPrefix(entry, "HOME="); ok {
			home = value
		}
	}
	if home == "" {
		return fmt.Errorf("selected CLI requires isolated Agent home")
	}
	return systemskills.PrepareHomeWithLark(home, runtime)
}

func (d *Driver) sanitizeCLIEvent(event dagrun.Event) dagrun.Event {
	d.mu.RLock()
	secrets := append([]string(nil), d.cliSecrets...)
	d.mu.RUnlock()
	event.Message = redactAll(event.Message, secrets)
	event.Summary = redactAll(event.Summary, secrets)
	event.ToolName = redactAll(event.ToolName, secrets)
	if len(event.Data) > 0 {
		event.Data = json.RawMessage(redactAll(string(event.Data), secrets))
	}
	return event
}

// redactAll 替换文本中每个长度不少于 4 的密钥值。
func redactAll(text string, secrets []string) string {
	for _, secret := range secrets {
		if len(secret) >= 4 {
			text = strings.ReplaceAll(text, secret, "[redacted]")
		}
	}
	return text
}
