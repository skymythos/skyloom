---
type: Architecture Decision
title: AgentExecutionManifest YAML 合同与完整示例
description: 定义 Task 的不可变 AgentExecutionManifest 及其执行配置边界。
tags:
- architecture
- agent
- flow
- stage
- runtime
- yaml
status: draft
links:
- sandbox-local-dag-runtime
- agent-generated-flow-lifecycle
- system-skill-source-and-sandbox-injection
updated: 2026-09-27
evidence_count: 15
---

# AgentExecutionManifest YAML 合同与完整示例

> 2026-08-23 更新：Web Terminal 的实现已从 ttyd/tmux 迁移为 Runner 内置 PTY Broker。Manifest 继续只冻结 Sandbox 内部监听边界，不携带浏览器租约、外部 URL 或凭据；PTY 进程、重连缓冲和 `fusion.terminal.v1` 属于 Runner/Web Access 实现合同。

`AgentExecutionManifest` 是 Control Plane 在 Preflight 后为单个 Task 生成的唯一执行配置。它冻结 Task、Repository、Requirement Sources、Flow Policy 和全部 Stage 的最终配置；Agent Runner 只负责验证、物化和执行，不能再从第二份配置补算领域决策。

合同边界：平台固定 `full` Observability；Repository 只声明 `cloneUrl + baseBranch`；`requirement.sources[]` 可同时包含 S3 Markdown、Git Issue、Lark Doc 和 Slack Message；模型在 Stage 内精确指定，Runtime 由 Control Plane 根据主模型计算；Skill 只声明名称和版本；MCP 只声明连接与认证信息；Manifest 只暴露 Task Workspace、Repository Clone Base、Stage Workspace 和版本化 Workspace Layout；Attempt/Retry/Rework/Gate Repair 上限属于 Flow，Flow 不配置并发；产品只开放 Agent Runtime Hooks，Unit Gate 是用户填写的 Shell 命令。code-server 与 Web Terminal 是 Task Sandbox 的固有服务，与 Sandbox 同生命周期且默认对所有 Stage 可接入；Manifest 只下发 Sandbox 内部监听端口，认证、授权、代理和外部地址由 Sandbox Gateway 管理。

## 2026-09-27 WorkNode 默认不限执行时长

用户确认：WorkNode 单次 attempt 默认不设总执行超时，允许用户按节点显式设置。长时间代码实现、测试和验证不能被平台隐式的 30/45 分钟硬截止打断。

- `attemptBudget` 或其中的 `timeout` 省略，以及 `timeout: ""`，均表示不限单次执行时长；Runner 使用零 `time.Duration`，不启动预算计时器。
- 用户可在 Flow 内联 WorkNode 或 WorkNode 定义的 YAML/API 中设置 `attemptBudget.timeout: PT30M`、`PT2H` 等正 ISO-8601 时长。非空非法值及 `PT0S` 被拒绝；取消超时应删除该字段，而非填写零或负数。
- 显式时长覆盖单次 attempt 的准备、模型调用、工具和验证；结构化人工提问等待暂停计时，新 attempt 重新获得预算。未配置时长也必须响应父任务取消。
- Control Plane 不再补 `PT45M`；从 Flow 提取 WorkNode 不再补 `PT30M`，也不把审批等待时长当作执行时长。提问、审批、Hook、模型请求及工具自身超时保留各自合同。
- 本次不增加自动进展检测、不改变重试续接、不承诺 `maxTurns/maxTokens/maxCost` 已有强制执行能力。

默认写法：省略 `attemptBudget.timeout`。用户需要两小时硬上限时，在对应 WorkNode 中填写：

```yaml
attemptBudget:
  timeout: PT2H
```

已有 Release 和已冻结 Manifest 中的显式时长保持原语义，不改历史摘要或运行任务。旧 Runner 的 Manifest 校验要求超时必填，部署此变更必须同步升级 Runner 镜像；现有失败任务不会因源代码更新自动恢复或取消其原 `PT45M`。

