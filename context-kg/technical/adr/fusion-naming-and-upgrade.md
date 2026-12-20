---
type: Architecture Decision
title: Fusion 全仓命名与旧环境切换边界
description: 统一仓库、产品、协议和运行标识，并明确旧安装的数据迁移与首次镜像构建要求。
tags: [architecture, naming, deployment, migration]
status: stable
updated: 2026-09-18
---

# Fusion 全仓命名与旧环境切换边界

用户确认整体更名时产品显示名称使用 **Fusion-Harness**（Console 当前显示名称由下方 2026-09-18 决策更新为 **SkyMythos**），机器标识使用 `fusion`，环境变量使用 `FUSION_*`。仓库与所有 Go module 的唯一前缀为 `github.com/SkyMythos-ai/fusion-harness`，组件后缀保留现有目录结构。根前端包名为 `fusion`，Console 私有包为 `@fusion/web`。

## 一次性切换范围

- Go import、require、replace、Proto go_package 与生成代码同步更名；Proto 源码和生成目录使用 `fusion/`。
- 协议 namespace、gRPC 完整方法名、WebSocket 子协议、令牌 audience、签名上下文、HTTP header 和遥测标识使用新名称。旧客户端、旧 Runner、旧 Gateway 和旧 LightRAG overlay 不与新版本混跑。
- Kubernetes namespace、资源名、label/annotation、服务 DNS、本地域名、数据库名、角色名、对象存储 bucket、CLI 名、用户目录、浏览器存储键与内部工具目录同步更名。
- `tidemind` 共享 namespace、Gateway 和 Ministack 是外部基础设施身份，不属于本仓库的 `dalqen` 更名范围。独立外部仓库 `TideMind/dalqen-contrib` 的来源引用不伪造新地址。
- `tasks/todo.md` 的既有历史记录与 `_meta/log.md` 保留实际执行时的名称、路径和镜像证据；新记录使用 Fusion。剩余旧名称只用于上述来源及明确的迁移检测。

## 首次部署要求

1. 安排停写窗口并停止旧版本控制面、执行器和外部回调。备份业务数据库、Memory 数据库、Personal Development Environment PVC、Ministack bucket 和现有 Secret，记录旧 revision 与可恢复镜像。迁移尚未验收前保留原数据和恢复方案。
2. 通过经过审查的数据迁移恢复到新的 `fusion` / `fusion_memory` 数据库及相应角色；按实际存储清单迁移 PVC 内容和 bucket。Kubernetes namespace 不能原地改名，PVC 也不能通过修改 namespace 直接跨域绑定；必须事先验证备份恢复、卷迁移和所有权映射。
3. 检查数据库中的运行时配置、镜像定位、服务 URL、冻结执行快照、Agent 记忆路径以及已存储的旧名称。LightRAG 的 `lightrag.dalqen_document_versions` 需随存量版本数据迁移到 `lightrag.fusion_document_versions`，不能只创建新空表。禁止对整个数据库做字符串替换；按字段和资源类型迁移，旧终态审计记录保留原貌。未完成的旧执行必须在停写前完成或明确终止，不能直接由新协议接管。
4. 将 `DALQEN_*` 配置迁到 `FUSION_*`，同步 Secret 引用、证书 SAN、Gateway 路由、Cookie 域、企业 IM 回调和模型/知识网关配置。现有凭据不得打印或写入迁移日志；本次不提供自动双读旧配置别名。
5. **首次完整构建 Fusion 基础镜像。** 旧镜像的 `/home/dalqen`、`/opt/dalqen`、`/usr/local/lib/dalqen` 和二进制路径不兼容。新基础镜像声明 `io.fusion.naming-version=1`；本地 overlay 路径在构建前验证此标记，拒绝旧基础镜像。
6. 从仓库内 LightRAG fork 构建并发布 `fusion-lightrag`，配合新的 header 与内部接口命名。不能把旧 digest 直接填入更名后的仓库地址；远端仓库存在性和发布权限必须由实际构建/推送证明。腾讯云部署不再携带旧镜像 digest 的猜测性新地址，要求显式输入已发布镜像。
7. 完成旧环境归档后再运行 Fusion 聚合部署。`check-legacy-deployment.sh` 只读检查旧 namespace 和本地 PostgreSQL 旧库；检测到旧资源或无法完成检查时停止，不自动清空、删除、改名或初始化替代数据。
8. 验证实际来源、独立镜像 digest、两健康入口、Sandbox、网络隔离、Web runtime，并执行真实登录、旧文件读写、Agent 记忆和知识检索业务验收。新命名下的单元测试通过不等于旧数据迁移完成。

## 验证约束

