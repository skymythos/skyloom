// Command ws-smoke verifies the authenticated Task event stream used by the
// local deployment smoke. Credentials are accepted only through the process
// environment and are never printed.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	endpoint := os.Getenv("FUSION_SMOKE_WS_URL")
	workspaceID := os.Getenv("FUSION_SMOKE_WORKSPACE")
	taskID := os.Getenv("FUSION_SMOKE_TASK_ID")
	sessionCookie := os.Getenv("FUSION_SMOKE_SESSION_COOKIE")
	if endpoint == "" || workspaceID == "" || taskID == "" || sessionCookie == "" {
		return errors.New("websocket smoke requires endpoint, workspace, task, and session cookie")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	connection, _, err := websocket.Dial(ctx, endpoint, &websocket.DialOptions{
		HTTPHeader: http.Header{"Cookie": []string{"fusion_session=" + sessionCookie}},
	})
	if err != nil {
		return fmt.Errorf("connect Task event stream: %w", err)
	}
	defer connection.CloseNow()
	request := map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "task.subscribe",
		"params":  map[string]any{"workspaceId": workspaceID, "taskId": taskID, "afterSeq": 0},
	}
	if err := wsjson.Write(ctx, connection, request); err != nil {
		return fmt.Errorf("subscribe to Task events: %w", err)
	}
	for {
		var value struct {
			Method string `json:"method"`
			Params struct {
				Type string `json:"type"`
			} `json:"params"`
			Error json.RawMessage `json:"error"`
		}
		if err := wsjson.Read(ctx, connection, &value); err != nil {
			return fmt.Errorf("read Task event stream: %w", err)
		}
		if len(value.Error) > 0 && string(value.Error) != "null" {
			return fmt.Errorf("Task event subscription failed: %s", value.Error)
		}
		if value.Method == "task.event" && value.Params.Type == "session.started" {
			fmt.Println("native session.started observed")
			return nil
		}
	}
}
