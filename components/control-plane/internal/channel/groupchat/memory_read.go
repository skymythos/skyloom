package groupchat

import (
	"context"
	"errors"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/jackc/pgx/v5"
)

// Memories 在当前成员权限下读取群记忆；每次重验来源修订及话题历史范围。
// 退出成员返回 ErrForbidden；来源撤回或修订的条目不参与展示和后续召回。
func (s *Service) Memories(ctx context.Context, p iam.Principal, groupID string) ([]Memory, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer rollback(ctx, tx)
	g, err := s.authorized(ctx, tx, p, groupID, false)
	if err != nil {
		return nil, err
	}
	refs, err := memoryReferences(ctx, tx, g.ID)
	if err != nil {
		return nil, err
	}
	values := []Memory{}
	for _, ref := range refs {
		value, err := s.readMemory(ctx, ref[0], ref[1])
		if err != nil {
			return nil, err
		}
		if value.GroupChatID != g.ID {
			return nil, ErrConflict
		}
		err = s.memorySource(ctx, tx, g, value.Source)
		if hiddenMemorySource(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	return values, tx.Commit(ctx)
}
func memoryReferences(ctx context.Context, tx pgx.Tx, groupID string) ([][2]string, error) {
	rows, err := tx.Query(ctx, `SELECT body_key,digest FROM fusion_group_memory_refs WHERE group_id=$1 ORDER BY id LIMIT 201`, groupID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	refs := [][2]string{}
	for rows.Next() {
		var key, digest string
		if err = rows.Scan(&key, &digest); err != nil {
			return nil, err
		}
		refs = append(refs, [2]string{key, digest})
	}
	if len(refs) > 200 {
		return nil, ErrWaitingContext
	}
	return refs, rows.Err()
}

func hiddenMemorySource(err error) bool {
	return errors.Is(err, ErrForbidden) || errors.Is(err, ErrConflict) || errors.Is(err, ErrNotFound)
}

func (s *Service) filterAuthorizedMemories(ctx context.Context, tx pgx.Tx, groupID string, refs [][2]string, minHistoryFrom int64) ([]Memory, error) {
	values := []Memory{}
	for _, ref := range refs {
		value, err := s.readMemory(ctx, ref[0], ref[1])
		if err != nil {
			return nil, err
		}
		if value.GroupChatID != groupID {
			return nil, ErrConflict
		}
		sErr := s.memorySourceForHistoryFrom(ctx, tx, groupID, value.Source, minHistoryFrom)
		if hiddenMemorySource(sErr) {
			continue
		}
		if sErr != nil {
			return nil, sErr
		}
		values = append(values, value)
	}
	return values, nil
}

func (s *Service) MemoriesForAgent(ctx context.Context, groupID string, agentHistoryFrom int64) ([]Memory, error) {
	if groupID == "" {
		return nil, ErrInvalid
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer rollback(ctx, tx)
	groupID, err = resolveCanonicalLiveGroup(ctx, tx, groupID)
	if err != nil {
		return nil, err
	}
	refs, err := memoryReferences(ctx, tx, groupID)
	if err != nil {
		return nil, err
	}
	values, err := s.filterAuthorizedMemories(ctx, tx, groupID, refs, max(agentHistoryFrom, 1))
	if err != nil {
		return nil, err
	}
	return values, tx.Commit(ctx)
}
