// Package platformcli 提供沙箱内 skymythos CLI 的平台知识、任务与项目发现客户端与执行逻辑。
package platformcli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
)

const (
	// EnvEndpoint 指定控制面统一平台 CLI 接口的基础地址。
	EnvEndpoint = "SKYMYTHOS_CLI_ENDPOINT"
	// EnvToken 指定绑定单次平台执行的短期 Bearer 令牌环境变量名。
	EnvToken = "SKYMYTHOS_CLI_TOKEN" // #nosec G101 -- 环境变量名，非凭据字面量。
	// EnvWorkNodeID 指定当前运行的工作节点标识（可选）。
	EnvWorkNodeID = "SKYMYTHOS_WORK_NODE_ID"
	// EnvWorkNodeAttempt 指定当前工作节点的重试次数（可选）。
	EnvWorkNodeAttempt = "SKYMYTHOS_WORK_NODE_ATTEMPT"
	// EnvKnowledgeSnapshotID 记录本轮任务绑定的知识策略快照标识（可选）。
	EnvKnowledgeSnapshotID = "SKYMYTHOS_KNOWLEDGE_SNAPSHOT_ID"
)

const maxResponseBytes = 4 << 20

// Config 配置平台 CLI 使用的环境变量读取器与 HTTP 客户端。
type Config struct {
	Getenv     func(string) string
	HTTPClient *http.Client
}

type client struct {
	endpoint   string
	token      string
	workNodeID string
	attempt    int
	http       *http.Client
}

func (cfg Config) resolveClient() (*client, error) {
	getenv := cfg.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	endpoint := strings.TrimRight(strings.TrimSpace(getenv(EnvEndpoint)), "/")
	token := strings.TrimSpace(getenv(EnvToken))
	if endpoint == "" || token == "" {
		return nil, errors.New("platform CLI environment is not configured (SKYMYTHOS_CLI_ENDPOINT / SKYMYTHOS_CLI_TOKEN)")
	}
	parsed, err := url.Parse(endpoint)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return nil, errors.New("invalid SKYMYTHOS_CLI_ENDPOINT")
	}
	workNodeID, attempt, err := resolveWorkNodeContext(getenv)
	if err != nil {
		return nil, err
	}
	httpClient := cfg.HTTPClient
	if httpClient == nil {
		httpClient = safehttp.New(safehttp.DefaultTimeout)
	}
	return &client{endpoint: endpoint, token: token, workNodeID: workNodeID, attempt: attempt, http: httpClient}, nil
}

func resolveWorkNodeContext(getenv func(string) string) (string, int, error) {
	workNodeID := firstNonEmptyEnv(getenv, EnvWorkNodeID, "FUSION_WORK_NODE_ID")
	rawAttempt := firstNonEmptyEnv(getenv, EnvWorkNodeAttempt, "FUSION_WORK_NODE_ATTEMPT")
	if rawAttempt == "" {
		return workNodeID, 0, nil
	}
	attempt, err := strconv.Atoi(rawAttempt)
	if err != nil || attempt < 1 {
		return "", 0, errors.New("invalid platform WorkNode attempt context")
	}
	return workNodeID, attempt, nil
}

func firstNonEmptyEnv(getenv func(string) string, keys ...string) string {
	for _, key := range keys {
		if val := strings.TrimSpace(getenv(key)); val != "" {
			return val
		}
	}
	return ""
}

type apiErrorBody struct {
	Status string `json:"status"`
	Code   string `json:"code"`
}

func (c *client) post(ctx context.Context, subpath string, payload any) ([]byte, int, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, 0, err
	}
	reqCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, c.endpoint+subpath, bytes.NewReader(body))
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.token)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("platform CLI request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return nil, resp.StatusCode, err
	}
	if len(raw) > maxResponseBytes {
		return nil, resp.StatusCode, errors.New("platform CLI response exceeds size limit")
	}
	if resp.StatusCode >= 400 {
		var apiErr apiErrorBody
		if json.Unmarshal(raw, &apiErr) == nil && apiErr.Code != "" {
			return raw, resp.StatusCode, fmt.Errorf("platform CLI error (%s): %s", resp.Status, apiErr.Code)
		}
		return raw, resp.StatusCode, fmt.Errorf("platform CLI returned %s: %s", resp.Status, strings.TrimSpace(string(raw)))
	}
	return raw, resp.StatusCode, nil
}

func writeIndentedJSON(out io.Writer, raw []byte) error {
	var buf bytes.Buffer
	if err := json.Indent(&buf, raw, "", "  "); err != nil {
		_, writeErr := fmt.Fprintln(out, string(raw))
		return writeErr
	}
	buf.WriteByte('\n')
	_, err := out.Write(buf.Bytes())
	return err
}
