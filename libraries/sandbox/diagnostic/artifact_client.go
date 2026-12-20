package sandboxdiagnostic

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
)

// WithCollector 返回独立客户端副本；Collector 必须先持久化后返回摘要 Receipt。
func (c *Client) WithCollector(collector Collector) *Client {
	copyClient := Client{}
	if c != nil {
		copyClient = *c
	}
	copyClient.collector = collector
	return &copyClient
}

// Collect 只读取可信请求范围的待传记录；失败保留待传项，重试不会重新执行程序。
func (c *Client) Collect(ctx context.Context, endpoint string, request Request) error {
	if c == nil || c.collector == nil {
		return errors.New("diagnostic collector unavailable")
	}
	request = artifactScope(request)
	cursor := ""
	seen := make(map[string]bool)
	for range 128 {
		page, err := c.collectPage(ctx, endpoint, request, cursor)
		if err != nil {
			return err
		}
		if page.NextCursor == "" {
			return nil
		}
		if seen[page.NextCursor] {
			return errors.New("diagnostic artifact cursor repeated")
		}
		seen[page.NextCursor], cursor = true, page.NextCursor
	}
	return errors.New("diagnostic artifact page budget exceeded")
}

func (c *Client) collectPage(ctx context.Context, endpoint string, request Request, cursor string) (ArtifactPage, error) {
	var page ArtifactPage
	if err := c.artifactCall(ctx, endpoint, request, artifactListMethod, artifactParams{Request: request, Cursor: cursor}, &page); err != nil {
		return ArtifactPage{}, err
	}
	if len(page.Artifacts) > MaxArtifactPageSize || len(page.NextCursor) > 1024 {
		return ArtifactPage{}, errInvalidArtifact
	}
	for _, ref := range page.Artifacts {
		if err := c.collectArtifact(ctx, endpoint, request, ref); err != nil {
			return ArtifactPage{}, err
		}
	}
	return page, nil
}

func artifactScope(request Request) Request {
	return Request{DelegationID: request.DelegationID, ContextID: request.ContextID, UserID: request.UserID, Target: request.Target, Origin: request.Origin}
}

func (c *Client) readArtifactBody(ctx context.Context, endpoint string, request Request, ref ArtifactRef) ([]byte, error) {
	if !validArtifactRef(ref) {
		return nil, errInvalidArtifact
	}
	body := make([]byte, 0, ref.Size)
	for len(body) < ref.Size {
		var chunk ArtifactChunk
		params := artifactParams{Request: request, Artifact: ref, Offset: len(body), Limit: MaxArtifactChunkBytes}
		if err := c.artifactCall(ctx, endpoint, request, artifactReadMethod, params, &chunk); err != nil {
			return nil, err
		}
		if !validArtifactChunk(chunk, ref, len(body), MaxArtifactChunkBytes) {
			return nil, errInvalidArtifact
		}
		body = append(body, chunk.Data...)
	}
	return body, validateArtifactBody(ref, body)
}

func (c *Client) collectArtifact(ctx context.Context, endpoint string, request Request, ref ArtifactRef) error {
	body, err := c.readArtifactBody(ctx, endpoint, request, ref)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	receipt, err := c.collector.Accept(ctx, request, ExecutionArtifact{ExecutionID: ref.ExecutionID, Phase: ref.Phase, Digest: ref.Digest, Body: body})
	if err != nil {
		return errors.New("diagnostic artifact persistence failed")
	}
	if receipt.Digest != ref.Digest {
		return errors.New("diagnostic artifact receipt mismatch")
	}
	var acknowledged Receipt
	if err := c.artifactCall(ctx, endpoint, request, artifactAckMethod, artifactParams{Request: request, Artifact: ref, Receipt: receipt}, &acknowledged); err != nil {
		return err
	}
	if acknowledged != receipt {
		return errors.New("diagnostic artifact acknowledgement mismatch")
	}
	return nil
}

func (c *Client) artifactCall(ctx context.Context, endpoint string, request Request, method string, params artifactParams, result any) error {
	httpRequest, err := buildRPCRequest(ctx, endpoint, request, method, params)
	if err != nil {
		return err
	}
	var client *http.Client
	if c != nil {
		client = c.HTTP
	}
	copyClient := safehttp.CloneWithTimeout(client, safehttp.DefaultTimeout, true)
	response, err := copyClient.Do(httpRequest)
	if err != nil {
		return fmt.Errorf("diagnostic artifact transport failed: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	return decodeArtifactResponse(response, request.DelegationID, result)
}

func decodeArtifactResponse(response *http.Response, id string, result any) error {
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("diagnostic artifact HTTP status %d", response.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxBodyBytes+1))
	if err != nil || len(body) > maxBodyBytes {
		return errors.New("invalid diagnostic artifact response size")
	}
	var envelope rpcResponse
	expectedID, _ := json.Marshal(id)
	if json.Unmarshal(body, &envelope) != nil || envelope.JSONRPC != "2.0" || !bytes.Equal(envelope.ID, expectedID) {
		return errors.New("invalid diagnostic artifact RPC response")
	}
	if envelope.Error != nil {
		return envelope.Error
	}
	if json.Unmarshal(envelope.Result, result) != nil {
		return errInvalidArtifact
	}
	return nil
}

func (c *Client) diagnosticTask(ctx context.Context, endpoint string, request Request) (Task, error) {
	if c == nil || c.collector == nil {
		return c.call(ctx, endpoint, request, "SendMessage", makeMessage(request))
	}
	return c.collectDuringSend(ctx, endpoint, request)
}

// collectDuringSend 与同步 SendMessage 并行，使 accepted ACK 能在启动代码前返回。
// 请求取消后仅延续短时采集，不继续 SendMessage 或任何业务查询。
func (c *Client) collectDuringSend(ctx context.Context, endpoint string, request Request) (Task, error) {
	sendCtx, cancelSend := context.WithCancel(ctx)
	defer cancelSend()
	type outcome struct {
		task Task
		err  error
	}
	done := make(chan outcome, 1)
	go func() {
		task, err := c.call(sendCtx, endpoint, request, "SendMessage", makeMessage(request))
		done <- outcome{task, err}
	}()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case result := <-done:
			return result.task, errors.Join(result.err, c.finalCollection(ctx, endpoint, request))
		case <-ctx.Done():
			cancelSend()
			<-done
			return Task{}, errors.Join(ctx.Err(), c.finalCollection(ctx, endpoint, request))
		case <-ticker.C:
			if err := c.collectWithRetry(ctx, endpoint, request); err != nil {
				cancelSend()
				<-done
				return Task{}, errors.Join(err, c.finalCollection(sendCtx, endpoint, request))
			}
		}
	}
}

func (c *Client) collectWithRetry(ctx context.Context, endpoint string, request Request) error {
	var lastErr error
	for range 3 {
		lastErr = c.Collect(ctx, endpoint, request)
		if lastErr == nil {
			return nil
		}
		timer := time.NewTimer(100 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
	return lastErr
}

func (c *Client) finalCollection(ctx context.Context, endpoint string, request Request) error {
	collectCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if ctx.Err() == nil {
		return c.collectWithRetry(collectCtx, endpoint, request)
	}
	// 传输取消可早于 Sandbox 保存终态；空列表不能证明收尾已完成。
	// 在固定窗口内只采集待传记录，不重发 SendMessage 或恢复业务查询。
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	var lastErr error
	for {
		lastErr = c.Collect(collectCtx, endpoint, request)
		select {
		case <-collectCtx.Done():
			return lastErr
		case <-ticker.C:
		}
	}
}
