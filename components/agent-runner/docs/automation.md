# Automation Worker

Worker 执行一个 Fusion Agents 编排 Run。控制面为每个 Run 创建一个 Sandbox（agent-run 用途），在其中启动 Worker：

```sh
fusion-harness workflow --execution-engine=automation --address=0.0.0.0:8081 --runtime-dir=/var/lib/fusion
```

Sandbox 的生命周期、实例序号和限制见 [ADR](../../../context-kg/technical/adr/automation-run-sandbox.md)。`<runtime-dir>` 是 Sandbox 的临时卷，Sandbox 删除时一起删除。Worker 只服务一个 Run，其他 Run ID 按不存在处理。

控制面下发的环境变量：

| 变量 | 说明 |
|---|---|
| FUSION_AUTOMATION_WORKSPACE_ID | 流程所在的工作区 |
| FUSION_AUTOMATION_RUN_ID | 这个 Sandbox 执行的 Run |
| FUSION_AUTOMATION_RUNTIME_GENERATION | Sandbox 的实例序号，写入 Run 的 RuntimeGeneration |
| FUSION_AUTOMATION_WORKER_TOKEN | 按 Run 和实例派生的令牌，经一次性 Secret Lease 下发 |
| FUSION_AUTOMATION_ARTIFACT_* | 产物存储的端点、桶、区域、PATH_STYLE；ACCESS_KEY_ID 和 SECRET_ACCESS_KEY 经 Secret Lease 下发 |
| FUSION_MCP_ALLOW_PLAINTEXT | MCP 地址规则，与控制面相同 |
| FUSION_AUTOMATION_CACHE_BYTES | 可选，能力包缓存的上限（字节），默认 2 GiB |

Worker 没有自己的模型配置，也不读取模型密钥。Control Plane 在每次派发和恢复时，从平台 LLM 网关解析节点用到的每个模型，随执行请求下发（`ExecuteRequest.Models`）：

- **来源。** 计费来源总是流程所在的工作区：工作区有这个网关的密钥时用工作区密钥，没有时用平台密钥。准入时把来源和密钥版本冻结到 `Run.Models`，派发和恢复都解析同一个版本。
- **校验。** 请求必须为定义用到的每个模型带一项凭据，否则 Worker 以 400 拒绝。节点只使用请求中的凭据。设置了预算的 Run 使用凭据冻结的价格。
- **保存。** 凭据只在内存中：不进入请求摘要、journal、状态文件和日志。Worker 重启后，Control Plane 在恢复请求中重新下发。

模型协议决定 ACP：Anthropic Messages 使用 Claude，OpenAI Responses 使用 Codex，OpenAI Chat Completions 使用 Pi。节点超时与取消终止 ACP 进程组。

## 文件与产物存储

节点的文件输入和输出保存在 S3 兼容的产物存储中，不使用持久卷。Worker 读取 `FUSION_AUTOMATION_ARTIFACT_*`（端点、桶、区域、PATH_STYLE 和两个访问密钥）。对象键是 `automation/<工作区>/runs/<run>/<节点>/a<次数>/<文件>`，所以产物可以与知识库或能力资产共用一个桶。

没有配置产物存储时，文件不能暂存，也不能上传。我们选择在派发时失败，不在运行中静默丢弃文件：

- **派发。** 流程有节点显式声明文件（`file[]` 输入，或声明的输出中有 `file[]` 字段）时，Control Plane 让 Run 以 `artifact_store_unavailable` 失败，原因中带节点 ID，Run 不发往 Worker。
- **隐式输出。** 没有声明输出的节点有可选的隐式 `files` 输出。没有产物存储时，这种节点照常执行，只是不收集文件。
- **Worker。** Worker 没有产物存储而收到声明了文件的节点时，这个节点失败，不静默跳过。

## 能力包与 MCP

Worker 不在本地配置能力。Control Plane 在派发时给出每个节点要安装的包（`NodeMaterialization.Packages`）、已渲染的 MCP 端点（`MCPEndpoints`），以及这次派发的下载凭据（`ExecuteRequest.Downloads`）。下载凭据是临时凭据：不写入 Run 记录，不写入日志；Run 恢复时 Control Plane 签发新的凭据。

