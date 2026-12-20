package systemskills

// AuthoringSkill 返回平台资源创建引导 SOP Skill 的深拷贝副本，仅供平台助手按需读取，
// 不加入默认 Sandbox Bundles，以免改变开发沙箱默认注入集合。
func AuthoringSkill() Bundle {
	return cloneBundle(builtinAuthoringBundle())
}
