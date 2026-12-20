# Technical research

* [Astryx 前端工程与布局经验](astryx-frontend-engineering-layout.md) - 源码对照与无 Core 联调：布局、CLI/MCP 边界、TDesign 接入可行性，以及重复分标题和文案问题的改进建议。

* [DeepSeek Harness ACP 运行时接入](deepseek-harness-acp-integration.md) - 固定官方源码核对恢复、模型、权限和受管配置差异，提出可选执行后端及验证门槛；尚未实施。

* [TDesign main续作验收](tdesign-main-completion.md) - 记录各聊天入口完整回放、只读工具、本地部署与真实模型持久回放，以及逐业务验收缺口。

* [TDesign React 与 Agent Chat 迁移可行性](tdesign-react-feasibility.md) - 候选评估：基础组件覆盖、业务保留边界、Web Components 风险及分阶段验收，尚未接入。

* [云托管 Sandbox Provider 能力证据](cloud-managed-sandbox-provider-evidence.md) - 官方资料反查 AWS、Azure、阿里、腾讯与 Google 的部署/会话/存储/协议差异，明确完整 Provider 与工具 backend、未知能力和准入限制。

* [所有 Chat 入口统一 assistant-ui 的可行性评估](assistant-ui-chat-unification-feasibility.md) - 迁移前的收益、限制和预算；已采纳呈现层路线，当前实施边界由对应 ADR 承接。

* [Paperclip 与 Fusion 产品异同及借鉴优先级](paperclip-fusion-product-comparison-2026-09-29.md) - 基于固定源码对照责任、执行、待处理、交付、预算和学习，明确现有能力、设计与借鉴顺序。

* [Flow Template / WorkNode 动态 Workflow 与 ACP 可行性](workflow-engine-acp-feasibility.md) - 评估 Pi 脚本唯一源、Marketplace 资产发现与运行绑定、ACP 扩展，并比较 DeepSeek Harness。
* [Pi SDK 在 Control Plane 内嵌脚本创作 Agent](pi-sdk-control-plane-authoring.md) - 未采用候选的固定源码证据，核对生成、工具/资源/模型配置与会话控制，不作为 Pi 引入计划。

* [FusionBot 内置 Web IDE 与前端预览选型](fusionbot-web-ide-preview-selection.md) - 基于现有 code-server 集成比较成熟路线，明确项目绑定、预览代理和验收边界。

* [本地开发机注册与执行选择调研](local-machine-sandbox-registration.md) - 核验当前 Provider 与会话路由缺口，提出本机出站连接、本地云端选择和数据归属建议。

* [xAI Grok 多 Agent、群聊与人类协作边界调研](grok-multi-agent-collaboration-research.md) - 区分 Grok 并行推理、API 多 Agent、Grok Build、Grok Bot 与企业协作能力的产品边界。
* [Markdown 富文本编辑器选型](markdown-rich-text-editor-selection.md) - 比较可与 React、Tailwind CSS、shadcn/ui 搭配的现成编辑器，并给出 Knowledge 文档的推荐集成边界。

* [Pi 与 SoL-Pi 运行时接入调研](pi-sol-pi-runtime-integration.md) - 开发机和 Workflow 的 Pi 接入、默认效率配置及 ACP 验收边界。

* [动态 Workflow 一手研究](dynamic-workflow-primary-sources.md) - 比较 Claude Code 与两个 Pi 扩展的生成、粒度、反馈和恢复边界。

* [知识库五云控制台对照](knowledge-cloud-console-benchmark-2026-09-25.md) - 阿里云、腾讯云、AWS、GCP 与 Azure 的官方知识库、检索评估及图谱能力证据。

* [WeKnora 与 LightRAG 图界面源码核对](knowledge-graph-ui-weknora-lightrag-2026-09-25.md) - 区分 Wiki 链接图与实体关系图，核对搜索、邻域展开、画布操作和来源证据边界。

* [Agent/LLM 可观测交互对照](agent-llm-observability-ux-benchmark-2026-09-29.md) - Langfuse 等产品的一手资料与本轮交互取舍。
* [Token 与费用归一](llm-token-cost-normalization-2026-09-29.md) - 参考 Java 计价口径、互斥 Token 桶与复用工具包。
