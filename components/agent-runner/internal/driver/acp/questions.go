package acpdriver

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	dagrun "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/dag"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/userquestionwait"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
	acp "github.com/coder/acp-go-sdk"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type workflowQuestionInput struct {
	Message string         `json:"message" jsonschema:"需要用户明确回答的问题"`
	Schema  map[string]any `json:"schema" jsonschema:"结构化答案的 JSON Schema object"`
}

// startWorkflowQuestions 将一次 attempt 的能力暴露为环回 MCP。令牌只交给此 ACP
// session；调用没有 workspace/task 参数，模型无法将问题绑定到其他任务或节点。
type workflowQuestions struct {
	Server    acp.McpServer
	Close     func()
	Interrupt func()
}

func startWorkflowQuestions(ctx context.Context, ask dagrun.AskQuestionFunc) (*workflowQuestions, error) {
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return nil, err
	}
	token := base64.RawURLEncoding.EncodeToString(secret)
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	bridgeCtx, bridgeCancel := context.WithCancel(ctx)
	var activeMu sync.Mutex
	active := map[*int]context.CancelFunc{}
	interrupt := func() {
		activeMu.Lock()
		defer activeMu.Unlock()
		for _, cancel := range active {
			cancel()
		}
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "skymythos-workflow-question", Version: "1"}, nil)
	mcp.AddTool(server, &mcp.Tool{Meta: map[string]any{"fusion.io/interaction": map[string]any{"kind": "user_question", "waitPolicy": "bounded", "timeoutSeconds": 3600}}, Name: "skymythos_ask_user__v1", Title: "向用户提问", Description: "需要用户选择或补充信息时调用；等待明确回答后继续，不要猜测。"}, func(callCtx context.Context, call *mcp.CallToolRequest, in workflowQuestionInput) (*mcp.CallToolResult, map[string]any, error) {
		if call == nil || call.Extra == nil {
			return nil, nil, errors.New("missing question call identity")
		}
		id := call.Extra.Header.Get("X-Fusion-Question-Call")
		raw, err := json.Marshal(in.Schema)
		if err != nil {
			return nil, nil, err
		}
		awaitCtx, cancel := context.WithCancel(callCtx)
		stop := context.AfterFunc(bridgeCtx, cancel)
		key := new(int)
		activeMu.Lock()
		active[key] = cancel
		activeMu.Unlock()
		defer func() { activeMu.Lock(); delete(active, key); activeMu.Unlock(); stop(); cancel() }()
		question, err := ask(awaitCtx, id, in.Message, raw)
		if err != nil {
			return nil, nil, err
		}
		return nil, userquestionwait.Result(question), nil
	})
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{MaxRequestBodyBytes: 128 << 10, PropagateRequestCancellation: true})
	httpServer := &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		provided := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if len(provided) != len(token) || subtle.ConstantTimeCompare([]byte(provided), []byte(token)) != 1 {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path != "/mcp" {
			http.NotFound(w, r)
			return
		}
		r.Header.Del("X-Fusion-Question-Call")
		if r.Method == http.MethodPost && r.Body != nil {
			raw, err := io.ReadAll(io.LimitReader(r.Body, (128<<10)+1))
			r.Body.Close()
			if err != nil || len(raw) > 128<<10 {
				http.Error(w, "invalid question request", http.StatusBadRequest)
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(raw))
			var envelope struct {
				ID json.RawMessage `json:"id"`
			}
			if json.Unmarshal(raw, &envelope) == nil && len(envelope.ID) > 0 && string(envelope.ID) != "null" {
				// MCP request IDs 只在各自 session 内唯一；重连的新 session 不可复用旧答案。
				sum := sha256.Sum256(append([]byte(r.Header.Get("Mcp-Session-Id")+"\x00"), envelope.ID...))
				r.Header.Set("X-Fusion-Question-Call", base64.RawURLEncoding.EncodeToString(sum[:]))
			}
		}
		handler.ServeHTTP(w, r)
	})}
	stopped := make(chan struct{})
	go safego.Run("acpdriver.workflow_questions", func() { defer close(stopped); _ = httpServer.Serve(listener) })
	closeBridge := func() {
		bridgeCancel()
		shutdown, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancel()
		_ = httpServer.Shutdown(shutdown)
		_ = httpServer.Close()
		<-stopped
	}
	return &workflowQuestions{Server: acp.McpServer{Http: &acp.McpServerHttpInline{Name: "skymythos_user_question", Type: "http", Url: "http://" + listener.Addr().String() + "/mcp", Headers: []acp.HttpHeader{{Name: "Authorization", Value: "Bearer " + token}}}}, Close: closeBridge, Interrupt: interrupt}, nil
}
