package agentruntime

// Descriptor 是 Harness 自有的兼容定义；版本直接读取同一安装锁，传输层按需编码。
type Descriptor struct {
	RuntimeID          string     `json:"runtimeId"`
	DisplayName        string     `json:"displayName"`
	AdapterPackage     string     `json:"adapterPackage"`
	AdapterVersion     string     `json:"adapterVersion"`
	ACPProtocolVersion uint32     `json:"acpProtocolVersion"`
	AgentName          string     `json:"agentName"`
	AgentVersion       string     `json:"agentVersion"`
	ModelProtocols     []string   `json:"modelProtocols"`
	WorkModes          []WorkMode `json:"workModes"`
}

// WorkMode 声明已支持的工作模式。
type WorkMode struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}
