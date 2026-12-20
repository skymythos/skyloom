# Minikube 本地存储与 Gateway

当前安装点使用 `minikube-ubuntu`，应用 namespace/release 均为 `fusion`，域名为 `harness.dev.skymythos.ai`。应用安装与升级继续使用 [Helm 本地入口](../helm/local.md)；存量恢复和验收见 [Minikube 运维 SOP](../../context-kg/technical/operations/local-minikube-service-deployment-sop.md)。

## 标准 PVC 与存储前置

用户集群提供 StorageClass 和对应 CSI 驱动。Agent Sandbox Provider 负责 PVC 分配、身份检查、挂载和显式清理；Control Plane 负责所有权、保留周期和升级编排。Harness 不安装云厂商盘服务，也不把对象存储当作工作区文件系统。

当前本地方案在 Ubuntu 宿主机 `/home/skymythos/.local/share/fusion/nfs` 保存数据，独立 NFS 服务接入 `minikube` Docker 网络并固定为 `192.168.49.10:2049`，提供 NFSv4.1。NFS 使用 `sync`，导出只接受当前 Minikube 节点 `192.168.49.2`。增加节点前需显式调整客户端范围并验证；本次固定版本服务镜像的 `PERMITTED` 替换脚本不接受带 `/` 的 CIDR。服务容器的 bind mount 必须指向这个宿主目录，不能指向 Minikube 容器内部目录；保留其配置和备份。宿主机故障保护仍需异机备份。

宿主机服务使用以下启动配置；只在确认同名容器不存在且目录属于目标安装点后执行，不删除既有容器或目录来重跑：

```sh
docker run -d --name fusion-nfs --restart unless-stopped --privileged \
  --network minikube --ip 192.168.49.10 \
  -v /home/skymythos/.local/share/fusion/nfs:/nfsshare \
  -e SHARED_DIRECTORY=/nfsshare -e PERMITTED=192.168.49.2 -e SYNC=true \
  itsthenetwork/nfs-server-alpine@sha256:7fa99ae65c23c5af87dd4300e543a86b119ed15ba61422444207efc7abd0ba20
```

当前驱动为官方 NFS CSI Chart `4.13.6`，关闭 snapshotter，默认删除目录策略为 `retain`。

安装固定版本的官方 `csi-driver-nfs`，然后核对并应用 [StorageClass](local-minikube-storage.yaml)：

```sh
kubecm switch minikube-ubuntu
kubectl --context minikube-ubuntu get csidriver nfs.csi.k8s.io
kubectl --context minikube-ubuntu apply --server-side --dry-run=server -f deploy/prerequisites/local-minikube-storage.yaml
kubectl --context minikube-ubuntu apply -f deploy/prerequisites/local-minikube-storage.yaml
```

`fusion-nfs` 每个动态 PV 使用独立子目录，PV 回收和 CSI `onDelete` 均为 `Retain`；不声明尚未验证的扩容或快照能力。Minikube 自带 `standard` 使用节点 hostPath，不能替代本方案的集群外持久目录。`Retain` 不自动备份、不阻止显式删除，也不自动完成跨集群重新绑定。

当前 [Minikube preset](../helm/environments/minikube.yaml) 为有状态组件与 Sandbox 指定 `fusion-nfs`。持久卷挂载与原生编辑授权分别验收：没有受审查的来源证明时，不授予原生编辑权限，不能通过放宽证明适配一个新驱动。

## S3 对象存储