实现入口：[可选时长解析](../../../contracts/execution/manifest/v1alpha1/codec.go)、[Manifest 编译](../../../components/control-plane/internal/bot/task/orchestration/runner_v1.go)、[Runner 转换](../../../components/agent-runner/internal/contract/start.go)、[执行计时器](../../../components/agent-runner/internal/execution/dag/active_budget.go)。下方完整示例中的显式时长仅演示用户配置，不是平台默认值。

## 完整 YAML Demo

```yaml
apiVersion: execution.fusion.io/v1alpha1
kind: AgentExecutionManifest

metadata:
  id: aem-task-01J5EXAMPLE0001
  revision: 1
  taskId: task-01J5EXAMPLE0001
  workspaceId: workspace-example
  organizationId: organization-example
  generatedAt: "2026-08-15T10:30:00Z"

spec:
  platform:
    observability:
      # 平台固定 full，Flow 和 Stage 均不能覆盖。
      mode: full

    # 不配置 contextPolicy。
    # knowledge-query 与 codegraph-navigator 等 System Skills 由 Preflight
    # 精确冻结，并由 Agent Runner 从已校验 Bundle 安装。

  task:
    title: 实现订单退款能力

    # Task 在 Sandbox 内的绝对工作根目录。
    workspace: /workspace/tasks/task-01J5EXAMPLE0001

    sandbox:
      # code-server 与 Web Terminal 是每个 Task Sandbox 的固有服务。
      # 二者随 Sandbox 一起创建和销毁，不支持按 Stage 开关。
      services:
        codeServer:
          # 这里只声明 Sandbox 内部监听端口。
          # 不配置 Access Token、Gateway 路由、外部端口或外部 URL。
          listenAddress: 0.0.0.0
          port: 13337

          # code-server 打开整个 Task Workspace。
          workspace: /workspace/tasks/task-01J5EXAMPLE0001

        terminal:
          listenAddress: 0.0.0.0
          port: 17681
          transport: websocket

          # 未携带 Stage/Attempt 上下文时使用 Task Workspace。
          workingDirectory: /workspace/tasks/task-01J5EXAMPLE0001

    repository:
      repositoryId: repository-fusion
      provider: github
      owner: example
      name: fusion
      cloneUrl: https://github.com/example/fusion.git
      webUrl: https://github.com/example/fusion

      # 实际 Commit 由 Runner checkout 后作为运行证据记录。
      baseBranch: main
      deliveryBranch: fusion/task-01J5EXAMPLE0001

      # Repository 的绝对 Clone Base。
      cloneBasePath: /workspace/tasks/task-01J5EXAMPLE0001/repository

      authentication:
        type: bearer
        tokenFromSystemEnv: FUSION_GIT_TOKEN

    requirement:
      title: 订单退款能力

      # Runner 对每个 Source 物化一次并生成统一需求索引。
      sources:
        - id: product-requirement
          kind: markdown
          title: 退款能力 PRD
          required: true
          uri: s3://fusion-task-inputs/task-01J5EXAMPLE0001/requirements/refund-prd.md
          mediaType: text/markdown

          authentication:
            type: aws-sigv4
            regionFromSystemEnv: AWS_REGION
            accessKeyIdFromSystemEnv: AWS_ACCESS_KEY_ID
            secretAccessKeyFromSystemEnv: AWS_SECRET_ACCESS_KEY
            sessionTokenFromSystemEnv: AWS_SESSION_TOKEN

        - id: implementation-issue
          kind: git-issue
          title: 退款能力实现 Issue
          required: true

          connector:
            name: github-issue
            version: 1.2.0
            address: https://api.github.com
            authentication:
              type: bearer
              tokenFromSystemEnv: FUSION_GITHUB_TOKEN
            headers:
              Accept:
                value: application/vnd.github+json
              X-GitHub-Api-Version:
                value: "2022-11-28"
              X-Fusion-Task-Id:
                valueFromManifest: metadata.taskId

          locator:
            repository: example/fusion
            issueNumber: 128
            url: https://github.com/example/fusion/issues/128

        - id: refund-technical-design
          kind: lark-doc
          title: 退款能力技术方案
          required: true

          connector:
            name: lark-document
            version: 1.1.0
            address: https://open.feishu.cn
            authentication:
              type: bearer
              tokenFromSystemEnv: FUSION_LARK_ACCESS_TOKEN
            headers:
              X-Fusion-Task-Id:
                valueFromManifest: metadata.taskId

          locator:
            documentToken: DoxcnExampleToken
            url: https://example.feishu.cn/docx/DoxcnExampleToken

        - id: refund-discussion
          kind: slack-message
          title: 退款能力讨论记录
          required: false

          connector:
            name: slack-message
            version: 1.0.0
            address: https://slack.com/api
            authentication:
              type: bearer
              tokenFromSystemEnv: FUSION_SLACK_ACCESS_TOKEN
            headers:
              Content-Type:
                value: application/x-www-form-urlencoded
              X-Fusion-Task-Id:
                valueFromManifest: metadata.taskId

          locator:
            workspaceId: T01234567
            channelId: C01234567
            messageTs: "1723608000.123456"
            threadTs: "1723608000.123456"
            url: https://example.slack.com/archives/C01234567/p1723608000123456

    inputs:
      refundMode:
        type: string
        value: full
      targetModule:
        type: string
        value: services/order

  flow:
    source:
      kind: FlowRelease
      name: software-delivery-flow
      version: 2.3.0

    policy:
      taskBudget:
        maxWallTime: PT4H
        maxTokens: 1000000
        maxCost:
          amount: "50.00"
          currency: USD

      recovery:
        maxAttemptsPerStage: 4
        maxRetriesPerAttempt: 2
        maxReworksPerTarget: 2
        maxTotalReworks: 5
        maxGateRepairsPerAttempt: 2

      failure:
        blockDependentStages: true
        continueIndependentBranches: true

      # Flow 不配置 concurrency、parallelism 或 failFast。

    stages:
      - id: implement-refund
        displayName: 实现退款能力

        source:
          stageTemplate:
            name: coding-stage
            version: 3.1.0

        dependsOn: []
        workspace: /workspace/tasks/task-01J5EXAMPLE0001/stages/implement-refund
        workspaceLayout: fusion.stage-workspace/v1

        inputs:
          repository:
            from: task.repository
          requirement:
            from: task.requirement
          refundMode:
            from: task.inputs.refundMode
          targetModule:
            from: task.inputs.targetModule

        outputs:
          - name: implementationSummary
            type: document
            mediaType: text/markdown
            required: true
          - name: changedFiles
            type: file-set
            mediaType: application/vnd.fusion.file-set+json
            required: true
          - name: testReport
            type: test-report
            mediaType: application/vnd.fusion.test-report+json
            required: true

        agent:
          model:
            provider: anthropic
            name: claude-sonnet-4
            gateway:
              address: https://llm-gateway.example.com/anthropic
              apiKeyFromSystemEnv: FUSION_LLM_API_KEY
            reasoning:
              effort: high

          # Runtime 由 Control Plane 根据主模型计算后渲染。
          runtime:
            name: claude-code
            version: 1.0.33
            profile:
              name: autonomous-coding
              version: 2.0.0
            adapter:
              name: claude-code-adapter
              version: 1.0.0
            resolution:
              resolvedBy: control-plane
              mapping: default-agent-runtime-mapping
              mappingRevision: "12"
              modelKey: anthropic/claude-sonnet-4
            settings:
              sessionMode: persistent-per-attempt
              subagentsEnabled: true

          # 产品只开放 Agent Runtime Hooks。
          hooks:
            - name: enterprise-command-governance
              version: 1.3.0
              failurePolicy: fail-attempt
            - name: workspace-notification
              version: 1.1.0
              failurePolicy: warn

        prompt: |
          你负责实现当前 Stage 声明的软件变更。

          首先阅读 Agent Runner 提供的全部需求来源，然后检查仓库当前状态。
          需要查询项目知识时，使用系统提供的 knowledge-query Skill。

          只修改实现当前需求所必需的代码。
          完成后执行 Unit Gate，并生成所有必需 Artifact。

        # Stage 只声明 Skill 名称和精确版本。
        skills:
          - name: codegraph-navigator
            version: 1.4.0
          - name: tdd
            version: 2.1.0

        mcpServers:
          - name: issue-tracker
            transport: streamable-http
            address: https://mcp.example.com/issues
            authentication:
              type: bearer
              tokenFromSystemEnv: FUSION_ISSUE_MCP_TOKEN
            headers:
              X-Fusion-Workspace-Id:
                value: workspace-example
              X-Fusion-Task-Id:
                valueFromManifest: metadata.taskId
              X-Client-Version:
                value: fusion-agent-runner/1

          - name: source-analysis
            transport: streamable-http
            address: http://127.0.0.1:7313/mcp
            authentication:
              type: none
            headers: {}

        subagents:
          - name: test-analyzer
            description: 分析现有测试结构和缺失场景
            model:
              inheritFrom: stage.agent.model
            runtime:
              inheritFrom: stage.agent.runtime
            prompt: |
              检查退款需求涉及的测试范围。
              输出缺失测试场景和推荐测试文件。
            skills:
              - name: tdd
                version: 2.1.0
            mcpServers:
              - issue-tracker

          - name: dependency-reviewer
            description: 检查模块依赖和变更影响
            model:
              inheritFrom: stage.agent.model
            runtime:
              inheritFrom: stage.agent.runtime
            prompt: |
              检查本次变更的依赖方向、公开接口和跨模块影响。
              输出结构化风险列表。
            skills:
              - name: codegraph-navigator
                version: 1.4.0
            mcpServers:
              - source-analysis

        attemptBudget:
          timeout: PT45M
          maxTurns: 40
          maxTokens: 180000
          maxCost:
            amount: "12.00"
            currency: USD

        interaction:
          questions:
            enabled: true
            timeout: PT24H
            onTimeout: fail-task
          approval:
            enabled: true
            timeout: PT2H
            onTimeout: fail-stage

        # 用户填写普通 Shell 命令。
        unitGate:
          shell: bash
          command: |
            mvn test

        environment:
          - name: BUILD_MODE
            value: verification
          - name: MAVEN_REPOSITORY_TOKEN
            valueFromSystemEnv: FUSION_MAVEN_REPOSITORY_TOKEN

        # Stage 只引用逻辑 Cache Profile。
        caches:
          - name: maven-workspace-cache
            version: 1.1.0
          - name: repository-task-cache
            version: 1.0.0

      - id: review-refund
        displayName: 审查退款实现

        source:
          stageTemplate:
            name: code-review-stage
            version: 2.4.0

        dependsOn:
          - implement-refund
        workspace: /workspace/tasks/task-01J5EXAMPLE0001/stages/review-refund
        workspaceLayout: fusion.stage-workspace/v1

        inputs:
          repository:
            from: task.repository
          requirement:
            from: task.requirement
          implementationSummary:
            from: stages.implement-refund.outputs.implementationSummary
          changedFiles:
            from: stages.implement-refund.outputs.changedFiles
          testReport:
            from: stages.implement-refund.outputs.testReport

        outputs:
          - name: reviewReport
            type: review-report
            mediaType: text/markdown
            required: true

        agent:
          model:
            provider: openai
            name: gpt-5-codex
            gateway:
              address: https://llm-gateway.example.com/openai
              apiKeyFromSystemEnv: FUSION_LLM_API_KEY
            reasoning:
              effort: high

          runtime:
            name: codex-cli
            version: 1.12.0
            profile:
              name: autonomous-review
              version: 1.3.0
            adapter:
              name: codex-cli-adapter
              version: 1.0.0
            resolution:
              resolvedBy: control-plane
              mapping: default-agent-runtime-mapping
              mappingRevision: "12"
              modelKey: openai/gpt-5-codex
            settings:
              sessionMode: persistent-per-attempt
              subagentsEnabled: true

          hooks:
            - name: enterprise-command-governance
              version: 1.3.0
              failurePolicy: fail-attempt

        prompt: |
          审查上游 Stage 的实现结果。

          对照全部需求来源检查需求覆盖、代码正确性、测试有效性和模块依赖。
          需要查询项目知识时，使用系统提供的 knowledge-query Skill。

          发现语义缺陷时，输出可以定向返回实现 Stage 的明确问题。

        skills:
          - name: code-review
            version: 2.0.0
          - name: codegraph-navigator
            version: 1.4.0

        mcpServers:
          - name: source-analysis
            transport: streamable-http
            address: http://127.0.0.1:7313/mcp
            authentication:
              type: none
            headers: {}

        subagents:
          - name: test-reviewer
            description: 独立检查测试是否覆盖验收要求
            model:
              inheritFrom: stage.agent.model
            runtime:
              inheritFrom: stage.agent.runtime
            prompt: |
              对照全部需求来源逐条检查测试覆盖。
              重点检查错误路径、无效断言和只验证 Mock 的测试。
            skills:
              - name: code-review
                version: 2.0.0
            mcpServers:
              - source-analysis

        attemptBudget:
          timeout: PT30M
          maxTurns: 25
          maxTokens: 100000
          maxCost:
            amount: "8.00"
            currency: USD

        interaction:
          questions:
            enabled: true
            timeout: PT24H
            onTimeout: fail-task
          approval:
            enabled: false

        unitGate:
          shell: bash
          command: |
            mvn test

        environment:
          - name: REVIEW_MODE
            value: strict

        caches:
          - name: maven-workspace-cache
            version: 1.1.0

    outputs:
      implementationSummary:
        from: stages.implement-refund.outputs.implementationSummary
      changedFiles:
        from: stages.implement-refund.outputs.changedFiles
      testReport:
        from: stages.implement-refund.outputs.testReport
      reviewReport:
        from: stages.review-refund.outputs.reviewReport
```

