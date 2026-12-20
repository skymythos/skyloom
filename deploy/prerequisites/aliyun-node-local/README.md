# ACK Server 节点本地卷

本方案复用 ACK ECS 节点已经挂载的磁盘，不为每个 Server PVC 新建云盘。Sandbox 保持 `fusion-nas`，其他 namespace 的存储保持现状。基础阿里云预设仍支持云盘；需要节省独立云盘费用的测试安装点显式叠加 [aliyun-node-local.yaml](../../helm/environments/aliyun-node-local.yaml)。

## 前置资源

独立 [fusion-node-local Chart](../../helm/fusion-node-local/Chart.yaml) 创建 `kubernetes.io/no-provisioner` StorageClass、静态 Local PV 和预绑定 PVC，不安装驱动或后台控制器。StorageClass 使用 `WaitForFirstConsumer`，PV 用 `nodeAffinity` 绑定节点，PV/PVC 均采用保留策略。PVC 明确指定 PV，所以可以提前绑定；节点约束仍参与 Pod 调度。

将 [values.example.yaml](values.example.yaml) 复制到仓库外的安装点配置，填写真实 `kubernetes.io/hostname` 标签、目录和容量。只为实际启用的组件准备卷；Ministack 在基础阿里云预设中默认关闭。

安装前在对应节点准备 `rootPath/directory` 空目录。本方案的默认专用根目录为 `/var/lib/fusion/server-data`；Local PV 不会自动创建目录。迁移时保留原目录和文件的 UID、GID、mode、符号链接以及内容。各组件使用独立目录，同一节点的目录不能重复。

```sh
helm upgrade --install fusion-server-storage deploy/helm/fusion-node-local \
  --kube-context YOUR_ACK_CONTEXT --namespace fusion \
  -f /absolute/path/node-local-values.yaml
```

Local PV 声明的容量不是目录硬配额。安装点负责磁盘空间、inode 和 I/O 监控，并为日志、镜像和 kubelet 预留空间。节点失联时，对应 PVC 的消费者等待该节点恢复；换节点需要恢复数据并重新配置卷，K8s 不会自动复制目录。参见 [Local 卷说明](https://kubernetes.io/docs/concepts/storage/volumes/#local)。

## 已有环境迁移

1. 固定当前 release 的完整 values、manifest、Secret 和资源身份，保存于限制权限的目录。记录旧 PVC UID/PV、CSI 卷 ID、节点、业务表计数及非目标资源。真实凭据不得写入示例或日志。
2. 停止入口、控制面、LightRAG、Collector、Ministack、Embedding，以及共享数据库的 MCP/Sandbox Gateway，等待旧 Pod 退出。不能只根据是否挂载 PVC 判断数据库写入者。
3. 导出 PostgreSQL，并在数据库正常停止后为原云盘创建保留型 CSI 快照。确认快照就绪、来源和保留时间。参见 [ACK 云盘快照](https://help.aliyun.com/zh/ack/ack-managed-and-ack-dedicated/user-guide/use-volume-snapshots-created-from-disks)。
4. 在原节点用临时 Pod 同时挂载只读旧 PVC 与新 Local PVC，复制数据；比较逐文件内容哈希、文件类型、UID/GID/mode 和符号链接。复制容器须能保留属主及 `setgid` 位；显式移除默认 capabilities 时，需保留 `CHOWN`、`FOWNER`、`DAC_OVERRIDE` 和 `FSETID`。校验失败时停止切换，保留原卷。
5. 配置各组件 `existingClaim`，叠加 `aliyun-node-local.yaml`。PostgreSQL/GreptimeDB 的 StatefulSet `volumeClaimTemplates` 不可原地删除；在副本为 0、原 PVC 已确认保留后，精确重建这两个 StatefulSet。迁移不更新运行镜像或夹带新版初始化配置。
6. 先验证新数据库，再恢复其余服务；核对业务数据、文件、实际挂载、健康接口、原公网入口、Sandbox PVC 身份和其他 namespace。所有新卷消费者开始恢复前，记录新的数据权威；此后故障应停写修复新端，不能直接 Helm rollback 到已停止更新的旧卷。
7. 在独立临时卷上实际恢复数据库快照并对账，固定快照 UID、Content、来源云盘及临时 PVC/PV 身份；测试资源按 UID 清理。验收通过后，对精确列出的旧 PVC 使用 UID 删除前置条件。旧 PV 为 `Delete` 时由 CSI 回收云盘，等待 PVC/PV 消失，不手工剥离 finalizer；为 `Retain` 时需另行处理云盘。Kubernetes 回收结果与云 API、账单确认分别记录。`keep`、`Retain` 与快照不会自动完成回收；持续保留的旧云盘仍会计费。备份到期和后续备份由安装点管理。

## 离线检查

```sh
python3 deploy/helm/test-existing-claims.py
python3 deploy/helm/test-node-local.py
python3 deploy/helm/test-aliyun-cost-profile.py
```

离线渲染不证明目录权限、真实数据恢复或云盘回收已经完成。
