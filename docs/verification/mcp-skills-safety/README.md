# SEP-2640 Skills over Streamable HTTP 协议安全证明（L4）

本目录保存 `libraries/mcp/mcpskills` 的 URI 安全约束、SHA-256 摘要校验、`allowScripts` 开关与传输层能力宣告门禁（Streamable HTTP 独占、旧版 `/sse/{id}` 永不宣告）的 Lean 4 证明（对应 Route A Phase A1.2）。

## 模型与代码对应关系

| Lean 4 定理 | 实际代码位置 | 对应测试 |
| --- | --- | --- |
| `AdvertiseExtension` 仅在 `TransportStreamableHTTP` 成立，`/sse/{id}` 恒为 `false` | `libraries/mcp/mcpskills/types.go`、`components/mcp-gateway/internal/gateway/skills_extension.go` | `mcpskills_test.go`、`skills_extension_test.go` |
| `ParseSkillURI` 拒绝路径穿越与非法字符、`VerifyContentDigest` 防内容篡改 | `libraries/mcp/mcpskills/uri.go`、`libraries/mcp/mcpskills/verify.go`、`managed/mcp_bridge_skills.go` | `mcpskills_test.go`、`mcp_bridge_skills_test.go`、`builtinmcp/skills_test.go` |

## 复跑命令

```bash
python3 scripts/formal/scripts/run_lean.py \
  docs/verification/mcp-skills-safety/MCPSkillsProtocolSafety.lean \
  --mutants-dir docs/verification/mcp-skills-safety/mutants \
  --report-out docs/verification/mcp-skills-safety/lean_report.md \
  --json-out docs/verification/mcp-skills-safety/lean_results.json
```

## 同步基线（sync_commit）

- `sync_commit`: `1b3917d93f4eb82789f1f6b935e5a5add7820643`
- 受保护源码与指纹校验清单见同目录 `manifest.json`，由 `python3 scripts/quality/check_formal_sync.py check` 在推送前强制核对。
