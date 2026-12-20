package systemskills

// DefaultBundles 返回随 Harness 默认注入的系统 Skill 独立副本（不含飞书业务 Skill）。
func DefaultBundles() []Bundle {
	defaults := builtinDefaultBundles()
	out := make([]Bundle, len(defaults))
	for i, bundle := range defaults {
		out[i] = cloneBundle(bundle)
	}
	return out
}

// Builtin 返回一份 Harness 内置 Skill 的独立副本，供没有本地文件系统的助手按需读取。
// 它不查 Marketplace、不解析 latest，也不把飞书目录复制到每次助手请求中。
func Builtin(name string) (Bundle, bool) {
	for _, bundle := range builtinDefaultBundles() {
		if bundle.Name != name {
			continue
		}
		return cloneBundle(bundle), true
	}
	return Bundle{}, false
}

func cloneBundle(bundle Bundle) Bundle {
	result := bundle
	result.Files = make([]File, len(bundle.Files))
	for i, file := range bundle.Files {
		result.Files[i] = file
		result.Files[i].Content = append([]byte(nil), file.Content...)
	}
	return result
}
