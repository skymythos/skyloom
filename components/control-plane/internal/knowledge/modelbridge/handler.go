// Package modelbridge 保留 LightRAG 的聊天与独立知识库向量凭据边界。
package modelbridge

import (
	"crypto/subtle"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/chatbridge"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
)

const (
	Path           = "/internal/lightrag/v1/chat/completions"
	ModelAlias     = "fusion-knowledge"
	maxRequest     = 2 << 20
	maxResponse    = 8 << 20
	requestTimeout = 180 * time.Second
)

var errInvalidConfig = errors.New("invalid model bridge configuration")

// PlatformModelResolver 是共享聊天桥所需的唯读平台模型解析能力。
type PlatformModelResolver = chatbridge.PlatformModelResolver

type Config struct {
	Embeddings EmbeddingModelResolver
	Token      string
	Models     PlatformModelResolver
	Client     *http.Client
	Logger     *slog.Logger
}

type Handler struct {
	embeddings EmbeddingModelResolver
	token      string
	client     *http.Client
	chat       *chatbridge.Handler
}

// New 保留知识库向量化的工作区授权，同时把聊天请求委托给共享平台桥。
func New(config Config) (*Handler, error) {
	chat, err := chatbridge.New(chatbridge.Config{Path: Path, ModelAlias: ModelAlias, Token: config.Token, Models: config.Models, Client: config.Client, Logger: config.Logger})
	if err != nil {
		return nil, err
	}
	client := safehttp.CloneWithTimeout(config.Client, requestTimeout, true)
	return &Handler{embeddings: config.Embeddings, token: strings.TrimSpace(config.Token), client: client, chat: chat}, nil
}

func (h *Handler) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	if request.URL.Path == EmbeddingPath {
		h.serveEmbedding(writer, request)
		return
	}
	h.chat.ServeHTTP(writer, request)
}

func authorized(request *http.Request, expected string) bool {
	value := request.Header.Get("Authorization")
	if !strings.HasPrefix(value, "Bearer ") {
		return false
	}
	actual := strings.TrimSpace(strings.TrimPrefix(value, "Bearer "))
	return len(actual) == len(expected) && subtle.ConstantTimeCompare([]byte(actual), []byte(expected)) == 1
}

func chatEndpoint(baseURL string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", errInvalidConfig
	}
	path := strings.TrimRight(parsed.Path, "/")
	if path == "" {
		path = "/v1"
	}
	parsed.Path = path + "/chat/completions"
	parsed.RawPath = ""
	return parsed.String(), nil
}

func writeError(writer http.ResponseWriter, status int, message string) {
	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(status)
	_, _ = writer.Write([]byte(`{"error":{"message":"` + message + `"}}`))
}
