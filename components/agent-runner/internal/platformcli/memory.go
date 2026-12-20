package platformcli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

// RunMemoryList 列举当前执行上下文授权范围内的虚拟记忆目录树。
func RunMemoryList(ctx context.Context, out io.Writer, cfg Config, prefix, scopeKind string, limit int, jsonOut bool) error {
	cli, err := cfg.resolveClient()
	if err != nil {
		return err
	}
	payload := map[string]any{}
	if p := strings.TrimSpace(prefix); p != "" {
		payload["prefix"] = p
	}
	if k := strings.TrimSpace(scopeKind); k != "" {
		payload["scopeKind"] = k
	}
	if limit > 0 {
		payload["limit"] = limit
	}
	raw, _, err := cli.post(ctx, "/memory/ls", payload)
	if err != nil {
		return err
	}
	if jsonOut {
		return writeIndentedJSON(out, raw)
	}
	return renderMemoryTreeText(out, raw)
}

// RunMemoryRead 按 ID 或虚拟路径读取单篇受控记忆文档正文。
func RunMemoryRead(ctx context.Context, out io.Writer, cfg Config, id, virtualPath, scopeKind string, jsonOut bool) error {
	id = strings.TrimSpace(id)
	virtualPath = strings.TrimSpace(virtualPath)
	if id == "" && virtualPath == "" {
		return errors.New("either --id or --path is required")
	}
	cli, err := cfg.resolveClient()
	if err != nil {
		return err
	}
	payload := map[string]any{}
	if id != "" {
		payload["id"] = id
	}
	if virtualPath != "" {
		payload["path"] = virtualPath
	}
	if k := strings.TrimSpace(scopeKind); k != "" {
		payload["scopeKind"] = k
	}
	raw, _, err := cli.post(ctx, "/memory/read", payload)
	if err != nil {
		return err
	}
	if jsonOut {
		return writeIndentedJSON(out, raw)
	}
	return renderMemoryReadText(out, raw)
}

// RunMemorySearch 在当前授权记忆挂载链上执行关键词/双字词法检索。
func RunMemorySearch(ctx context.Context, out io.Writer, cfg Config, query, scopeKind string, limit int, jsonOut bool) error {
	query = strings.TrimSpace(query)
	if query == "" {
		return errors.New("--query is required")
	}
	if limit <= 0 || limit > 20 {
		limit = 8
	}
	cli, err := cfg.resolveClient()
	if err != nil {
		return err
	}
	payload := map[string]any{"query": query, "limit": limit}
	if k := strings.TrimSpace(scopeKind); k != "" {
		payload["scopeKind"] = k
	}
	raw, _, err := cli.post(ctx, "/memory/search", payload)
	if err != nil {
		return err
	}
	if jsonOut {
		return writeIndentedJSON(out, raw)
	}
	return renderMemorySearchText(out, raw)
}

func renderMemoryTreeText(out io.Writer, raw []byte) error {
	var resp struct {
		Items []struct {
			VirtualPath string `json:"virtualPath"`
			Title       string `json:"title"`
			Level       int    `json:"level"`
			Revision    uint64 `json:"revision"`
		} `json:"items"`
	}
	if json.Unmarshal(raw, &resp) != nil {
		return writeIndentedJSON(out, raw)
	}
	for _, item := range resp.Items {
		if _, err := fmt.Fprintf(out, "L%d\t%s\t%s\trev=%d\n", item.Level, item.VirtualPath, item.Title, item.Revision); err != nil {
			return err
		}
	}
	return nil
}

func renderMemoryReadText(out io.Writer, raw []byte) error {
	var resp struct {
		Document struct {
			VirtualPath  string `json:"virtualPath"`
			Title        string `json:"title"`
			BodyMarkdown string `json:"bodyMarkdown"`
		} `json:"document"`
	}
	if json.Unmarshal(raw, &resp) != nil {
		return writeIndentedJSON(out, raw)
	}
	_, err := fmt.Fprintf(out, "# %s (%s)\n\n%s\n", resp.Document.Title, resp.Document.VirtualPath, resp.Document.BodyMarkdown)
	return err
}

func renderMemorySearchText(out io.Writer, raw []byte) error {
	var resp struct {
		Items []struct {
			Score    float64 `json:"score"`
			Document struct {
				ID          string `json:"id"`
				VirtualPath string `json:"virtualPath"`
				Title       string `json:"title"`
				Summary     string `json:"summary"`
			} `json:"document"`
		} `json:"items"`
	}
	if json.Unmarshal(raw, &resp) != nil {
		return writeIndentedJSON(out, raw)
	}
	for _, hit := range resp.Items {
		if _, err := fmt.Fprintf(out, "%.3f\t%s\t%s\t%s\n", hit.Score, hit.Document.VirtualPath, hit.Document.Title, hit.Document.Summary); err != nil {
			return err
		}
	}
	return nil
}
