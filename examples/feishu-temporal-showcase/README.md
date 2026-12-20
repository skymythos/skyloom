# 飞书 / PR → Fusion Automation → Temporal 测试示例

这是本地 showcase：复用官方飞书 CLI 的长连接和 Fusion 已发布的 Automation。PR 用 `gh api` 每 15 秒轮询 head，首次观察或 head 变化时执行；没有冒充 GitHub Webhook 事件，也不写 GitHub 评论。

流程：**设计 → 实现 → 独立测试**（当前最小验收版本三个角色均使用 Pi）。角色及模型通过 Agent Hub 固定发布解析，桥接脚本不维护 runtime 目录。

产物是独立 Go 模块，演示 Temporal 调用 Fusion Automation 的 HTTP 合同，测试成功、HTTP 503 重试、失败和取消。测试使用 Temporal SDK testsuite 和真实 HTTP activity 对接 `httptest`；没有将 Fusion 核心迁移到 Temporal，也不证明生产 Temporal Server 可用。

当前可重复案例使用明确标记的故障注入夹具：把只接受 `200` 的判定交给三个角色，设计定位、实现修正为接受 `2xx`、测试以创建接口真实的 `202` 响应验证修复。夹具不是 main 的已确认缺陷。PR #135 只是演示监听的锚点；它本身是前端名称修复。

`temporal/` 保存已按真实 HTTP 字段修正并验证的独立源码。故障注入仅存在于本地测试夹具，不修改仓库中的正确版本。`--module-ref` 是对象存储内该夹具的 `ArtifactRef` JSON 文件（uri/name/mediaType/sizeBytes/sha256），由本地验收准备，不包含凭据。

## 本地运行

前提：本机 Fusion、有效的 Fusion 会话 Cookie、已发布的三阶段流程、可访问仓库的 `gh` 账号、飞书测试群对应的官方 CLI profile。App Secret 只通过官方 CLI 的 `config init --app-secret-stdin` 输入，不能写进脚本、命令参数或仓库。

```sh
# 下列变量填本机实际值。Cookie 是已有登录产生的 Netscape cookie 文件。
export SHOWCASE_COOKIES=/absolute/path/to/session.cookies
export SHOWCASE_WORKSPACE=workspace-id
export SHOWCASE_REVISION=4
export SHOWCASE_MODULE_REF=/absolute/path/to/module-ref.json

python3 showcase.py feishu --profile fusion-showcase --chat-id oc_TEST_GROUP \
  --cookies "$SHOWCASE_COOKIES" --workspace "$SHOWCASE_WORKSPACE" \
  --revision "$SHOWCASE_REVISION" --module-ref "$SHOWCASE_MODULE_REF" --state /tmp/fusion-showcase/events.json \
  --duration 1200

python3 showcase.py pr --pr 135 \
  --cookies "$SHOWCASE_COOKIES" --workspace "$SHOWCASE_WORKSPACE" \
  --revision "$SHOWCASE_REVISION" --module-ref "$SHOWCASE_MODULE_REF" --state /tmp/fusion-showcase/events.json \
  --duration 1200
```

只在指定测试群接收用户发送的 `/showcase temporal https://github.com/SkyMythos-ai/fusion-harness/pull/135`。支持飞书把链接渲染成 Markdown。群 ID、发送者类型、明确命令与仓库路径都有校验，消息和 PR 文本不参与 shell 拼接。

`--catch-up` 可补收该群最近 10 条中的明确命令；通常启动后再发消息即可。`--state` 按工作区、流程、发布版本与 PR head 持久保存唯一 Run 回执；飞书与 PR 两个 watcher 必须共用同一文件；文件锁串行化创建请求，跨入口复用已有 Run。相同事件向 Fusion 发送稳定的 `Idempotency-Key`。只接受本机 HTTP Fusion 地址，避免将本地会话发送到远程。

该脚本是有时限的前台演示进程，最长 30 分钟。没有安装永久后台服务。连接失败会退出并报告错误；失败 Run 不因轮询自动重跑，修改案例后发布新版本再执行；重启后只支持最近 10 条补收，不提供完整历史可靠消费保证。不自动提交、推送、合并或向群发送消息。

## 验证

```sh
python3 -m unittest discover -s . -v
# 下载并解压 Automation 最终产物后，在其 Go 模块目录执行：
GOWORK=off GOTOOLCHAIN=local go test -race -count=1 -v ./...
```

实际运行链接、各阶段状态、产物 SHA256 和测试日志见本次本地验收记录。它们含本地工作区和运行标识，不写入通用示例配置。
