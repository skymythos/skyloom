package workspaceagent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	sharedruntime "github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
)

var projectRuntimeCatalogOrder = []string{"pi", "claude", "codex", "deepseek", "qwen"}

type projectRuntimeCatalogArguments struct {
	WorkspaceID string `json:"workspaceId,omitempty"`
	RuntimeID   string `json:"runtimeId,omitempty"`
}

type projectRuntimeCatalogEntry struct {
	RuntimeID       string           `json:"runtimeId"`
	DisplayName     string           `json:"displayName,omitempty"`
	Available       bool             `json:"available"`
	DefaultModelRef *ModelRef        `json:"defaultModelRef,omitempty"`
	Models          []AvailableModel `json:"models"`
}

type projectRuntimeCatalogResult struct {
	Runtimes []projectRuntimeCatalogEntry `json:"runtimes"`
}

func projectRuntimeCatalogDefinition() agentruntime.RuntimeToolDefinition {
	schema := `{"type":"object","additionalProperties":false,"properties":{"runtimeId":{"enum":["pi","claude","codex","deepseek","qwen"]}}}`
	return projectThreadDefinition(
		agentruntime.RuntimeToolQuery,
		"project_runtime_catalog",
		"只读查询当前项目可用运行器（pi、claude、codex、deepseek、qwen）及其兼容个人模型和默认模型引用；派发仅在需显式指定运行器或模型时调用。",
		schema,
	)
}

func (a *Application) projectRuntimeCatalogTool(ctx context.Context, principal iam.Principal, turn Turn, raw json.RawMessage) (json.RawMessage, error) {
	runtimes, err := parseProjectRuntimeCatalogRuntimes(raw, turn.WorkspaceID)
	if err != nil {
		return nil, err
	}
	entries := make([]projectRuntimeCatalogEntry, 0, len(runtimes))
	for _, runtimeID := range runtimes {
		entry, queryErr := a.projectRuntimeCatalogEntry(ctx, principal, turn.WorkspaceID, runtimeID)
		if queryErr != nil {
			return nil, queryErr
		}
		entries = append(entries, entry)
	}
	return json.Marshal(projectRuntimeCatalogResult{Runtimes: entries})
}

func parseProjectRuntimeCatalogRuntimes(raw json.RawMessage, workspaceID string) ([]string, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return projectRuntimeCatalogOrder, nil
	}
	var args projectRuntimeCatalogArguments
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&args) != nil || decoder.Decode(&struct{}{}) != io.EOF {
		return nil, ErrInvalid
	}
	if args.WorkspaceID != "" && args.WorkspaceID != workspaceID {
		return nil, ErrForbidden
	}
	rt := strings.TrimSpace(args.RuntimeID)
	if rt == "" {
		return projectRuntimeCatalogOrder, nil
	}
	if !slices.Contains(projectRuntimeCatalogOrder, rt) {
		return nil, ErrInvalid
	}
	return []string{rt}, nil
}

func (a *Application) projectRuntimeCatalogEntry(ctx context.Context, principal iam.Principal, workspaceID, runtimeID string) (projectRuntimeCatalogEntry, error) {
	entry := projectRuntimeCatalogEntry{RuntimeID: runtimeID, Models: []AvailableModel{}}
	if descriptor, ok := sharedruntime.Lookup(runtimeID); ok {
		entry.DisplayName = descriptor.DisplayName
	}
	available, err := a.ListAvailableModels(ctx, principal, workspaceID, ConversationTypeAgentSession, runtimeID)
	if err != nil {
		if ctx.Err() != nil {
			return projectRuntimeCatalogEntry{}, ctx.Err()
		}
		if errors.Is(err, ErrForbidden) {
			return projectRuntimeCatalogEntry{}, err
		}
		return entry, nil
	}
	if len(available.Models) > 0 {
		entry.Available = true
		entry.Models = available.Models
		entry.DefaultModelRef = available.DefaultModelRef
	}
	return entry, nil
}
