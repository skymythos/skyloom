package employee

import "encoding/json"

// ExecutableMethod 固定已执行脚本及运行环境；正文只由私有对象存储按 ArtifactRef 读取。
// 参数化后的代码有变化时必须生成新的 digest，不能沿用旧版本的采用证明。
type ExecutableMethod struct {
	ArtifactRef    string          `json:"artifactRef"`
	SourceDigest   string          `json:"sourceDigest"`
	CompiledDigest string          `json:"compiledDigest"`
	RuntimeDigest  string          `json:"runtimeDigest"`
	SDKVersion     string          `json:"sdkVersion"`
	EntryPoint     string          `json:"entryPoint"`
	InputSchema    json.RawMessage `json:"inputSchema"`
	RequiredTools  []string        `json:"requiredTools"`
}
