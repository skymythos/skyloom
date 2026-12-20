---
type: Operational Runbook
title: Fusion 当前服务部署 SOP（OrbStack）
description: 记录 OrbStack 的 GHCR 私有镜像与凭据分离、搬仓升级、清理回滚和分层验收。
tags: [operations, deployment, orbstack, kubernetes, helm, ghcr, credentials, rollback, runbook]
status: stable
links: [architecture-overview, kubernetes-helm-environments, current-slice-quality-strategy]
updated: 2026-10-26
sources:
  - resource: ../../../deploy/helm/local.md
    title: 本地 Kubernetes 部署指南
  - resource: ../../../deploy/helm/README.md
    title: Helm 部署说明
  - resource: ../../../deploy/helm/deploy-local.sh
    title: OrbStack 本地 Helm 入口
  - resource: ../../../deploy/helm/fusion-harness/templates/core.yaml
    title: 固定服务与 Runner ServiceAccount 的镜像拉取配置
  - resource: ../../../components/control-plane/internal/sandbox/control/settings/service.go
    title: Runtime Catalog 初始化与持久化保存
  - resource: ../../../components/control-plane/internal/sandbox/development/service.go
    title: 开发机运行时计划、停止与受控升级
  - resource: ../../../components/control-plane/internal/bootstrap/application/builtin_sandbox_template_version.go
    title: 内置模板的镜像身份版本
  - resource: ../../../components/control-plane/internal/bootstrap/application/sandbox_resolver_test.go
    title: 同 digest 搬仓与旧模板保留回归
  - resource: https://docs.github.com/en/packages/working-with-a-github-packages-registry/working-with-the-container-registry
    title: GitHub Container Registry 权限与认证
---

# Fusion 当前服务部署 SOP（OrbStack）

> 2026-09-14 起，应用安装统一使用 Helm。本页替代旧的 `deploy/kubernetes/deploy-local.sh` 长流程；旧清单、腾讯云脚本、Compose 协调和外置 Docker PostgreSQL 不是受支持的安装入口。它们仅可作为已有遗留资源的历史诊断证据，不能与 Helm 在同一 namespace 混用。

## 安装入口与适用范围

首次安装、配置文件准备、组织初始化、一键升级和只读预检统一见[本地 Kubernetes 部署指南](../../../deploy/helm/local.md)，不在本 SOP 重复维护命令。云端和外部数据库配置见 [Helm 配置参考](../../../deploy/helm/README.md)。

本页用于 OrbStack 安装点的巡检、故障处理和数据恢复。2026-11-04 起，当前本地测试目标已切换为 `minikube-ubuntu`，新入口见 [Minikube 服务部署 SOP](local-minikube-service-deployment-sop.md)；不要将下文 OrbStack 命令用于新集群。执行变更前核对 context、namespace、release 和原 values；保留 PostgreSQL、记忆/EverOS、GreptimeDB、Ministack、Collector 及业务数据卷，避免影响非目标服务。

## GHCR 私有镜像与凭据分离

本地已采用 `ghcr.io/skymythos-ai` 托管 Fusion 镜像，Package 可见性为 **Private**。部署引用固定为 `repository@sha256:<完整摘要>`；发布后核对实际 digest，不用可变标签代替版本身份。第三方镜像保持其安装点配置，不因迁移 Fusion 镜像自动替换。

| 用途 | 凭据与存放位置 | 使用入口 |
| --- | --- | --- |
| OrbStack 拉取 | 专用 PAT classic，仅 `read:packages`；Secret `fusion/fusion-ghcr-pull` | Chart `images.pullSecrets`，以及动态 Sandbox 的 `fusion-runner` ServiceAccount |
| 本机普通拉取 | 同一只读身份，保存在 macOS Keychain | 默认 Docker GHCR 登录；默认 `crane` 拉取 |
| 发布镜像 | 独立的 `write:packages` 身份，保存在另一 Keychain 条目 | 本机推送 profile `$HOME/.config/fusion/ghcr-push` |

只读 token 所属账号还须有目标 Package 的读取权限；组织要求 SSO 时须完成授权。新建或轮换 token 时，只勾选 `read:packages`，核对 GitHub 返回的实际 scope，不能把默认 Docker 登录中的写凭据直接装入拉取 Secret。有效期按创建时设置维护，不能从 API 未返回到期字段推断为永不过期。