## Sandbox Developer Services

code-server 与 Web Terminal 是 Task Sandbox 的常驻服务，不属于 Flow 或 Stage 的可选能力。Runner 在 Sandbox 启动时拉起二者，在 Sandbox 销毁时停止二者；Stage 不声明 `developerAccess`、`enabled`、`openPath`、Access Token 或独立生命周期。

Manifest 中的 `task.sandbox.services` 只冻结 Runner 启动子进程所需的内部监听地址、端口和默认 Task Workspace。所有用户访问必须经过 Sandbox Gateway；Gateway 负责身份认证、Task 权限、Generation fencing、HTTP/WebSocket 代理和外部路由，因此外部 URL、Ingress、NodePort、随机映射端口和 Gateway 凭据都不进入 Manifest。

从 Task 页面进入时默认打开 Task Workspace；从 Stage 或 Attempt 页面进入时，Gateway 携带对应上下文，Runner 根据 `stageId + attemptId` 解析实际目录。Attempt 内部路径仍由 `fusion.stage-workspace/v1` 管理，不新增 Manifest 路径模板。Stage 中的 `interaction.questions` 与 `interaction.approval` 只描述会阻塞执行状态机的提问和审批，不控制 code-server 或 Terminal 是否可访问。

## Stage Workspace Layout

