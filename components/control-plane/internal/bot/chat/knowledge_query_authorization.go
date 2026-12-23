package workspaceagent

import (
	"context"
	"encoding/json"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type knowledgeQueryGuard struct {
	principal iam.Principal
	turn      Turn
	query     AuthorizedQueryTool
}

// guardKnowledgeQueries 在每次召回前后复核成员身份和活动 Turn。
// 查询注册表只负责工具策略；不能让模型等待期间撤销的成员资格继续读取知识。
func (w *Worker) guardKnowledgeQueries(ctx context.Context, turn Turn, queries []AuthorizedQueryTool) ([]AuthorizedQueryTool, error) {
	principal, ok := iam.PrincipalFromContext(ctx)
	if !ok {
		return nil, ErrForbidden
	}
	for i, original := range queries {
		if original.Definition().Name != "knowledge_recall" {
			continue
		}
		guard := knowledgeQueryGuard{principal: principal, turn: turn, query: original}
		queries[i].executor = QueryToolExecutorFunc(func(callCtx context.Context, call QueryToolCall) (json.RawMessage, error) {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			return w.executeKnowledgeQuery(callCtx, guard, call)
		})
	}
	return queries, nil
}

func (w *Worker) executeKnowledgeQuery(ctx context.Context, guard knowledgeQueryGuard, call QueryToolCall) (json.RawMessage, error) {
	current, err := w.currentTurnToolPrincipal(ctx, guard.principal, guard.turn)
	if err != nil {
		return nil, err
	}
	output, err := guard.query.ExecuteQuery(iam.WithPrincipal(ctx, current), call)
	if err != nil {
		return nil, err
	}
	if _, err = w.currentTurnToolPrincipal(ctx, guard.principal, guard.turn); err != nil {
		return nil, err
	}
	return output, nil
}
