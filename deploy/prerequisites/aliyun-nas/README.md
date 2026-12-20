# ACK Sandbox NAS 前置部署

阿里云环境默认将个人开发环境的 PVC 放到 `fusion-nas`。每个 PVC 对应一个 NAS 子目录；现有应用继续使用 `50Gi`、`ReadWriteOnce`，持久化 `/workspace` 和 `/home/fusion`。普通 Task Sandbox 的临时卷仍是 `emptyDir`，不会因配置 StorageClass 自动变成持久卷。

## 1. 准备官方 CSI 与 NAS

在 ACK 集群的「组件管理 → 存储」确认 `csi-plugin`、`csi-provisioner` 已启用且正常。ACK 通常默认安装；缺失时通过 ACK 组件管理安装，版本按目标集群兼容性选择。不要再用应用 Chart 部署第二套驱动，也无需修改 Sandbox 镜像。托管版 `csi-provisioner` 的 Pod 在 `kube-system` 不可见，不能据此判定组件缺失。详见 [官方 CSI 管理说明](https://help.aliyun.com/zh/ack/ack-managed-and-ack-dedicated/user-guide/install-and-upgrade-the-csi-plug-in)。

准备与工作节点 VPC 连通的**通用型 NAS NFS 文件系统及挂载点**，配置 NAS 权限组及节点网络放行。由管理员确认基础目录、UID/GID `10001` 的创建/读写权限，以及目录配额功能需要的 CSI 云资源访问权限。本方案复用已有 NAS，不调用阿里云 API 创建文件系统，不要求在业务 Pod 注入 AccessKey。CNFS 是可选增强，不是本方案必需插件。

## 2. 安装集群级 StorageClass

前置 Chart 位于 [fusion-aliyun-nas](../../helm/fusion-aliyun-nas/Chart.yaml)，每集群安装一次。先在仓库外保存 `nas-values.yaml`：

```yaml
storageClassName: fusion-nas
server: YOUR_MOUNT_TARGET.nas.aliyuncs.com:/fusion
nfsVersion: "3" # 必须匹配 NAS 协议，也可设为 "4.0"
```

将示例 server 替换为实际 NAS 挂载点和基础目录，然后执行：

```sh
helm upgrade --install fusion-nas deploy/helm/fusion-aliyun-nas \
  --kube-context YOUR_ACK_CONTEXT --namespace kube-system \
  -f /absolute/path/nas-values.yaml

python3 deploy/prerequisites/aliyun-nas/check.py --context YOUR_ACK_CONTEXT
```

Chart 创建 `nasplugin.csi.alibabacloud.com` StorageClass，固定 `volumeAs: subpath`、`reclaimPolicy: Retain`、`allowVolumeExpansion: true`，NFS 参数沿用官方 NAS 动态卷方案。通用 NAS 的目录配额异步生效；容量声明不等于即时硬上限。详见 [官方 NAS 动态卷说明](https://help.aliyun.com/zh/nas/user-guide/mount-a-dynamically-provisioned-nas-volume-by-using-nfs)。

若已有符合要求的 NAS StorageClass，可跳过前置 Chart，在应用 values 设置 `sandbox.storageClass: 已有名称`，预检同时传 `--storage-class 已有名称`。StorageClass 是集群级资源，不应为每个应用 namespace 重复创建；不会把它设为集群默认类。

## 3. 安装应用并验收

按 [主 Chart 安装说明](../../helm/README.md) 使用 `environments/aliyun.yaml`。Sandbox 默认引用 `fusion-nas`，PostgreSQL、GreptimeDB、Collector、LightRAG、Cowork 和 Embedding 仍引用各自云盘设置。NAS Chart 与应用 release 分开维护。

预检只读检查 CSIDriver、节点 DaemonSet 就绪状态及 StorageClass 合同，不能证明 NFS 网络、权限、动态供应或 gVisor 挂载成功。目标 ACK 上必须继续验证：

1. 通过 Console 为测试用户创建个人开发环境，确认其 `dev-pvc-*` 为 `Bound`，PV 的 CSI driver 为 `nasplugin.csi.alibabacloud.com`，每个用户映射不同 NAS 子目录。
2. 在实际 `gvisor` 开发环境 Pod 内确认 UID/GID 为 `10001`，可在 `/workspace`、`/home/fusion` 写入和读取文件；检查 init 容器无权限错误。
3. 停止并重新启动同一用户的开发环境，确认 PVC UID 未变、两个目录中的文件仍存在。NFS RWO 是现有访问模式声明，不替代用户鉴权和目录权限隔离。

已有云盘 PVC 不会随 values 改动自动转成 NAS。需要停写、备份、复制及应用 PVC 身份绑定迁移；不能直接改 StorageClass 或删旧 PVC 来模拟迁移。普通升级保留旧 PVC，新增个人开发环境使用新的默认类。

## 保留与回收

`Retain` 保留被删除 PVC 对应的 PV 和 NAS 目录；永久删除用户开发环境也不会自动物理擦除 NAS 数据。管理员在确认备份及无使用者后按 PV 记录单独回收，禁止删除整个 NAS 基础目录。StorageClass 自身带 `helm.sh/resource-policy: keep`，卸载前置 release 后仍保留；重新安装时需处理保留资源的 Helm 所有权，不使用自动接管。

本目录提供部署配置与验证步骤，仓库离线测试不代表已在真实 ACK 安装或通过 NFS 读写验收。
