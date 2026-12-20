package diagnosticexecution

import "context"

// OriginQuery 只支持身份与业务来源筛选；Cursor 为原扫描页的游标。
// UserID/WorkspaceID 必填，其余空值表示该拥有者工作区内的历史查询。
type OriginQuery struct {
	UserID         string
	WorkspaceID    string
	ProjectID      string
	ConversationID string
	TurnID         string
	DelegationID   string
	ExecutionID    string
	Cursor         string
	Limit          int
}

// OriginPage 区分可见记录与扫描进度；空可见页仍可能有 NextCursor。
// 调用方必须以 NextCursor 为空判定结束，不能按 Receipts 长度判断。
type OriginPage struct {
	Receipts   []Receipt
	NextCursor string
}

func validOriginQuery(query OriginQuery) bool {
	if query.UserID == "" || query.WorkspaceID == "" || query.Limit < 1 || query.Limit > 100 {
		return false
	}
	for _, value := range []string{query.UserID, query.WorkspaceID, query.ProjectID, query.ConversationID, query.TurnID, query.DelegationID, query.ExecutionID, query.Cursor} {
		if len(value) > 512 {
			return false
		}
	}
	return true
}

var OriginMatches = originMatches

func originMatches(receipt Receipt, query OriginQuery) bool {
	if receipt.Scope.UserID != query.UserID || receipt.Scope.Target.WorkspaceID != query.WorkspaceID || receipt.Phase != "terminal" || !receipt.Ready {
		return false
	}
	pairs := [][2]string{{query.ProjectID, receipt.Scope.Origin.ProjectID}, {query.ConversationID, receipt.Scope.Origin.ConversationID}, {query.TurnID, receipt.Scope.Origin.TurnID}, {query.DelegationID, receipt.Scope.DelegationID}, {query.ExecutionID, receipt.ExecutionID}}
	for _, pair := range pairs {
		if pair[0] != "" && pair[0] != pair[1] {
			return false
		}
	}
	return receipt.ID > query.Cursor
}

// ForOriginPage 有界扫描终态元数据，逐条授权后返回可见项与原扫描游标。
// 过期或失权记录不会暴露，但不会使后续合法来源永久不可达。
func (s *Service) ForOriginPage(ctx context.Context, query OriginQuery) (OriginPage, error) {
	if s == nil || s.Repository == nil || !validOriginQuery(query) {
		return OriginPage{}, ErrInvalid
	}
	receipts, err := s.Repository.ForOrigin(ctx, query)
	if err != nil {
		return OriginPage{}, err
	}
	page := OriginPage{Receipts: make([]Receipt, 0, len(receipts))}
	if len(receipts) == query.Limit {
		page.NextCursor = receipts[len(receipts)-1].ID
	}
	for _, receipt := range receipts {
		if originMatches(receipt, query) && readableReceipt(receipt, receipt.Scope, s.now()) && s.allowed(ctx, receipt.Scope) == nil {
			page.Receipts = append(page.Receipts, receipt)
		}
	}
	return page, nil
}

// ForOrigin 返回单页可见元数据，供精确来源查询使用；遍历历史须使用 ForOriginPage。
func (s *Service) ForOrigin(ctx context.Context, query OriginQuery) ([]Receipt, error) {
	page, err := s.ForOriginPage(ctx, query)
	return page.Receipts, err
}

// Find 从学习 Source 的受限字段恢复精确 Scope，不要求调用方猜测目标与 context。
// 查询不足以唯一定位时返回冲突；从不选择另一个委托或执行作为替代。
func (s *Service) Find(ctx context.Context, query OriginQuery) (Receipt, error) {
	if query.ConversationID == "" || query.TurnID == "" || query.DelegationID == "" || query.ExecutionID == "" {
		return Receipt{}, ErrInvalid
	}
	query.Limit, query.Cursor = 2, ""
	receipts, err := s.ForOrigin(ctx, query)
	if err != nil {
		return Receipt{}, err
	}
	if len(receipts) == 0 {
		return Receipt{}, ErrNotFound
	}
	if len(receipts) != 1 {
		return Receipt{}, ErrConflict
	}
	return receipts[0], nil
}
