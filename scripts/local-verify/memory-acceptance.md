# 本地记忆闭环验收

在启用原生 PostgreSQL `fusion_agent_memory` 的本地 kind Console 和真实 Sandbox 上执行。准备已登录 Console 的 Netscape cookie 文件，默认读取 `$FUSION_LOCAL_VERIFY_DIR/session.cookies`。使用默认本地验收账号时，可先用相同的端口和状态目录运行 `scripts/local-verify/api.sh login`。

项目对话需要已创建的个人开发环境。环境停止时，脚本会通过 Console API 启动它。
完整验收创建六个 Task。为本地节点留出工作流 Sandbox 的调度容量，已完成的 Sandbox 按平台保留时间回收。

为 Pi、Claude Code 和 Codex 配置测试网关和平台 API 凭据，分别使用 Chat Completions、Anthropic Messages 和 Responses。模型须出现在 Automation 模型目录，项目对话使用的模型也须出现在相应运行端的对话模型目录。Task 使用管理员给测试账号发放的个人模型凭据，可在「连接与授权」检查发放状态。员工经验和 Automation 的自动提炼还需启用平台模型网关中配置的默认提炼模型（零向量 Embedding 依赖）。Task 使用已启用的 Git connector 克隆测试仓库。

```bash
FUSION_LOCAL_VERIFY_PORT=19020 \
FUSION_LOCAL_VERIFY_DIR="$PWD/.fusion/local-verify" \
FUSION_CHROME="/Applications/Google Chrome.app/Contents/MacOS/Google Chrome" \
python3 scripts/local-verify/memory_acceptance.py \
  --pi-model pi-gateway::pi-test-model \
  --claude-model claude-gateway::claude-test-model \
  --codex-model codex-gateway::codex-test-model \
  --repository https://gitlab.com/gitlab-org/gitlab-test.git \
  --git-connector gitlab-com \
  --base-branch master
```

将示例模型和 Git 配置换成本地 Console 的实际配置。Linux 可以省略 `FUSION_CHROME`，脚本沿用本地浏览器工具的查找方式。可用 `--cookie-file` 指定会话文件，或用 `--workspace-id` 指定测试工作区。默认跑三种运行端和三条链路。可重复传 `--runtime pi|claude|codex` 和 `--suite project|employee|automation` 缩小范围。只跑 Automation 时省略 Git 参数。

- 项目记忆通过真实项目对话导入并纠正，在 Console 确认两次变更。新 Task 的输入省略验收值。脚本核对它冻结的记忆 ID、版本和来源对话，并从 Sandbox 产物读取纠正后的值。
- 员工经验从完成的 Task 自动提炼。脚本核对来源 Task、节点和执行代次，在 Console 审阅候选并加入专属复验码。下一次 Task 的输入省略复验码和操作方法。脚本核对冻结提示词中的审阅版本、产物中的复验码以及真实校验输出。只选员工链路时会单独创建来源 Task。
- Automation 在 Console 启用记忆。首轮 Run 自动提炼候选，经浏览器审阅后，新 Run 以不同台账输入使用审阅版本。脚本核对实际 shell 比较、输出和原始退出码。

每次执行会创建独立的测试项目、员工、Flow、Task 和 Run，按所选链路保存记录。执行证据和 1024、1440、1920 像素的 Console 截图写入状态目录下的 `memory-acceptance/<本次标识>/`。报告逐项更新。全部通过时退出码为 0，失败时保留已经生成的证据和测试对象，便于根据 Task 或 Run ID 排查。