`check-fusion-naming.py` 校验所有 module 路径与当前源码命名，允许列表仅覆盖历史证据和迁移检查；`test-legacy-deployment-check.py` 使用命令替身覆盖旧 namespace、旧数据库、查询失败与新环境，不访问真实集群。标准门禁同时验证生成一致性、模块边界、Go 测试和前端构建。

本 ADR 定义命名和切换要求，不表示已执行存量环境迁移、发布新远端镜像或更新 OrbStack。

## 统一 Harness 二进制（2026-09-09）

用户确认 Sandbox 与 Agent Workflow 合并使用一个 `fusion-harness` 二进制。Agent Runner 模块只构建 `/app/fusion-harness`：`sandbox` 启动持久个人开发环境，`workflow` 启动 Task/WorkNode 执行器，`render` 生成 Mustache 资产配置文件。两个运行组合根位于 `internal/command/sandbox` 和 `internal/command/workflow`，避免复制源码或维护两个独立编译制品。

`development-environment`、`runner-controller` 子命令及旧可执行文件 argv[0] 保留解析兼容；所有当前镜像、部署脚本与运行规格显式使用新路径和子命令。SSH 克隆代理的 `git-proxy-connect` 私有自调用通过 `os.Executable()` 返回同一个 Harness 并分派到 Sandbox。兼容名称解析不意味着新镜像继续提供旧文件路径。

Workflow Runtime 与 Development Environment 仍是不同 OCI 镜像，具有各自的依赖、配置权威与生命周期；合并二进制不合并个人开发机和 Task 的身份、存储或权限。具体渲染输入与秘密处理见 [Marketplace Mustache 生成规范](marketplace-asset-ownership-promotion.md)。本次验证源码、真实二进制命令与相关组件测试，不代表已构建完整 OCI 镜像或完成部署。

运行环境配置现已接入 Task、个人 Sandbox 与 Agent Hub：控制面解析授权快照，统一 Harness 的两个运行模式消费私密配置，Agent Hub 由 A2A 客户端消费。精确选择、快照及各运行模式格式见 [Marketplace 运行配置消费](marketplace-asset-ownership-promotion.md#运行配置消费2026-09-09)。

## Console 品牌显示（2026-09-13）

现行视觉已由 [2026-09-23 公司 Logo](console-frontend-design-system.md#公司-logo2026-09-23) 覆盖：使用蓝色折角 S、`SkyMythos.ai` 固定字形和蓝底 favicon。下文工业图形与 2026-09-18 系统字体字标仅保留为历史记录。

用户指定显示名称为 `Fusion-Harness`。Console 导航、登录、页面标题、聊天状态、辅助文本和品牌资产统一使用该名称；机器标识 `fusion`、`FUSION_*`、Go module 和真实 GitHub 组织地址保持现有合同。已有存储值与 Skill 元数据键不通过品牌替换隐式迁移。

用户最终确认 N1 工业字标与线条标记：炭黑 `#202626`、米白 `#F5F1E7`、橙色 `#FF6B35`；图形使用折角开放线条与中央橙色连接段。保留已确认的左右轮廓，不为追求字母 H 的解释擅自改形。品牌定位是帮助企业形成 AI-Native 组织。视觉字标使用 `FUSION-HARNESS` 大写路径，辅助文本保留 `Fusion-Harness`。

导航、移动导航、登录与演示入口由共享 `BrandLogo` 消费明暗 SVG；主题根据 Console 的 `data-theme` 切换，不依赖操作系统偏好。小屏导航显示图形，完整字标保留在移动抽屉；favicon 使用炭黑底。正式字标不依赖系统字体，提供 SVG 与 PNG 资产。


## Console 显示命名更新（2026-09-18）

用户确认 Console 品牌为 `SkyMythos`，一级导航依次为 `FusionBot`、`Fusion Agents`、`Knowledge`、`Marketplace`。原 Cowork 入口及 Chat / Workflow 工作方式使用 FusionBot；原 Agent Orch 入口使用 Fusion Agents。共享品牌保留原图形，字标用 Tailwind 系统字体显示 SkyMythos，覆盖导航、移动抽屉、登录及共享品牌调用方；外壳与登录入口浏览器标题同步。此决定覆盖此前 Console 显示命名和字标文字约定。

本次仅调整显示名称；机器标识、协议、API、包名、存储键与 `/cowork/*` 等路由沿用现有合同，不触发旧环境或数据迁移。Knowledge 与 Marketplace 的名称和功能保持。


## Console 导航显示空格统一（2026-09-21）

用户确认一级导航依次为 `Fusion Bot`、`Fusion Agents`、`Knowledge`、`Marketplace`。Fusion Bot 的显示拼写覆盖 2026-09-18 的 FusionBot 约定，并同步用于侧栏、浏览器标题、可访问名称及环境面包屑；内部标识和路由沿用原合同。