### 安装或轮换拉取凭据

1. 在 GitHub 本人完成 PAT classic 的创建或更新；通过隐藏输入导入，不把 token 放入聊天、命令参数、日志或 Git。
2. 默认 Docker GHCR 登录使用只读 token。为 Kubernetes 单独准备仅含 `ghcr.io` 认证材料的 `kubernetes.io/dockerconfigjson` Secret；宿主的 `credsStore`/`credHelpers` 配置不能代替节点所需的认证材料，也不能把其他仓库的凭据一起复制进去。
3. Secret 与 Pod 位于同一 namespace，安装点 values 配置如下；同名 Secret 已存在时先核对 UID、resourceVersion 和内容身份，受控更新，不删除重建。

   ```yaml
   images:
     pullSecrets:
       - name: fusion-ghcr-pull
   ```

4. 先用临时只读 Secret 和临时 Pod/Job，以 `imagePullPolicy: Always` 拉取实际私有镜像；通过后替换正式 Secret，再用正式 Secret 验证。仅看到缓存镜像运行或 Helm dry-run 通过，不足以证明凭据可用。清理测试资源和临时明文文件。
5. 轮换同名 Secret 不需要为此重启服务或重新发布 Helm；核对工作负载 UID/spec、ServiceAccount 引用、PVC 及健康检查保持。回滚配置时也保留当前只读 Secret，不从旧备份恢复写权限拉取凭据。

只检查引用，不输出 Secret 内容：

```sh
kubectl --context orbstack -n fusion get serviceaccount fusion-runner -o jsonpath='{.imagePullSecrets}'
kubectl --context orbstack -n fusion get deployment fusion-control-plane -o jsonpath='{.spec.template.spec.imagePullSecrets}'
```

Chart 的固定 Pod 与 `fusion-runner` 已支持该配置。Flow 定时生产者会自建 ServiceAccount，当前实现没有传播上述拉取 Secret；启用私有生产者镜像前须补齐并实测该路径，不能假定所有动态工作负载都继承 Runner 账户。

### 使用独立配置推送

本机已配置的推送入口如下；先将变量替换为实际镜像标签和归档路径，三条发布命令按产物类型选择一种：

```sh
PUBLISH_IMAGE='ghcr.io/skymythos-ai/fusion-control-plane:release-tag'
IMAGE_ARCHIVE='/absolute/path/image.tar'
fusion-ghcr-push "$PUBLISH_IMAGE"

# 等价的显式 profile；只在发布步骤使用。
docker --config "$HOME/.config/fusion/ghcr-push" --context orbstack push "$PUBLISH_IMAGE"
DOCKER_CONFIG="$HOME/.config/fusion/ghcr-push" crane push "$IMAGE_ARCHIVE" "$PUBLISH_IMAGE"
```

`fusion-ghcr-push` 和 `docker-credential-fusion-ghcr-push` 是本机 `$HOME/.local/bin` 中的配置工具，不由仓库安装。新机器须先初始化推送身份与 helper，不能只复制 profile 就认为凭据已恢复。当前 profile 不内嵌 token，使用独立 Keychain 项；`contexts` 软链接复用 `$HOME/.docker/contexts`。仅写 `currentContext: orbstack` 而缺少上下文元数据时，Docker 无法连接 daemon。

推送前可先只读检查本机工具及上下文：

```sh
command -v fusion-ghcr-push docker-credential-fusion-ghcr-push
docker --config "$HOME/.config/fusion/ghcr-push" --context orbstack version
```

构建和普通拉取继续使用默认只读配置；不要为了推送重新用写 token 覆盖默认 `docker login ghcr.io`。推送完成后取得并核对远端 digest，再更新安装点的 `images.yaml`。

## 运行状态与分层验收

默认目标为 `orbstack` / `fusion`；自定义安装点须同步替换以下 context、namespace 和 release：

```sh
helm --kube-context orbstack -n fusion status fusion
kubectl --context orbstack -n fusion get deploy,pod,svc,pvc,job,networkpolicy
kubectl --context orbstack -n fusion get events --sort-by=.lastTimestamp
```

