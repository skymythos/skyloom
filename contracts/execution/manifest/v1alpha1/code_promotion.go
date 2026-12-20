package v1alpha1

import "fmt"

// ValidateCodePromotionOrder 要求推进同一 Task 分支的节点形成有序链。
// 只读分支仍可并行；DAG 顺序不代表两个独立代码分支能够自动合并。
// 调用方先验证节点唯一、依赖存在和无环。
func ValidateCodePromotionOrder(dependencies map[string][]string, writers []string) error {
	ancestors := make(map[string]map[string]bool, len(writers))
	for _, writer := range writers {
		if _, exists := dependencies[writer]; !exists {
			return fmt.Errorf("code promotion worknode %q is missing", writer)
		}
		seen := map[string]bool{}
		pending := append([]string(nil), dependencies[writer]...)
		for len(pending) > 0 {
			id := pending[len(pending)-1]
			pending = pending[:len(pending)-1]
			if seen[id] {
				continue
			}
			seen[id] = true
			pending = append(pending, dependencies[id]...)
		}
		ancestors[writer] = seen
	}
	for i, writer := range writers {
		for _, other := range writers[i+1:] {
			if !ancestors[writer][other] && !ancestors[other][writer] {
				return fmt.Errorf("code-promoting worknodes %q and %q require an explicit dependency order; parallel Task branch promotion cannot merge code", writer, other)
			}
		}
	}
	return nil
}
