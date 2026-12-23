package agentconversation

import (
	"context"
	"database/sql"
	"strconv"
	"strings"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// freezeProjectMemory 保存本轮实际检索结果；历史 Thread 缓存不再提供记忆正文。
func (s *Store) freezeProjectMemory(ctx context.Context, tx *sql.Tx, c api.Conversation, input *api.InstructionSnapshot, query string) (*api.InstructionSnapshot, error) {
	if c.ProjectID == "" || strings.TrimSpace(query) == "" {
		return input, nil
	}
	result := &api.InstructionSnapshot{CapturedAt: time.Now().UTC(), Sources: []api.InstructionSource{}}
	if input != nil {
		for _, source := range input.Sources {
			if source.Kind == "group_context_binding" {
				return input, nil
			}
			if source.Kind != "project_memory" {
				result.Sources = append(result.Sources, source)
			}
		}
	}
	items, err := s.recallProjectMemories(ctx, tx, api.Request{WorkspaceID: c.WorkspaceID, ProjectID: c.ProjectID, Value: encode(api.ProjectMemoryRecallRequest{Query: string([]rune(query)[:min(len([]rune(query)), 500)])})})
	if err != nil {
		return nil, err
	}
	for _, item := range items {
		if item.SourceStatus == "unavailable" {
			continue
		}
		result.Sources = append(result.Sources, api.InstructionSource{Kind: "project_memory", ID: item.ID, Name: item.Title, Version: strconv.FormatUint(item.Revision, 10), Content: item.Content, Enabled: true})
	}
	return result, nil
}
