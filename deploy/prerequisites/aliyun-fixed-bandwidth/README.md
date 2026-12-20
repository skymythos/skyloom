# ACK 公网固定带宽包月

目标入口为：包年包月、按固定带宽计费的 EIP → 私网 CLB → Fusion HTTP Service。测试安装点先按 5 Mbps、购买 1 个月准备。EIP 承担公网带宽费，CLB 实例和 LCU 费用另计；账号优惠和最终价格以下单页为准。参见 [EIP 包年包月](https://help.aliyun.com/zh/eip/subscription)及 [CLB 计费](https://help.aliyun.com/zh/slb/classic-load-balancer/product-overview/billing-overview/)。

先通过本机阿里云 CLI 或控制台完成目标账号认证，创建与 ACK 同地域、同 VPC 的私网 CLB，并为其绑定同地域包月 EIP。云产品购买和计费方式由阿里云侧维护，Kubernetes Service 注解不能代替 EIP 的购买或计费转换。

在仓库外的安装点 values 中填写真实 CLB ID：

```yaml
service:
  name: fusion-http-fixed
  type: LoadBalancer
  annotations:
    helm.sh/resource-policy: keep
    service.beta.kubernetes.io/alibaba-cloud-loadbalancer-id: YOUR_PRIVATE_CLB_ID
    service.beta.kubernetes.io/alibaba-cloud-loadbalancer-address-type: intranet
    service.beta.kubernetes.io/alibaba-cloud-loadbalancer-force-override-listeners: "true"
```

此 CLB 专用于该 Service，监听交给 CCM 维护。启用监听覆盖前核对 CLB 无其他业务；不复用 ACK API Server 的 CLB，也不把 CCM 自动创建的 CLB ID 当作可任意复用的手工实例。

已有 Service 不能直接改绑另一台 CLB；通过新的 Service 名称并行验证新入口，保留原入口到验收结束。检查 80/443/8080 的监听与后端健康、Service Endpoint、Pod 请求日志，以及至少一个独立公网来源的访问，再切换 DNS。Cloud Controller、DNS 及 TLS 的真实验收不能由 Helm 渲染替代。参见 [ACK Service FAQ](https://help.aliyun.com/zh/ack/ack-managed-and-ack-dedicated/user-guide/service-faq)。

旧公网 Service 带 `keep` 时，改名升级会保留旧对象；确认无使用者后再精确删除原 Service并核对原 CLB 回收。独立包月 EIP 的续费、降配和回收单独管理。
