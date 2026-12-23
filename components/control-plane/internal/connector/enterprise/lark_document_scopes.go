package enterpriseconnector

// 个人文档授权包含来源目录浏览、链接解析与正文读取所需的最小只读权限。
// 登录仍只使用LoginScopes；已有grant不增加权限，须由用户显式重新授权。
func larkDocumentReadScopes() []string {
	return []string{
		"docs:document.content:read",
		"docx:document:readonly",
		"space:document:retrieve",
		"drive:drive.metadata:readonly",
		"wiki:space:retrieve",
		"wiki:node:retrieve",
		"wiki:node:read",
		"offline_access",
		"contact:user.base:readonly",
	}
}
