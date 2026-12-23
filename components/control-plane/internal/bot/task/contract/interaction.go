package taskcontract

// InteractionTask 是完整持久记录扫描的最小身份，不包含执行秘密或内存缓存状态。
type InteractionTask struct {
	TaskID          string
	WorkspaceID     string
	Title           string
	CreatedByUserID string
}
type InteractionTaskPage struct {
	Tasks      []InteractionTask
	NextCursor string
}
