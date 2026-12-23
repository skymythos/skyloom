package development

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"

	workspaceedit "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/edit/v1"
)

const browserDownloadImportLimit = 8 << 20

// browserPreviewDownloadImporter 把完整下载交给现有文件 API 提交，不向 Chrome 暴露 artifacts 路径。
// name 是调用方生成的唯一文件名；guid 作为持久回执 ID，重放不再次写盘。
// 查询来源与上传分别经过同一 Handler 的删除准入、Thread 写锁和 SourceFence 校验；
// 仅 completed 回执代表导入成功，超限、关闭/归档、来源变化和不确定结果均返回错误。
func browserPreviewDownloadImporter(handler http.Handler, owner string, generation uint64) func(context.Context, string, string, string, string, []byte) error {
	return func(ctx context.Context, workspace, conversation, name, guid string, content []byte) error {
		if err := browserDownloadInputError(handler, owner, generation, name, guid, content); err != nil {
			return err
		}
		query := url.Values{"workspaceId": {workspace}, "conversationId": {conversation}, "clientId": {"browser-preview"}}
		var control workspaceedit.Control
		if err := browserDownloadFileRequest(ctx, handler, owner, generation, http.MethodGet, "edit-control?"+query.Encode(), nil, &control); err != nil {
			return err
		}
		if control.Generation != generation || control.SourceFence == "" || control.State != "ready" {
			return errors.New("browser download source is unavailable or changed")
		}
		input := workspaceedit.FileEditRequest{WorkspaceID: workspace, ConversationID: conversation, Scope: "artifacts", Action: "upload", Path: name,
			ClientID: "browser-preview", RequestID: guid, Generation: control.Generation, SourceFence: control.SourceFence, ContentBase64: base64.StdEncoding.EncodeToString(content)}
		body, err := json.Marshal(input)
		if err != nil {
			return err
		}
		var result workspaceedit.FileEditResult
		if err = browserDownloadFileRequest(ctx, handler, owner, generation, http.MethodPost, "file-edit", body, &result); err != nil {
			return err
		}
		return browserDownloadResultError(result, guid, name)
	}
}

func browserDownloadInputError(handler http.Handler, owner string, generation uint64, name, guid string, content []byte) error {
	if len(content) > browserDownloadImportLimit {
		return errors.New("browser download exceeds 8 MiB import limit")
	}
	if handler == nil || owner == "" || generation == 0 || guid == "" {
		return errors.New("invalid browser download identity")
	}
	if !validBrowserDownloadName(name) {
		return errors.New("invalid browser download filename")
	}
	return nil
}

func validBrowserDownloadName(name string) bool {
	return name != "" && name != "." && name != ".." && path.Base(name) == name && !strings.ContainsAny(name, "\\\x00\r\n")
}

func browserDownloadResultError(result workspaceedit.FileEditResult, guid, name string) error {
	if result.RequestID != guid || result.Path != name || result.Phase != workspaceedit.PhaseCompleted {
		return fmt.Errorf("browser download import was not completed (phase %q, code %q)", result.Phase, result.Code)
	}
	return nil
}

func browserDownloadFileRequest(ctx context.Context, handler http.Handler, owner string, generation uint64, method, route string, body []byte, output any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://runtime/internal/v1/session-workspaces/"+route, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Forwarded-User", owner)
	req.Header.Set("X-Fusion-Runtime-Generation", strconv.FormatUint(generation, 10))
	response := &browserDownloadResponse{header: make(http.Header)}
	handler.ServeHTTP(response, req)
	if err = ctx.Err(); err != nil {
		return err
	}
	if response.overflow {
		return errors.New("browser download file API response exceeds limit")
	}
	if response.status < 200 || response.status >= 300 {
		return fmt.Errorf("browser download file API rejected request (HTTP %d)", response.status)
	}
	decoder := json.NewDecoder(&response.body)
	if err = decoder.Decode(output); err != nil {
		return fmt.Errorf("browser download file API returned an invalid response: %w", err)
	}
	if decoder.Decode(new(any)) != io.EOF {
		return errors.New("browser download file API returned trailing data")
	}
	return nil
}

// browserDownloadResponse 只保存有界内部回执，不记录正文或实现网络 ResponseWriter 接口。
type browserDownloadResponse struct {
	header   http.Header
	status   int
	overflow bool
	body     bytes.Buffer
}

func (r *browserDownloadResponse) Header() http.Header { return r.header }
func (r *browserDownloadResponse) WriteHeader(status int) {
	if r.status == 0 {
		r.status = status
	}
}
func (r *browserDownloadResponse) Write(data []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	if len(data) > 64<<10-r.body.Len() {
		r.overflow = true
		return 0, errors.New("browser download file API response exceeds limit")
	}
	return r.body.Write(data)
}
