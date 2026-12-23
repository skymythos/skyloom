package platformcli

import (
	"context"
	"io"
	"strings"
)

// RunProjectsLookup 查询当前用户在平台执行环境中的项目绑定。
func RunProjectsLookup(ctx context.Context, out io.Writer, cfg Config, query string, limit, offset int, includeArchived bool) error {
	cli, err := cfg.resolveClient()
	if err != nil {
		return err
	}
	payload := map[string]any{"limit": limit, "offset": offset, "includeArchived": includeArchived}
	if strings.TrimSpace(query) != "" {
		payload["query"] = strings.TrimSpace(query)
	}
	raw, _, err := cli.post(ctx, "/projects/lookup", payload)
	if err != nil {
		return err
	}
	return writeIndentedJSON(out, raw)
}

// RunProjectsRepos 列出指定项目内的实际 Git checkout 仓库。
func RunProjectsRepos(ctx context.Context, out io.Writer, cfg Config, projectID, query string) error {
	cli, err := cfg.resolveClient()
	if err != nil {
		return err
	}
	payload := map[string]any{"projectId": strings.TrimSpace(projectID)}
	if strings.TrimSpace(query) != "" {
		payload["query"] = strings.TrimSpace(query)
	}
	raw, _, err := cli.post(ctx, "/projects/repositories", payload)
	if err != nil {
		return err
	}
	return writeIndentedJSON(out, raw)
}
