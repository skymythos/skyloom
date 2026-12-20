# DeepSeek Harness runtime

`deepseek` 使用官方 `@deepseek-ai/dsh@0.2.2-rc.5`，通过 `dsh --profile acp` 接入现有 ACP 会话管理。聊天、项目 Thread、角色会话、Workflow 与 Automation 共用平台模型网关，不读取个人 DSH 登录或设置。

运行时镜像的独立 Harness 阶段按锁安装；同阶段应用 `libraries/agentruntime/npm/patches/patch-dsh-acp.cjs`，为已提交的 ACP 更新补充 Fusion 模型调用用量和 MCP 工具身份。补丁校验包版本和源码指纹，升级时必须重新验证。

- 开发环境可用 `FUSION_DEEPSEEK_COMMAND` 指定预安装的 `dsh`；Workflow 命令使用 `--deepseek-command`。命令参数由执行器补上 `--profile acp`。
- 每个会话或节点使用独立 `.dsh` 目录。`cordis.patch.yml` 只保存冻结的网关、模型、容量和凭据变量名；秘密仅在子进程环境中注入。
- 支持 `openai-chat-completions`、`openai-responses`、`anthropic-messages`。精确型号的思考档位和协议兼容设置复用 Pi 的模型能力映射，不猜测未知型号能力。
- 会话重启使用 ACP `session/resume`，保留原生历史；平台事件日志负责历史展示，不重放模型消息。
- 原生工具固定使用 `read-only` 与 `ask` 策略，提权请求由 Fusion 当前审批模式处理。没有规划模式；个人本机 CLI 登录模式暂未接入。
- 现有默认 runtime 选择保持不变。选用 DeepSeek Harness 后，模型仍由平台网关配置决定。

## 本地验证

使用 Node.js 24.9 或更高版本，固定安装到临时目录，并应用与镜像相同的补丁：

```bash
npm install --prefix /tmp/fusion-dsh-runtime --save-exact @deepseek-ai/dsh@0.2.2-rc.5
FUSION_DEEPSEEK_ACP_ROOT=/tmp/fusion-dsh-runtime/node_modules/@deepseek-ai/dsh-acp \
  node libraries/agentruntime/npm/patches/patch-dsh-acp.cjs
node --test libraries/agentruntime/npm/patches/patch-dsh-acp.test.cjs
FUSION_TEST_DSH_COMMAND=/tmp/fusion-dsh-runtime/node_modules/.bin/dsh \
  go test -race -p 2 ./components/agent-runner/internal/agentsession \
  ./components/agent-runner/internal/driver/acp -run 'TestNativeDeepSeek|TestDeepSeekEnvironment' -count=1
```

这些测试启动真实官方 DSH，使用本地模拟网关验证三种模型协议、审批允许与拒绝后的文件行为、取消、聊天及 Workflow 恢复、Automation 用量与目录回收；不使用外部账号或真实模型 API。镜像验收另运行 `deploy/images/smoke-runtime-image.sh <image>`。
