// Command terminal-smoke proves the Runner's authenticated native PTY protocol.
package main

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

const protocol = "fusion.terminal.v1"

type frame struct {
	Type    string `json:"type"`
	Version string `json:"version,omitempty"`
	LastSeq uint64 `json:"lastSeq,omitempty"`
	Cols    uint16 `json:"cols,omitempty"`
	Rows    uint16 `json:"rows,omitempty"`
	Seq     uint64 `json:"seq,omitempty"`
	Data    string `json:"data,omitempty"`
	Code    string `json:"code,omitempty"`
	Message string `json:"message,omitempty"`
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	endpoint := os.Getenv("FUSION_SMOKE_TERMINAL_URL")
	bearer := os.Getenv("FUSION_SMOKE_GATEWAY_BEARER")
	if endpoint == "" {
		return errors.New("terminal smoke requires an endpoint")
	}
	headers := http.Header{"X-Forwarded-User": []string{"deployment-smoke"}}
	if bearer != "" {
		headers.Set("Authorization", "Bearer "+bearer)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	connection, _, err := websocket.Dial(ctx, endpoint, &websocket.DialOptions{
		HTTPHeader:   headers,
		Subprotocols: []string{protocol},
	})
	if err != nil {
		return fmt.Errorf("connect native terminal: %w", err)
	}
	defer connection.CloseNow()
	if connection.Subprotocol() != protocol {
		return fmt.Errorf("native terminal negotiated %q instead of %q", connection.Subprotocol(), protocol)
	}
	if err = wsjson.Write(ctx, connection, frame{Type: "hello", Version: "1", Cols: 100, Rows: 30}); err != nil {
		return fmt.Errorf("send terminal hello: %w", err)
	}
	command := base64.StdEncoding.EncodeToString([]byte("printf 'fusion-native-terminal-ok\\n'\n"))
	if err = wsjson.Write(ctx, connection, frame{Type: "input", Data: command}); err != nil {
		return fmt.Errorf("send terminal input: %w", err)
	}
	for {
		var response frame
		if err = wsjson.Read(ctx, connection, &response); err != nil {
			return fmt.Errorf("read terminal output: %w", err)
		}
		if response.Type == "error" {
			return fmt.Errorf("terminal broker error %s: %s", response.Code, response.Message)
		}
		if response.Type != "output" {
			continue
		}
		decoded, decodeErr := base64.StdEncoding.DecodeString(response.Data)
		if decodeErr != nil {
			return fmt.Errorf("decode terminal output: %w", decodeErr)
		}
		if err = wsjson.Write(ctx, connection, frame{Type: "ack", Seq: response.Seq}); err != nil {
			return fmt.Errorf("ack terminal output: %w", err)
		}
		if strings.Contains(string(decoded), "fusion-native-terminal-ok") {
			fmt.Println("native PTY terminal input/output observed")
			return nil
		}
	}
}
