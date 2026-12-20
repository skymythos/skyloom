// Package workspacesourcev1 定义 provider、首次卷初始化和 Runner 共同核对的来源事实。
// DTO 本身不是授权证明；Runner 必须验证只读挂载、进程身份与一次消费记录。
package workspacesourcev1

const (
	WorkflowRuntimeRoot = "/workspace/.fusion/workflow-runtime"
	EphemeralWorkflow   = "ephemeral_workflow"
	SchemaVersion       = "fusion.workspace-source/v1"
	AnnotationKey       = "fusion.io/workspace-source"
	ConfigMapPrefix     = "fusion-ws-source-"
	ProviderDataKey     = "source.json"
	PodUIDEnv           = "FUSION_WORKSPACE_SOURCE_POD_UID"
	NonceEnv            = "FUSION_WORKSPACE_SOURCE_NONCE"
	ProviderMount       = "/var/run/fusion-workspace-source-provider"
	MarkerMount         = "/var/run/fusion-workspace-source"
	MarkerName          = "marker.json"
	InitVolumeRoot      = "/workspace-source-volume"
	VolumeConsumedName  = ".fusion-source-consumed"
	ProcessConsumedPath = "/var/lib/fusion/workspace-source-process-consumed"
	InitContainerName   = "workspace-source-init"
	ProviderVolumeName  = "workspace-source-provider"
	MarkerVolumeName    = "workspace-source-local"
)

type Binding struct {
	// SourceKind 缺省表示旧PVC来源；临时Task来源必须显式声明，不能省略PVC字段冒充旧合同。
	SourceKind         string `json:"sourceKind,omitempty"`
	Nonce              string `json:"nonce"`
	InstallationID     string `json:"installationId"`
	ProviderInstanceID string `json:"providerInstanceId"`
	OwnerID            string `json:"ownerId"`
	EnvironmentID      string `json:"environmentId"`
	PVCName            string `json:"pvcName"`
	PVCUID             string `json:"pvcUid"`
	SandboxName        string `json:"sandboxName"`
	SandboxUID         string `json:"sandboxUid"`
	SpecDigest         string `json:"specDigest"`
	PodUID             string `json:"podUid"`
	ConsumerGeneration uint64 `json:"consumerGeneration"`
	RunnerImage        string `json:"runnerImage"`
}

// LocalVolume 只携带节点身份和路径摘要；宿主机路径由 provider 审核，绝不下发。
type LocalVolume struct {
	Provisioner     string `json:"provisioner"`
	NodeName        string `json:"nodeName"`
	NodeUID         string `json:"nodeUid"`
	LocalPathDigest string `json:"localPathDigest"`
}

type Volume struct {
	Kind               string       `json:"kind,omitempty"`
	Local              *LocalVolume `json:"local,omitempty"`
	PVName             string       `json:"pvName"`
	PVUID              string       `json:"pvUid"`
	StorageClassName   string       `json:"storageClassName"`
	StorageClassUID    string       `json:"storageClassUid"`
	CSIDriver          string       `json:"csiDriver"`
	VolumeHandleDigest string       `json:"volumeHandleDigest"`
}

type Record struct {
	SchemaVersion string  `json:"schemaVersion"`
	Phase         string  `json:"phase"`
	Binding       Binding `json:"binding"`
	Volume        *Volume `json:"volume,omitempty"`
}

type Result struct {
	SchemaVersion string  `json:"schemaVersion"`
	Status        string  `json:"status"`
	Reason        string  `json:"reason,omitempty"`
	Binding       Binding `json:"binding"`
	Volume        *Volume `json:"volume,omitempty"`
}

type Marker struct {
	SchemaVersion  string `json:"schemaVersion"`
	Status         string `json:"status"`
	Reason         string `json:"reason,omitempty"`
	Nonce          string `json:"nonce"`
	PodUID         string `json:"podUid"`
	ProviderDigest string `json:"providerDigest,omitempty"`
}

type Consumption struct {
	SchemaVersion string `json:"schemaVersion"`
	Nonce         string `json:"nonce"`
	PodUID        string `json:"podUid"`
}
