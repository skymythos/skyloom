# 每日简报 Flow 种子

可复现的定时 Flow：`daily-brief`。每天 **08:30（Asia/Shanghai）** 运行，忙时策略为 **queue**，总时限 **20** 分钟。跨 Run 状态通过定义级 `state` 绑定：把节点 `brief` 的 `state` 输出注入本次的 `previous_state` 任务参数。

## 前置条件（生产）

1. **飞书群绑定**（写入定义且要通过 `definition-check` / 发布时必选）：
   - 组织已在 Console 启用飞书**消息渠道**（长连接配置由运维/企业连接完成）。
   - 工作区管理者执行 `POST /api/v1/lark/chat-binding-save`：

     ```json
     {
       "workspaceId": "<工作区 ID>",
       "externalChatId": "<飞书群 chat_id>",
       "chatType": "group"
     }
     ```

     或使用种子脚本的 `--bind-chat`（同上 API）。不要附带 API 未定义的字段（例如 `enabled`）。

2. **运行环境**：`environmentId` 对应的环境已挂载联网搜索或网页抓取的 MCP/能力（与 `--capability` 一致）。

3. **模型**：通过 `--model` 传入节点模型引用。生产环境常用 `task-default`（工作区须能解析）。

## 文件

| 文件 | 作用 |
|------|------|
| `definition.json` | Flow 骨架（占位符由种子脚本替换） |
| `prompt.md` | `brief` 节点提示词 |

## 种子脚本

```bash
python3 deploy/tools/flows/seed-flow.py \
  --base-url https://<控制台> \
  --workspace <工作区 ID> \
  --definition tests/e2e/agents/fixtures/daily-brief \
  --deliver-to <飞书 externalChatId> \
  --environment <环境 ID> \
  --capability mcp/<name>@<version> \
  --model task-default \
  --bind-chat
```

- 未加 `--bind-chat` 时，脚本会**省略**定义中的 `deliverTo`（避免未绑定群导致校验失败）；生产环境写入投递目标时请始终加 `--bind-chat`。
- 使用已登录 Console 的 **session Cookie**（`--cookie-file`）或 `--email` / `--password`。
- 内容未变时**不会**产生新 revision。可选 `--check`：发布前 `definition-check`。
- 可选 `--create-token`：需 A1；无接口时脚本跳过并打印警告。

### local-verify（`scripts/local-verify/stack.sh up`）

仅验证 save / publish / 幂等与 `definition-check`（**不含**群绑定与 IM 投递；占位 `--deliver-to` 不会写入定义，投递由 C4 端到端覆盖）：

```bash
python3 deploy/tools/flows/seed-flow.py \
  --base-url http://127.0.0.1:8080 \
  --email admin@fusion-local.test \
  --password local-verify-pass-123 \
  --cookie-file .fusion/local-verify/session.cookies \
  --workspace "$(python3 -c "import sys; sys.path.insert(0,'scripts/local-verify'); import lib; c=lib.Client(); c.login(); print(c.workspace_id())")" \
  --definition tests/e2e/agents/fixtures/daily-brief \
  --deliver-to oc_daily_brief_placeholder \
  --prepare-local \
  --environment-name daily-brief-local \
  --model local::fake-model \
  --check
```

连续执行两次；第二次应打印「已是最新」且 revision 不变。

## 测试

```bash
python3 tests/helm/test-seed-flow.py
```
