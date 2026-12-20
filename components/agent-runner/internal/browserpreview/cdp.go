package browserpreview

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"

	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"github.com/coder/websocket"
)

type cdpControl struct {
	endpoint string
	files    *fileServers
	sink     *downloadSink
}
type cdpSession struct {
	connection *websocket.Conn
	next       int
}
type cdpTarget struct {
	TargetID string `json:"targetId"`
	Type     string `json:"type"`
}

func (c *cdpControl) apply(ctx context.Context, command runnerv1.BrowserPreviewCommand) error {
	connection, err := dialBrowser(ctx, c.endpoint)
	if err != nil {
		return err
	}
	defer func() { _ = connection.CloseNow() }()
	client := &cdpSession{connection: connection}
	destination, err := c.destination(ctx, command)
	if err != nil {
		return err
	}
	target, err := client.page(ctx, command.Action == "text")
	if err != nil {
		return err
	}
	var attached struct {
		SessionID string `json:"sessionId"`
	}
	if err = client.call(ctx, "Target.attachToTarget", map[string]any{"targetId": target, "flatten": true}, "", &attached); err != nil {
		return err
	}
	if command.Action == "text" {
		return client.call(ctx, "Input.insertText", map[string]any{"text": command.Text}, attached.SessionID, nil)
	}
	if err = client.call(ctx, "Page.navigate", map[string]any{"url": destination}, attached.SessionID, nil); err != nil {
		return err
	}
	return client.call(ctx, "Target.activateTarget", map[string]any{"targetId": target}, "", nil)
}

func (c *cdpSession) page(ctx context.Context, focused bool) (string, error) {
	var value struct {
		TargetInfos []cdpTarget `json:"targetInfos"`
	}
	if err := c.call(ctx, "Target.getTargets", map[string]any{}, "", &value); err != nil {
		return "", err
	}
	fallback := ""
	for _, target := range value.TargetInfos {
		if target.Type != "page" {
			continue
		}
		if fallback == "" {
			fallback = target.TargetID
		}
		if !focused {
			continue
		}
		active, err := c.focused(ctx, target.TargetID)
		if err != nil {
			return "", err
		}
		if active {
			return target.TargetID, nil
		}
	}
	if focused {
		return "", errors.New("focus a page input before sending text")
	}
	if fallback != "" {
		return fallback, nil
	}
	var created struct {
		TargetID string `json:"targetId"`
	}
	err := c.call(ctx, "Target.createTarget", map[string]any{"url": "about:blank"}, "", &created)
	return created.TargetID, err
}

func (c *cdpSession) focused(ctx context.Context, target string) (bool, error) {
	var attached struct {
		SessionID string `json:"sessionId"`
	}
	if err := c.call(ctx, "Target.attachToTarget", map[string]any{"targetId": target, "flatten": true}, "", &attached); err != nil {
		return false, err
	}
	var result struct {
		Result struct {
			Value bool `json:"value"`
		} `json:"result"`
	}
	err := c.call(ctx, "Runtime.evaluate", map[string]any{"expression": "document.hasFocus()", "returnByValue": true}, attached.SessionID, &result)
	if detachErr := c.call(ctx, "Target.detachFromTarget", map[string]any{"sessionId": attached.SessionID}, "", nil); err == nil {
		err = detachErr
	}
	return result.Result.Value, err
}

func (c *cdpSession) call(ctx context.Context, method string, params any, session string, result any) error {
	c.next++
	request := map[string]any{"id": c.next, "method": method, "params": params}
	if session != "" {
		request["sessionId"] = session
	}
	raw, err := json.Marshal(request)
	if err != nil {
		return err
	}
	if err = c.connection.Write(ctx, websocket.MessageText, raw); err != nil {
		return err
	}
	for {
		_, data, err := c.connection.Read(ctx)
		if err != nil {
			return err
		}
		var response struct {
			ID     int             `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  *struct {
				Code int `json:"code"`
			} `json:"error"`
		}
		if err = json.Unmarshal(data, &response); err != nil {
			return err
		}
		if response.ID != c.next {
			continue
		}
		if response.Error != nil {
			return fmt.Errorf("browser control failed (%d)", response.Error.Code)
		}
		if result == nil {
			return nil
		}
		return json.Unmarshal(response.Result, result)
	}
}

func (c *cdpControl) downloads(_ context.Context, workspace, conversation string) error {
	if c.sink != nil {
		c.sink.bind(workspace, conversation)
	}
	return nil
}

func (c *cdpControl) destination(ctx context.Context, command runnerv1.BrowserPreviewCommand) (string, error) {
	if command.Action != "file" {
		return command.URL, nil
	}
	if err := c.downloads(ctx, command.WorkspaceID, command.ConversationID); err != nil {
		return "", err
	}
	return c.files.open(ctx, command)
}
func dialBrowser(ctx context.Context, endpoint string) (*websocket.Conn, error) {
	address, err := url.Parse(endpoint)
	if err != nil {
		return nil, err
	}
	if address.Scheme != "ws" || address.Hostname() != "127.0.0.1" {
		return nil, ErrInvalid
	}
	connection, response, err := websocket.Dial(ctx, endpoint, nil)
	if response != nil && response.Body != nil {
		_ = response.Body.Close()
	}
	if err != nil {
		return nil, err
	}
	connection.SetReadLimit(2 << 20)
	return connection, nil
}
