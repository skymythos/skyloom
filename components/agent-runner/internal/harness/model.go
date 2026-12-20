// Package harness 定义原生驱动所需的执行输入，不依赖业务 DTO 或传输 SDK。
package harness

// Model 是业务完成授权后提供的原生模型路由；凭据只用于当前进程，不持久化。
type Model struct {
	LocalCLI            bool
	ProviderID          string
	ModelID             string
	Protocol            string
	BaseURL             string
	APIKey              string
	ContextWindowTokens uint64
	MaxOutputTokens     uint64
	InputModalities     []string
}
