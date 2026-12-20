package openapi

import (
	"encoding/json"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const maxToolDirectoryBytes = 2 << 20

// checkToolBudget 在 schema 编译前核对完整工具的 JSON 大小，包含最终名字与转义开销。
// toolBytes 累计已成功编译工具和分隔逗号；另预留外层数组的两个括号。
// 例如两个工具加上本工具超过 2MiB → 立即失败，不再编译本工具或后续 operation。
func (e *Engine) checkToolBudget(tool *mcp.Tool) (int, error) {
	encoded, err := json.Marshal(tool)
	if err != nil {
		return 0, fmt.Errorf("encode OpenAPI tool: %w", err)
	}
	size := len(encoded)
	if len(e.operations) > 0 {
		size++
	}
	if size > maxToolDirectoryBytes-2-e.toolBytes {
		return 0, fmt.Errorf("OpenAPI tool directory exceeds 2MiB")
	}
	return size, nil
}
