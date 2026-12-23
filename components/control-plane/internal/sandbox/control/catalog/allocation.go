package sandboxcatalog

import (
	"context"
	"time"
)

// ActiveAllocation 是一条仍占用容量的冻结实例。Unattributed 表示能确认有占用，
// 但无法证明它属于哪个集群或数量。CPUMillis 或 MemoryMiB 为负表示数量无法证明。
type ActiveAllocation struct {
	ProviderInstanceID string
	Identity           string
	CPUMillis          int64
	MemoryMiB          int64
	Unattributed       bool
}

// AllocationWitness 列出可信的冻结实例。读失败或无法列出时，水位必须保持 unknown。
type AllocationWitness interface {
	ListActiveAllocations(context.Context) ([]ActiveAllocation, error)
}

// ResourceReservation 是一条按实例身份冻结的资源账本。
// 同一 identity 只保留一行，释放后仍留在账本里，便于区分“未知”和“已记录为 0”。
type ResourceReservation struct {
	ProviderInstanceID string
	Identity           string
	CPUMillis          int64
	MemoryMiB          int64
	Revision           uint64
	Released           bool
	UpdatedAt          time.Time
}

type allocationTally struct {
	cpu    int64
	memory int64
	seen   bool
}

func tallyReservations(rows []ResourceReservation) map[string]allocationTally {
	totals := map[string]allocationTally{}
	for _, row := range rows {
		current := totals[row.ProviderInstanceID]
		current.seen = true
		if !row.Released {
			current.cpu += row.CPUMillis
			current.memory += row.MemoryMiB
		}
		totals[row.ProviderInstanceID] = current
	}
	return totals
}
