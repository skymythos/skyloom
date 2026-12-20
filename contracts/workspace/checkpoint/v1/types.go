// Package workspacecheckpoint 定义完整内容检查点的不可变清单。
package workspacecheckpoint

import (
	taskworkspace "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/task/v1"
	"time"
)

// Ref 只引用已发布且摘要校验的清单；它和执行代次由 Runner 同事务接受。
type Ref struct {
	ID     string `json:"id"`
	SHA256 string `json:"sha256"`
}

// Manifest 覆盖 Task 材料和所选阶段代码、当前产物；根是逻辑名称，不含宿主路径。
type Manifest struct {
	Schema         int                 `json:"schema"`
	Scope          taskworkspace.Scope `json:"scope"`
	SourceIdentity string              `json:"sourceIdentity"`
	CreatedAt      time.Time           `json:"createdAt"`
	Roots          []Root              `json:"roots"`
}

type Root struct {
	Name    string  `json:"name"`
	Entries []Entry `json:"entries"`
}

// Entry 保存完整目录枚举；缺失条目代表该版本不存在，文件内容由 SHA256 定位。
type Entry struct {
	Path   string `json:"path"`
	Type   string `json:"type"`
	Mode   uint32 `json:"mode"`
	Size   int64  `json:"size,omitempty"`
	SHA256 string `json:"sha256,omitempty"`
}