`workspaceLayout: fusion.stage-workspace/v1` 固化目录语义和所有权，不把 Runner 的每个物理路径暴露为 Manifest 字段：

```text
stages/code/
├── profile.json
├── skills/
├── mcp.json
├── current -> attempts/attempt-002
└── attempts/
    ├── attempt-001/
    │   ├── repo/
    │   ├── inputs/
    │   ├── outputs/
    │   │   └── HANDOFF.md
    │   ├── logs/
    │   └── control/
    │       ├── attempt.json
    │       ├── session.json
    │       ├── failure.json
    │       ├── gate-results.json
    │       └── artifacts.json
    └── attempt-002/
        ├── repo/
        ├── inputs/
        ├── outputs/
        ├── logs/
        └── control/
```

`profile.json`、`skills/` 和 `mcp.json` 是由 Manifest 派生的只读运行材料，不是第二套配置权威。`inputs/` 由 Runner 物化且只读，`repo/` 和 `outputs/` 允许 Agent 写入，`logs/` 由 Runtime/Runner 追加，`control/` 由 Runner 独占写入。

## 2026-08-15 实现状态

当前代码已经交付 Manifest 主链，而不再只是 YAML Demo：

- `contracts/execution/manifest/v1alpha1` 是强类型合同，提供确定性 YAML、SHA-256、未知字段拒绝、绝对 Workspace、需求来源、Flow/Stage DAG、Runtime/Hook/Skill/MCP/Subagent/预算/交互/环境/缓存的失败关闭校验；`observability.mode` 只能为 `full`。
- Runner V1 `FrozenExecutionSpec` 只携带 `manifest_schema + manifest_yaml + manifest_sha256 + frozen_at + spec_digest`；原来的 Repository、Flow、Model、Knowledge、Opaque Lock 和 Runtime 并行消息已经从启动 Proto 删除。
- Control Plane Manifest Compiler 从冻结的 Task、Flow Release/Generated Snapshot、Stage Release、模型解析和 Capability Lock 生成唯一 YAML。Flow Registry 已能冻结 recovery/failure policy；Stage Registry 已能冻结 Agent Runtime、Runtime Hook、Subagent、Attempt Budget、Interaction、Environment 与 Cache。Skill/MCP 继续经过既有 Release/Lock 解析后写入 YAML 的最终连接形态。
- Agent Runner 在任何 Sandbox 副作用之前重验 Schema、两个摘要、`generatedAt` 和 DAG；随后把原始 YAML 写入 Task Workspace，把每个 Stage 的 `profile.json`、`mcp.json`、System Skill 和精确 Skill Bundle 链接物化到 Stage Workspace。Attempt、Worktree、日志和控制文件仍由 `fusion.stage-workspace/v1` 内部实现管理。
- Process 与 Git Worktree Provider 都消费 Manifest 的 Task/Stage 绝对路径；Task 的 `repository/` 是预拉取仓库的受控视图，Attempt 仓库位于对应 Stage Workspace 内。
- code-server 与 ttyd/tmux Web Terminal 由 Runner 在首次接受 Manifest 时按 YAML 的监听地址、端口和 Task Workspace 启动，并随 Runner/Sandbox 进程结束；浏览器流量仍只经 Sandbox Gateway，Manifest 不包含 Access Token、外部 URL 或路由凭据。

