# OrbStack 统一 Gateway 入口

Fusion Console、Connector 下载与 WSS 注册统一使用 `https://fusion.localhost`，经共享 Envoy Gateway（示例 `<gateway-namespace>/<gateway-name>`，清单默认占位 `tidemind/tidemind-gateway`）转发到 `fusion/fusion-control-plane:8080`。不运行额外 Compose 代理，不修改 hosts，不关闭 TLS 校验。原 HTTP listener 和其他产品路由保留。

## 维护者配置

前置条件：OrbStack 的 Envoy Gateway 已运行；当前用户已信任用于 `fusion.localhost` 的有效服务证书，证书 SAN 包含该名称。证书和私钥属于安装环境，不能放入源码或 `.handoff/`。

将证书部署到与 Gateway 相同的命名空间；这里的路径替换为实际安装环境文件：

```sh
kubectl --context orbstack -n tidemind create secret tls fusion-localhost-tls \
  --cert /private/path/tls.crt --key /private/path/tls.key \
  --dry-run=client -o yaml | \
  kubectl --context orbstack apply --server-side --field-manager=fusion-local-gateway -f -
python3 deploy/tools/configure-local-orbstack-gateway.py --context orbstack
kubectl --context orbstack apply -f deploy/prerequisites/local-orbstack-gateway.yaml
```

`configure-local-orbstack-gateway.py` 只更新现有 Gateway 的 `fusion-https` listener，并以 UID 和完整 spec 前置条件拒绝覆盖并发变更；重复执行无操作。不直接 apply `local-orbstack-https-gateway.yaml` 片段：旧安装的 client-side apply 所有权迁移可能删除清单未包含的 HTTP listener。脚本不负责证书生成、系统信任或任何常驻进程。

HTTPS listener 仅接收 `fusion.localhost`，从 `tidemind/fusion-localhost-tls` 终止 TLS；缺失或无效证书应报告 listener 不可用。已有 `fusion-console` 路由同时绑定 HTTP 与 HTTPS。`/api/v1/machines/connect` 使用精确匹配并关闭普通请求总时限，连接失效仍由 Relay 心跳与租约管理；其他路径保留原超时。无需手工配置 WebSocket upgrade。

## 本机证书与验证

本次 Mac 安装使用一张自签服务证书：SAN=`fusion.localhost`、`CA:FALSE`、用途为 TLS serverAuth，有效期至 2027-09-16。私钥位于安装环境的私有目录和 Kubernetes Secret；当前用户的 login keychain 只导入公钥证书，并已通过系统窗口授权 SSL 信任。

如果重新安装同类证书，使用 SSL 策略信任该证书即可：

```sh
security add-trusted-cert -r trustRoot -p ssl \
  -k "$HOME/Library/Keychains/login.keychain-db" /private/path/tls.crt
```

该示例仅适用于自签证书。不添加 `-s fusion.localhost`：Chromium 当前会忽略带 `kSecTrustSettingsPolicyString` 的信任记录；域名匹配由证书 SAN 和 TLS 客户端校验承担。这里没有安装可为任意域名签发证书的开发 CA。证书轮换需要同时更新 Secret 和用户信任，过期不能靠跳过校验处理。

验证时查看 Gateway 每个 listener 的 `Accepted`、`Programmed`、`ResolvedRefs`，以及 HTTPRoute 两个 parent 的 `Accepted` 与 `ResolvedRefs`，其 observedGeneration 必须等于当前 generation：

```sh
kubectl --context orbstack -n tidemind get gateway tidemind-gateway -o yaml
kubectl --context orbstack -n tidemind get httproute fusion-console -o yaml
CURL_SSL_BACKEND=SecureTransport curl --noproxy '*' https://fusion.localhost/healthz
```

macOS 的 Go Connector 默认读取系统信任，无需 `--ca-file`。Python/OpenSSL 等使用独立证书库的维护工具需指定证书信任文件；这不等于关闭校验。Linux 或另一台物理机器需要可达域名与该机器信任的部署证书，不能把这台 Mac 的 `fusion.localhost` 当作跨机器地址。

部署后使用页面下载的真实程序验证注册、心跳、任务和撤销，再移除旧 `fusion-connector` 容器。已有真实机器配置需重新 `configure --server https://fusion.localhost`；不同 installation URL 下的旧登记不能假装自动迁移。

参考：[Gateway API TLS](https://gateway-api.sigs.k8s.io/guides/user-guides/tls/)、[OrbStack Kubernetes](https://docs.orbstack.dev/kubernetes/)、[Chromium macOS 信任策略](https://chromium.googlesource.com/chromium/src/+/main/net/cert/internal/trust_store_mac.cc)。
