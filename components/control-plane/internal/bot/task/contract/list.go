package taskcontract

// ListQuery 定义工作区任务列表的完整查询范围；页码从 1 开始。
type ListQuery struct {
	WorkspaceID string
	Query       string
	Status      TaskStatus
	Page        int
	Size        int
}

type ListPage struct {
	Tasks []Snapshot
	Total int
}

// Valid 拒绝非法状态及会导致分页偏移溢出的输入。
func (query ListQuery) Valid() bool {
	if query.WorkspaceID == "" || query.Page < 1 || query.Size < 1 || query.Size > 100 || query.Page-1 > int(^uint(0)>>1)/query.Size {
		return false
	}
	switch query.Status {
	case "", TaskCreating, TaskRunning, TaskPaused, TaskCompleted, TaskFailed, TaskCanceled:
		return true
	default:
		return false
	}
}