Minikube preset 关闭 Ministack。安装点须准备 S3 兼容服务、真实 bucket，以及 `capabilityS3.existingSecret` 和 `knowledge.s3.existingSecret`；Secret 字段格式见 [Helm 对象存储合同](../helm/README.md#5-对象存储和-knowledge)。Automation 文件产物默认复用 Knowledge（可通过 `automation.artifacts` 另行配置独立存储）。

对象存储自身的数据目录和元数据也必须持久化。当前安装点使用独立 SeaweedFS `4.52`，镜像固定为 `chrislusf/seaweedfs@sha256:57877e32bb90073b37dc109b438ba66e84fd5ed9ced5f5c04f56444ef243ce59`。宿主机 `/home/skymythos/.local/share/fusion/s3` 整体挂载到 `/data`，同时保留 filer 元数据与对象数据；鉴权配置在同级 `s3-config.json`，权限为 `0600`，只读挂入容器。S3 只映射到网桥地址 `192.168.49.1:8333`，不公开管理界面。

Capability Secret 的 endpoint 使用 `192.168.49.1:8333`、secure 使用 `0`；Knowledge Secret 的 endpoint 使用 `http://192.168.49.1:8333`、secure 使用 `false`。两个子系统沿用各自 bucket；服务配置中相同 access key 必须合并为一个身份，按需授予两个 bucket 的操作权限，避免重复身份令服务启动失败。

将原 Ministack 切换到另一服务时，通过 S3 API 迁移对象并核对对象键与校验值，不能把两种服务的数据目录直接互换。只有经归档清单和对象 API 核实确实没有对象时，才能按空桶恢复。

## Gateway 域名路由

前置为 Envoy Gateway `v1.9.3` 及其 CRD。应用 namespace 已创建后，先准备同 namespace 的 `kubernetes.io/tls` Secret `fusion-gateway-tls`，包含 `tls.crt` 和 `tls.key`；证书的 SAN 必须覆盖 `harness.dev.skymythos.ai`，并提供客户端可验证的完整证书链。

证书、私钥与开发 CA 材料仅保存在安装点私密目录 `~/.config/fusion/minikube-ubuntu/tls`，不放入仓库或 values。设置 `FUSION_TLS_CERT_FILE` 和 `FUSION_TLS_KEY_FILE` 指向该目录中的实际证书链与私钥文件，首次创建 Secret：

```sh
kubectl --context minikube-ubuntu -n fusion create secret tls fusion-gateway-tls \
  --cert="${FUSION_TLS_CERT_FILE:?设置证书链文件路径}" \
  --key="${FUSION_TLS_KEY_FILE:?设置私钥文件路径}"
```

已有 Secret 时先核对证书 SAN、有效期及安装点归属，再按续期流程更新；不要删除 Secret 来重跑初始化。私网开发 CA 签发的证书需要浏览器、CLI 和其他调用方显式信任该 CA 的公钥证书；正式访问应使用客户端认可的可信证书链。根 CA 私钥不分发给客户端，不能用 `curl -k`、`--insecure` 或关闭客户端 TLS 校验代替信任配置。

TLS Secret 就绪后核对并应用 Gateway 清单：

```sh
kubectl --context minikube-ubuntu apply --server-side --dry-run=server -f deploy/prerequisites/local-minikube-gateway.yaml
kubectl --context minikube-ubuntu apply -f deploy/prerequisites/local-minikube-gateway.yaml
kubectl --context minikube-ubuntu -n fusion get gateway,httproute
```

[Gateway 配置](local-minikube-gateway.yaml) 接收 Host `harness.dev.skymythos.ai`，在 HTTPS listener 通过 `fusion-gateway-tls` 终止 TLS，再转发到 `fusion-control-plane:8080`，由控制面代理同源 Sandbox 请求。同一 HTTPRoute 挂到 HTTP 和 HTTPS listener，保留机器连接与 Console 路径及其长连接超时。

Envoy Service 使用固定 NodePort，Ubuntu 宿主机的 TCP 转发须同时覆盖：

| 宿主机 Tailscale 入口 | Minikube 节点 NodePort | Envoy targetPort |
| --- | --- | --- |
| `100.75.77.0:80` | `192.168.49.2:30080` | `10080` |
| `100.75.77.0:443` | `192.168.49.2:30443` | `10443` |

转发必须持久化，不能依赖临时终端中的 `port-forward`。DNS A 记录指向 `100.75.77.0`，访问方需能连接该 Tailscale 网络。[Minikube preset](../helm/environments/minikube.yaml) 使用 `publicURL=https://harness.dev.skymythos.ai` 和 `gateway.insecureCookie=false`；安装点私密覆盖文件也须保持这两个值。HTTP listener 保留，产品访问统一使用 HTTPS。公开域名的 HTTP 入口不满足企业连接器回调的启动合同，不能放宽生产 URL 校验来启动控制面。

使用已受信证书时直接通过 HTTPS 检查；私网开发 CA 可为 curl 显式提供 CA 公钥证书路径，同时仍需为浏览器和其他客户端配置信任：

```sh
curl --fail --cacert "${FUSION_TLS_CA_FILE:?设置开发 CA 公钥证书路径}" https://harness.dev.skymythos.ai/healthz
curl --fail --cacert "$FUSION_TLS_CA_FILE" https://harness.dev.skymythos.ai/readyz
```

Gateway 与 HTTPRoute 条件的 `observedGeneration` 必须对应当前配置，HTTPS listener 的 `ResolvedRefs` 须证明证书引用有效。路由存在并不证明后端服务已启动；部署完成后实际检查 `/healthz`、`/readyz`、Console 和受影响业务。