| 层次 | 检查内容 | 不能由此推定 |
| --- | --- | --- |
| 安装与存储 | release deployed、Pod Ready、PVC Bound、初始化 Job 成功，镜像/参数符合目标版本 | 模型或业务可用 |
| HTTP 入口 | 实际安装 URL 的 `/healthz`、`/readyz`；浏览器来源与 publicURL 一致 | 登录、文件或模型链路成功 |
| Sandbox 与网络 | 正式运行时、卷挂载、Gateway 正反网络路径；使用[前置验收入口](../../../deploy/prerequisites/agent-sandbox/README.md) | 仅 CRD/RuntimeClass/NetworkPolicy 对象存在即隔离生效 |
| 认证业务 | 登录态真实模型调用、开发机文件持久化、Knowledge 索引与召回、遥测写入/查询 | 全部业务或生产容量已验收 |

执行 [Embedding 专项验收](embedding-runtime-delivery.md)、[Agent Bot 真实 Gateway smoke](agent-bot-smoke.md)或 `deploy/tests/smoke-real.sh` 时，应分别满足它们的凭据、运行镜像和业务前提；报告实际执行的范围，不能以基础健康代替业务 E2E。

## 分层排障

| 现象 | 先核对 | 后续入口 |
| --- | --- | --- |
| 本地部署入口预检失败 | context/权限、工具、Agent Sandbox CRD、values 文件及末尾覆盖顺序 | [本地指南](../../../deploy/helm/local.md) |
| Pod Pending / ImagePullBackOff | events、资源 requests、StorageClass/PVC、节点架构及镜像拉取凭据 | `kubectl describe pod` 与对应组件配置 |
| 基础健康成功、模型请求失败 | 平台默认模型和平台凭据；未配置默认模型时慢压缩跳过，基础检索仍可用 | [Agent Memory 运行手册](agent-memory-runtime.md) |
| Knowledge 失败 | LightRAG、组织 Runtime、Embedding 和双方凭据是否一致 | [组件配置参考](../../../deploy/helm/components/README.md) |
| 页面可开但预览/Cookie/长连接失败 | 实际访问来源、publicURL、端口转发或 Gateway 状态 | [OrbStack Gateway](../../../deploy/prerequisites/local-orbstack-gateway.md) |
| Ministack 重启后 bucket 不可用 | 原 PVC 和账户数据是否保持、当前镜像是否含恢复补丁 | 下节空桶恢复 |

错误日志、values 和 Helm 渲染结果可能含私密信息，检查证据须保留在受限位置；不要把真实 Secret 或完整私密渲染结果放进共享日志和 Git。

## 升级、回退与遗留集群

### 镜像搬仓与既有 Runtime

搬仓先将当前部署、回滚所需历史版本、已停止开发机和 Runtime Catalog 引用的镜像逐 digest 复制到 GHCR，保留多架构索引、子 manifest 与所需 layer。核对目标 Package 为 Private、匿名拉取被拒绝、授权后可读取原 digest，再切换配置；验证结束前保留旧仓库。

Helm 中的默认镜像只用于 Runtime Catalog 首次初始化。修改 `images.runtime` 不会自动改写既有 Catalog、开发机冻结记录或 Sandbox PodTemplate；须通过平台 Runtime Catalog 管理入口按 revision/CAS 保存，再按开发机运行时计划执行升级。运行中的开发机先取得停止、重启授权；原本停止的保持停止，不批量启动，也不自动重发业务任务。

先在控制面生成升级计划；将 owner 替换为实际开发机所属用户。一次性命令也会装配、校验 Provider Catalog，模板基线冲突可能在计划阶段出现：

```sh
DEVELOPMENT_OWNER_ID='owner-uuid'
kubectl --context orbstack -n fusion exec deploy/fusion-control-plane -c control-plane -- \
  /app/fusion-control-plane devenv upgrade --user "$DEVELOPMENT_OWNER_ID" --stage plan
```

后续按已确认目标使用 `stop`、`apply`、`start` 阶段；核对镜像、目标 revision、PVC UID 和停止状态。Mem0 的数据与业务回执统一使用现有 PostgreSQL，不启动第二套文件 writer。