- **校验。** 包必须在节点的 `capabilities` 中，并且摘要等于 Revision 锁定的摘要，否则节点失败。
- **下载。** Worker 用 `Authorization: Bearer <token>` 请求 `<baseUrl>/<digest>`，大小上限约 129 MiB，整体超时 5 分钟，然后校验 ZIP 的 SHA-256。
- **缓存。** 包解压到 `<runtime-dir>/automation/cache/sha256/<digest>/tree`，先写入 `cache/tmp` 再整体改名。解压时在 `manifest.json` 记录每个文件的 SHA-256；每次使用前重新校验。文件不一致时节点失败，原因是 `capability package <ref> digest mismatch`，Worker 删除这个包，下次使用时重新下载。缓存在 Sandbox 的临时卷上：同一 Run 的步骤共用缓存，每个 Sandbox 从空缓存开始。
- **淘汰。** 缓存超过 `FUSION_AUTOMATION_CACHE_BYTES` 时，删除最久没有使用的包。运行中的 Run 和步骤使用的包不删除。
- **安装。** Skill 链接到步骤主目录的 `.claude/skills/<name>`、`.codex/skills/<name>` 和 `.pi/agent/skills/<name>`，Agent 自己发现 Skill，提示词不列出路径。CLI 包 `bin/` 中的每个文件设为可执行，链接到 `.fusion/bin`，这个目录在子进程 `PATH` 的最前面。同名的 Skill 或命令使节点失败。
- **预取。** Run 开始或恢复时，Worker 在后台下载全部节点的包。步骤开始时只等待自己的包。
- **主目录模板。** Worker 启动时把系统 Skill 和固定配置写入 `<runtime-dir>/automation/home-template` 一次。每个步骤的主目录复制其中的小文件，并链接其余目录。
- **MCP。** Worker 把 `MCPEndpoints` 直接交给 Agent。端点地址和请求头值不写入日志。

日志字段：

| 消息 | 字段 |
|---|---|
| `capability package downloaded` | `run`、`ref`、`digest`、`bytes`、`ms` |
| `automation step prepared` | `run`、`node`、`packages`、`cacheHits`、`cacheMisses`、`waitMs`（等待下载）、`installMs`（建立链接）、`prepareMs`（主目录、配置和包的总时间） |
| `capability package evicted` | `digest`、`bytes` |

`GET /automation/info` 要求 Bearer，返回 `{"platform": "<GOOS>/<GOARCH>"}`。Control Plane 发布时用它检查 CLI 包的平台。

控制面经 Sandbox 的 ClusterIP Service（`http://<sandbox>.<namespace>.svc:8081`）调用 Worker，只有控制面能访问这个端口。没有开启 Automation 时，Run 保持排队。

## 路由

所有路由除探针外都要求 `Authorization: Bearer <FUSION_AUTOMATION_WORKER_TOKEN>`（常量时间比较，失败 401）。

| 路由 | 方法 | 说明 |
|---|---|---|
| `/automation/runs` | POST | 启动 Run |
| `/automation/runs/<id>` | GET、DELETE | 读取或取消 Run，查询参数 `workspaceId` 必须等于本 Worker 的 Workspace |
| `/automation/runs/<id>/recover` | POST | 显式恢复 Run |
| `/automation/runs/<id>/journal` | GET、PUT | 导出 waiting 或终态 Run 的 journal；导入控制面保存的 journal |
| `/automation/info` | GET | Worker 执行平台，见上文 |
| `/automation/healthz` | GET | 部署探针，不要求 Bearer；运行服务已构造时 200，否则 503 |

Worker 不再承载助手会话，也不列出模型。旧的 `/automation/agent-sessions/*` 和 `/automation/models` 路由已删除，请求返回 404。编辑页的模型列表来自平台 LLM 网关。

Worker 使用 `execution/state` 的 SQLite journal，记录 Run/Attempt、事件、投影和恢复命令回执，位置是 `automation/runs`，临时节点目录在 `automation/work`。控制面在 Run 进入 waiting 或终态时导出 journal 并保存在 Postgres 中，新 Sandbox 恢复前导入它；导入取得写入权并写入新的实例序号。未知副作用不自动重放；显式恢复必须携带固定命令身份、预期代次并遵循可恢复性校验。重复恢复命令复用原回执。

## 升级与内部归属

执行应用层为 `internal/execution/automation.Service`，HTTP 层为 `internal/transport/automation`；组合根先构造运行服务，再注入 HTTP，关闭时等待运行退出、提交结果并关闭 journal。共享合同为 `contracts/automation/v1`。

旧包、命令模式、HTTP 路由及环境变量不保留 alias。没有长期运行的 Worker 和数据卷，也没有旧数据目录的升级读取器。

完整能力归属与数据边界见 [Runner ADR](../../../context-kg/technical/adr/agent-runner-module-boundaries.md)，验证范围见 [验证记录](../../../context-kg/quality/agent-runner-refactor.md)。
