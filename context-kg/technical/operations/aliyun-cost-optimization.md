---
type: Operations Runbook
title: ACK 测试环境存储与公网带宽优化
description: 复用节点容量承载 Server PVC，保留 Sandbox NAS，并以独立包月 EIP 和私网 CLB 提供固定带宽公网入口。
tags: [aliyun, ack, storage, pvc, eip, bandwidth, cost]
status: draft
updated: 2026-11-13
sources:
  - id: node-local-chart
    resource: ../../../deploy/helm/fusion-node-local/Chart.yaml
    title: 静态节点本地卷前置 Chart
  - id: local-server-profile
    resource: ../../../deploy/helm/environments/aliyun-node-local.yaml
    title: Server 已有 PVC 覆盖配置
---

# ACK 测试环境存储与公网带宽优化

适用于接受节点本地存储恢复边界的测试安装点。Server 的独立云盘迁移为节点专用目录，应用继续引用 PVC；Sandbox 保持现有 NAS。共享 NAS 的其他使用者、ECS 规格和非目标 namespace 保持现状。

执行 [Server 本地卷流程](../../../deploy/prerequisites/aliyun-node-local/README.md)，验证旧卷身份、全部写入者停止、备份、复制内容与权限、数据库对账及新卷运行，再回收原云盘。节点本地卷的容量声明不提供硬配额，也不提供跨节点自动数据恢复；安装点维护监控与节点外备份。

公网采用 [固定带宽包月流程](../../../deploy/prerequisites/aliyun-fixed-bandwidth/README.md)：独立包月 EIP 绑定私网 CLB，通过新 Service 并行验证后切换域名。EIP 的计费和续费在阿里云侧完成，CLB 实例/LCU 单独计费。

离线 Helm 回归覆盖静态卷隔离、身份绑定、已有卷引用和新旧 Service 名称兼容；目标云环境的数据迁移、备份恢复、公网切换和成本下降分别需要运行证据。本页不把前置 Chart 安装、PVC Bound 或配置渲染视为这些阶段已经完成。

## 2026-11-13 执行记录

`aliyun-tky-skymythos-tst` 的 `fusion` release 已在 revision 9 部署：8 个 Server 组件改用节点 Local PVC，保留原镜像和配置。新数据库的 658 张业务表计数与停写备份一致，8 个挂载与节点匹配，原域名的 `/healthz`、`/readyz` 和首页均返回 200。4 个 Sandbox NAS PVC 及 `daily` 的工作负载、Service、PVC 身份和配置保持原状。

8 个源云盘快照已核对来源并就绪，保留期设置为 30 天。其中 PostgreSQL 快照已在独立临时云盘实际恢复，658 张表计数与备份一致；其余 7 个快照尚未逐一恢复。临时恢复盘及 8 个旧 PVC/PV 已按 UID 删除并完成 CSI 回收流程，原独立云盘容量合计 160Gi。云 API 和账单尚未核实，不能据此报告已确认的净节省；保留快照仍产生费用，后续新增数据的节点外备份由安装点持续维护。

公网入口保留原 Service 和 CLB；5 Mbps、购买 1 个月的固定带宽 EIP 与私网 CLB 尚未创建，等待本机阿里云账号认证。此项完成前，本页保持 `draft`。

迁移期间还发现网络策略代理将 LightRAG 的复用 Pod IP 间歇识别为 `daily` 中已完成的任务并丢包。仅重建未就绪的 LightRAG Pod 后，新 IP 的初始化与就绪检查通过；未修改 `daily` 或全局网络策略。该实例已恢复，代理内部原因与全局修复尚未验证。