同 digest 也不能直接改写历史模板的镜像地址：模板基线包含完整 Reference 和平台。`82cbeaa9` 修复及其后续版本为不同镜像身份生成独立模板版本，启动与运行时解析使用同一规则；旧模板内容保留。旧控制面仅以 digest 前缀命名，换仓后可能报 `already belongs to a different immutable baseline`，不得通过删除或修改旧 TemplateRelease 绕过。

### 保留回滚版本与清理仓库

- 保留集合至少覆盖当前工作负载、保留的 Helm 历史、旧 ReplicaSet、Runtime Catalog、已停止开发机及其冻结配置；不以“当前没有 Pod”判断镜像无用。构建工具链另按内容标签保留。
- 删除索引前递归确认子 manifest/layer 闭包。按 digest 部署的无标签 manifest 仍可能在使用，不能直接运行全仓 `--delete-untagged`。
- 对本机 Distribution Registry，停止写入或进入只读维护窗口，备份元数据与保留清单，先精确删除无引用的 manifest/tag，再 dry-run 核对 GC 集合后回收。元数据备份不包含已删除 layer，不能当作完整镜像备份。
- 清理后重新检查保留 digest、layer 可读性、服务健康、PVC 与非目标资源。只清理目标 Registry，不连带执行全局 Docker/containerd prune。

回滚前核对控制面代码、Runtime Catalog 和镜像地址的兼容性。旧 Helm revision 可能仍引用本地仓库，旧控制面也可能不支持同 digest 的 GHCR Reference；不能在当前 Catalog 上直接 `helm rollback` 并假定可用。先停止或排空受影响工作、备份当前配置，通过领域管理入口按 CAS 恢复匹配的 Catalog，再用对应 Chart、私密 values、GHCR 镜像覆盖与只读 `pullSecrets` 预演并发布。旧本地仓库在兼容回退仍依赖时保留，历史模板不改写。

2026-10-26 已验证私有包匿名拒绝、只读 scope、Kubernetes 实际拉取和只读上传初始化被 `403 DENIED` 拒绝；凭据切换未改变服务 Pod/spec。该结果不代替真实模型业务 E2E 或实际回滚验收。

### Ministack 异常重启后的空桶恢复

官方 Ministack 1.4.3 在异常退出后会跳过持久卷账户目录中的空桶，导致依赖服务启动时一直等待。使用 [Ministack 恢复补丁镜像](../../../deploy/images/ministack/README.md)：固定上游 digest，在构建期做三处精确转换，仅恢复账户目录的空桶，保留旧布局空迁移残留过滤和原对象格式。构建并执行两轮 SIGKILL 回归后，推送到安装点仓库，将新不可变 digest 填入原私密 values 的 `ministack.image`；沿用同一 PVC、凭据和其他镜像。

回归入口为 `python3 deploy/images/test-ministack-persistence.py --image <镜像> --log-dir <证据目录>`。实际部署后还须确认 MinStack 进程 SIGKILL、Pod 重建及 Control Plane/LightRAG 冷启动均能恢复，期间不重跑 bucket 初始化 Job来掩盖问题；校验原桶、原对象和原 PVC 保持。补丁不承诺上游仅在 shutdown 保存的任意 policy/ACL 内存状态也具有崩溃持久性。

保留 PG、GreptimeDB、Ministack 和 Collector PVC；`helm uninstall` 不等于删除业务数据。升级前备份私密 values/Secret 与持久卷，特别是平台加密密钥。密码轮换、数据库主版本升级、StorageClass 变化和内置/外部 PG 切换均需独立维护计划，Chart 不复制数据或执行数据库跨版本升级。

已有 `deploy/kubernetes` 资源不可使用 `--take-ownership` 接管。先停止写入、备份、在独立 namespace 验证 Helm、迁移数据和资源所有权，再切换入口，细节遵守 [Fusion 命名与旧环境切换](/technical/adr/fusion-naming-and-upgrade.md)。旧 Docker PostgreSQL 仅可由 `deploy/tools/reset-local-business-data.sh` 在明确的遗留维护窗口处理；它不适用于 Helm 管理的数据库。
