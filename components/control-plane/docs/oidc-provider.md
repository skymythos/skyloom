# Skymythos OIDC 身份提供方

Skymythos 可以作为标准 OIDC Provider。依赖方使用 Authorization Code + PKCE S256，通过 Skymythos 已有的密码或企业登录建立人员会话。上游飞书身份先映射到 Skymythos 本地账号，依赖方只信任 Skymythos 的 issuer 与签名，不需要实现飞书协议。

部署默认关闭。开启时提供以下配置：

```text
FUSION_OIDC_ENABLED=true
FUSION_PUBLIC_BASE_URL=https://skymythos.example
FUSION_OIDC_ISSUER=https://skymythos.example/oidc
FUSION_OIDC_CLIENTS_JSON=[{"client_id":"maas","client_secret":"<at-least-32-character-secret>","redirect_uris":["https://maas.example/api/v1/auth/oidc/callback"]}]
```

`FUSION_OIDC_CLIENTS_JSON` 必须从部署 Secret 注入。客户端静态注册，回调精确匹配，不支持通配 URI、动态注册或按邮箱合并账号。issuer 固定使用 `/oidc` 路径，生产要求 HTTPS。现有 `FUSION_ENCRYPTION_KEY_FILE` 的 32 字节平台密钥用于加密签名私钥并派生协议加密密钥，升级时保留该 Secret 和 PostgreSQL 数据；平台密钥丢失时启动失败，不创建替代 signer。

发现入口为 `<issuer>/.well-known/openid-configuration`。客户端根据发现文档读取授权、token、JWKS 和 userinfo 地址，不硬编码协议库内部路径。客户端认证为 `client_secret_basic`，允许的 scope 为 `openid profile email`；授权请求必须带 `state`、`nonce` 和 S256 challenge。刷新令牌、客户端凭据授权、JWT profile、token exchange 和集中登出均未启用。

声明中的 `sub` 始终是 Skymythos 本地 User ID。`platform_role` 为 `admin` 或 `member`，仅平台 Admin 映射为 `admin`，Operations 或 Workspace 管理员保持 `member`。`name` 与 `email` 按请求 scope 发送；不声明未经证明的 `email_verified`。`auth_time` 来自真实会话的首次认证时间。当前会话没有认证方式记录，因此省略 `amr`，不会把飞书登录虚构成密码认证。

授权事务、一次性授权码和访问 token 状态保存在 PostgreSQL。未登录时登录页仅携带不透明事务 ID；密码、普通企业登录和扫码登录完成后，通过浏览器整页请求 `/oidc/resume` 继续。事务与 HttpOnly、Secure、SameSite Lax 浏览器 Cookie 绑定，跨浏览器恢复被拒绝。授权事务有效期 10 分钟，授权码 90 秒，token 5 分钟；每次授权顺带限量清理过期记录。授权码以哈希存储，并发兑换只允许一次；校验失败后必须重新授权。

`prompt=none` 在无有效会话或认证时间不满足 `max_age` 时返回 `login_required`。`prompt=login` 和 `max_age=0` 要求建立新会话。未实现的 `consent`、`select_account` 等交互返回 `interaction_required`。签发 token 和读取 userinfo 时重新读取当前账号及平台角色；停用账号无法得到新 token 或 userinfo，已签发 ID token 的离线有效期最多为 5 分钟。一次性个人开发环境升级命令不提供 HTTP 服务，因此跳过 OIDC 配置与持久状态初始化；正常控制面启动负责迁移协议表。

本地隔离测试可显式设置 `FUSION_OIDC_ALLOW_INSECURE_HTTP=true`，仅允许 `localhost`、`127.0.0.1` 或 `::1` 的 HTTP issuer 与回调。浏览器绑定 Cookie 仍为 Secure；Chrome 的可信 loopback 开发支持应通过真实浏览器验收，其他客户端使用本地 HTTPS。生产不放宽 HTTP 或 Cookie 安全属性。

协议回归使用成熟 OP 实现和独立 coreos RP 校验，覆盖真实 TLS/HTTP、PostgreSQL、重启持久化、PKCE、nonce、issuer/audience/signature、单次兑换、当前账号状态与登录恢复。真实飞书租户授权和真实上游模型调用需要另外配置与验收，协议测试不代表这两项已经通过。
