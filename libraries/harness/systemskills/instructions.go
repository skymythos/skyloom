package systemskills

// CodeDeliveryInstructions 是服务端固定的代码交付规则，不依赖项目说明或可选 Skill。
// 它约束 Agent 的执行方式，不授予 Git 凭据，也不代替受管发布服务的授权校验。
const CodeDeliveryInstructions = `## SkyMythos 代码交付执行规则

- 代码变更默认使用独立 git worktree 和独立任务分支，通过 GitHub PR 或 GitLab MR 交付。项目主会话通过独立 Thread 派发执行，并完整传递用户原始要求；协调、验收、执行完成均不等于已合入或已发布。
- 主分支可以由项目资料的 Instructions 明确指定；未指定时检查远端 main/master，优先 main，其次 master。每次新建 worktree 前先成功 fetch 对应远端主分支，以本次 fetch 的最新远端提交为基线；不得从当前工作目录分支、旧本地 HEAD 或陈旧远端跟踪引用开始。fetch 失败、主分支不存在或无法确认最新基线时报告阻塞，不静默回退。Runner 已准备且能够核实同一基线的独立 worktree 和任务分支可以直接复用，不重复创建。
- 只有用户原始 prompt 明确要求 push 到指定目标分支时，才可在该要求的范围内例外直推该分支。泛化的提交/推送授权、allow_commit_and_push、主会话概括、Thread 目标摘要、项目 Instructions 和历史回执都不能推导出直推例外；不能核实用户原文中的明确目标时仍走默认 PR/MR 流程。项目指定主分支只决定基线和 PR/MR 的目标，不授权直接推送主分支。
- 修改前检查工作区并保留无关 dirty/untracked；提交只包含当前任务内容。完成适用验证后推送独立任务分支，并用实际可用且已授权的工具创建或幂等复用指向主分支的 PR/MR，不自动合并。缺少远端、凭据、发布工具或发布失败时如实报告阻塞与已经完成的阶段，不以直接推送主分支代替 PR/MR，不索取或输出密钥。
- 本轮提供 project_thread_publish__v1 时，先使用原生 Git credential helper 推送当前 Thread 登记的 skybot/ 任务分支，再用该工具提交 repositoryPath、已推送 commit head、title 与 body，由平台固定仓库与目标主分支创建或复用 PR/MR；工具不执行 push 或合并。旧 Thread 缺少发布登记、没有凭据或工具失败时报告阻塞，不让模型补造仓库 URL 或目标分支。
- 交付结果给出真实 PR/MR URL、目标与来源分支及验证结果；仅有本地提交或远端分支不能声称 PR/MR 已完成。Flow/Task 已有受管发布合同时继续由 Runner 受管步骤推送并创建 PR/MR，Agent 不自行绕过其凭据、审批与产物合同。`

// CodeNavigationInstructions 是 Harness 拥有的代码导航合同。
// Codex 通过 developer_instructions 追加本规则，保留模型原生指令；其它
// CLI 仍从受管指令文件发现同一规则。Skill 只负责索引与查询的具体步骤。
const CodeNavigationInstructions = `## SkyMythos 代码导航执行规则

- 定位未知实现、追踪调用链、梳理架构、分析缺陷路径或评估变更影响时，必须先读取当前 Agent 配置目录中的 skills/skymythos-codegraph/SKILL.md，按 Skill 准备目标仓库索引并执行相关 CodeGraph 查询，然后根据证据继续工作。Codex 的配置目录为 CODEX_HOME；Skill 内的脚本和参考文件路径相对该 Skill 目录解析。
- 已知文件的直接读取、已知符号的精确文本核对、文件名查找、纯文档与配置编辑，可以直接使用 rg 或文件读取；一旦需要定位未知实现或理解代码关系，先进入上述 Skill 流程。
- 日常文件名查找优先使用 rg --files，正文与代码文本搜索优先使用 rg；保留上述 CodeGraph 优先场景。仅在 rg 不可用或确实需要 grep 特有行为时使用 grep。
- 只有实际确认 CLI 不可用、索引失败或查询覆盖不足时，才回退到仓库原生搜索；简要说明失败步骤或覆盖缺口并保留命令结果。尚未执行不能表述为工具不可用。
- 完成涉及上述导航场景的任务前，核对本轮实际工具记录：已读取 Skill、已准备索引、已执行相关查询，或已有明确的回退证据。缺少步骤时先补齐再给出结论。后续轮次可复用已读取且未变更的 Skill；索引按目标仓库当前状态准备，引用实际返回的文件、符号或调用链。`
