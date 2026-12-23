package personalmemory

import (
	"context"
)

type Repository interface {
	ListMemories(context.Context, string) ([]Memory, error)
	GetMemory(context.Context, string, string) (Memory, error)
	SaveMemory(context.Context, Memory, uint64) (Memory, error)
	DeleteMemory(context.Context, string, string, uint64) error
	GetSettings(context.Context, string) (Settings, error)
	SaveSettings(context.Context, Settings, uint64) (Settings, error)
	ListProfiles(context.Context, string) ([]AgentProfile, error)
	GetProfile(context.Context, string, string) (AgentProfile, error)
	SaveProfile(context.Context, AgentProfile, uint64) (AgentProfile, error)
	CreateSnapshot(context.Context, Snapshot) error
	GetSnapshot(context.Context, string, string) (Snapshot, error)
	SaveRecallEvent(context.Context, RecallEvent) error
	GetRecallEvent(context.Context, string, string) (RecallEvent, error)
	ListRecallEvents(context.Context, string, uint) ([]RecallEvent, error)
	ListRecallEventsPage(context.Context, string, uint, uint) ([]RecallEvent, int, error)
	SearchMemories(context.Context, string, string, uint) ([]Memory, error)
}

// MemoryHistoryRepository 提供同一用户、同一记忆的不可变 revision 读取。
// 删除后的条目不在此接口中恢复；恢复仍须经过当前 head 的 CAS 保存。
type MemoryHistoryRepository interface {
	History(context.Context, string, string) ([]Memory, error)
}
