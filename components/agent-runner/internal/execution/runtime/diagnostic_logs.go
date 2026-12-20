package taskruntime

// SanitizeDiagnosticLog 由持有冻结凭据的任务运行时完成脱敏，调用方不接触秘密。
func (runtime *ACPRuntime) SanitizeDiagnosticLog(value string) string {
	return runtime.driver.SanitizeDiagnosticLog(value)
}
