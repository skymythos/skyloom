package groupmaterials

// FailureLabel 用于中文群卡和原生报告；API 仍保留稳定错误码供 Console 本地化。
func FailureLabel(code string) string {
	labels := map[string]string{"size_limit": "材料超过大小限制", "parse_limit": "材料超过解析预算", "parser_unavailable": "解析器不可用", "source_unavailable": "原消息附件无权限或已不可用", "unsupported_or_invalid_file": "格式不支持、文件加密或损坏", "no_readable_content": "未提取到可读文字", "content_partially_extracted": "只提取了部分内容，图片 OCR 不代表图形理解"}
	if v := labels[code]; v != "" {
		return v
	}
	return "材料解析未完成"
}