## 尚未完成的运行能力

- Requirement Connector 目前只完成 Manifest 编译和严格合同，Runner 尚未把 S3 Markdown、Git Issue、Lark Doc、Slack Message 拉取并生成统一的本地需求索引；Console 的内联 Markdown 也尚未迁移为 Task 输入 S3 上传。因此这部分不能宣称已完成端到端物化。
- 第一方执行 Driver 仍只有 OpenCode。Claude Code、Codex CLI、Qwen Code、Gemini CLI 和 OpenCode 的 Runtime Adapter 尚未按每个 Stage 动态选择；平台无关 Runtime Hook 已被冻结和写入 `profile.json`，但尚未翻译为各 CLI 原生 Hook/Plugin 配置并实际执行。
- Flow recovery/rework 上限已经进入唯一 Manifest，但现有 Supervisor 的 Restart/Resume 状态机尚未按这些计数统一拒绝超限操作；Stage Budget 当前只执行 timeout，`maxTurns/maxTokens/maxCost` 尚未接 Runtime 与 LLM Gateway 强制门禁。
- MCP 最终连接配置已经进入 Manifest 和 Stage `mcp.json`；当前 OpenCode Runtime 仍复用既有 Capability Lock 生成的 MCP 配置，后续要删除该兼容路径并由 Runtime Adapter 只消费 Stage 物化结果。

## 证据

- `contracts/proto/fusion/runner/v1/runner.proto`
- `contracts/execution/manifest/v1alpha1/model.go`
- `contracts/execution/manifest/v1alpha1/codec.go`
- `components/control-plane/internal/bot/task/orchestration/runner_v1.go`
- `components/control-plane/internal/asset/worknode/registry.go`
- `components/control-plane/internal/asset/flow/registry.go`
- `components/agent-runner/internal/contract/start.go`
- `components/agent-runner/internal/execution/supervisor/manifest_materializer.go`
- `components/agent-runner/internal/workdir/git_worktree.go`
- `components/agent-runner/internal/developer/manager.go`
- `components/agent-runner/internal/terminal/runtime.go`
- `Dockerfile`

## 相关页面

- [Sandbox 内 DAG 与 Stage 运行时](/technical/adr/sandbox-local-dag-runtime.md)
- [Agent 动态编排与 Flow 市场固化生命周期](/technical/adr/agent-generated-flow-lifecycle.md)
- [System Skill 代码权威与 Sandbox 默认注入](/technical/adr/system-skill-source-and-sandbox-injection.md)
