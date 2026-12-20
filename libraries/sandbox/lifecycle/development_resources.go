package sandbox

import "context"

// DevelopmentResourceSnapshot 是个人开发机 Sandbox CR 中 runner 资源的实际快照。
// ResourceUID 保护对象身份；ResourceVersion 供调用方记录观察点，写入时由 provider
// 重新读取当前版本并执行 CAS，以容忍控制器更新状态造成的版本推进。
type DevelopmentResourceSnapshot struct {
	Resources          ResourceRequirements     `json:"resources"`
	ResourceUID        string                   `json:"resourceUid"`
	ResourceVersion    string                   `json:"resourceVersion"`
	WorkspaceReference string                   `json:"pvcName"`
	WorkspaceIdentity  string                   `json:"pvcUid"`
	Runtime            DevelopmentRuntimeImages `json:"runtime"`
}

// DevelopmentResourceResizer 只调整已停止个人开发机的 runner CPU 与内存。
// Inspect 允许运行中读取；Resize 要求运行时 Pod 已退出，且只接受有身份栅栏的原配置
// 或带目标栅栏的完整目标配置。结果不确定时实现必须读回确认，不删除 Sandbox 或 PVC。
type DevelopmentResourceResizer interface {
	InspectDevelopmentResources(context.Context, Handle) (DevelopmentResourceSnapshot, error)
	ResizeDevelopmentResources(context.Context, Handle, DevelopmentResourceSnapshot, ResourceRequirements) error
}
