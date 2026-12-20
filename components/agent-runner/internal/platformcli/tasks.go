package platformcli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
)

// RunTasksList 列出当前工作区中的任务及平台状态。
func RunTasksList(ctx context.Context, out io.Writer, cfg Config, jsonOut bool) error {
	cli, err := cfg.resolveClient()
	if err != nil {
		return err
	}
	raw, _, err := cli.post(ctx, "/tasks/list", map[string]any{})
	if err != nil {
		return err
	}
	if jsonOut {
		return writeIndentedJSON(out, raw)
	}
	return renderTasksText(out, raw)
}

func renderTasksText(out io.Writer, raw []byte) error {
	var parsed struct {
		Tasks []struct {
			ID     string `json:"id"`
			Title  string `json:"title"`
			Status string `json:"status"`
			FlowID string `json:"flowId"`
		} `json:"tasks"`
		Count int `json:"count"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return writeIndentedJSON(out, raw)
	}
	if len(parsed.Tasks) == 0 {
		_, err := fmt.Fprintln(out, "No tasks found in this workspace.")
		return err
	}
	for _, t := range parsed.Tasks {
		_, _ = fmt.Fprintf(out, "%s\t%s\t%s\t%s\n", t.ID, t.Status, t.FlowID, t.Title)
	}
	return nil
}
