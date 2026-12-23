# 内置 MaaS 真实集成验收

本目录中的 `integrated-stack.py` 为跨产品集成准备独立数据库、独立进程及随机本地端口。它与早期 `maas-real-pages` 页面环境分别保存状态，不删除或重用其数据库。

```bash
python3 -I components/console/web/fixtures/maas-real-pages/integrated-stack.py prepare
```

状态目录：`.fusion/local-verify/maas-integrated-pages/`。`integration.json`、`fusion-env.json`、`maas-env.json` 含本地测试 Secret，仅供本机运行，不发布。`prepare` 只输出地址，不打印 Secret。

```bash
python3 -I components/console/web/fixtures/maas-real-pages/integrated-stack.py up
python3 -I components/console/web/fixtures/maas-real-pages/integrated-stack.py refresh
python3 -I components/console/web/fixtures/maas-real-pages/integrated-stack.py status
python3 -I components/console/web/fixtures/maas-real-pages/integrated-stack.py stop
```

启动前须按两侧正式配置合同准备私有环境文件。`up` 构建原生 Console 和 Go 后台，Rust Gateway 使用本机源码构建的 `target/debug/tclaw-gateway`。可用 `AI_GATEWAY_SOURCE` 指定 ai-gateway 仓库目录；未指定时在共同父目录的 `opensource/ai-gateway` 下查找，不下载或复制业务源码进 Fusion 产品。

Fusion 运行在专属容器，访问本机 MaaS 时使用 `host.docker.internal`；浏览器和原生 MaaS 后台访问 Fusion 的公共本地 URL。OIDC issuer、浏览器登录地址、回调地址必须遵守精确合同，不能将容器内地址冒充对外 issuer。

停止仅操作本状态目录登记并通过 ownership 校验的容器和进程，保留数据库和签名密钥。不得在存量集群运行清库或首次初始化。

验收按真实产品路径进行：首次选择内置 MaaS、管理员统一登录进入原生供应商和模型页面、Skymythos 发现并启用模型、创建成员后自动配置个人凭据、普通成员统一登录、重复同步不换 Key，以及停用和故障恢复。只以本次新浏览器报告记录通过的步骤为准，本文不预先声明完成。

`refresh` 重新构建两侧应用并保留数据库、签名密钥及身份绑定；它不自动运行上游增量迁移。上游 schema 改变时，先用 ai-gateway 自身迁移制品显式升级该隔离数据库。控制面替换前核对状态目录挂载和进程归属，构建失败保留当前运行实例。

## 浏览器验收与导出

```bash
node components/console/web/fixtures/maas-real-pages/integrated-browser.mjs
node components/console/web/fixtures/maas-real-pages/integrated-export.mjs
```

浏览器读取私有状态，使用真实会话完成首次选择、原生 MaaS 管理和成员登录。新成员通过真实平台管理 API 创建，未以数据库写入或假响应代替自动开户。整套系统尚缺其他首次配置条件时，不伪置 `setupCompleted`，不把成员管理 API 检查当成该管理页面的交互验收。

报告输出至 `output/maas-integrated-pages/browser-report.json`。只有 `status=passed` 才允许导出入口及说明；失败报告保留已完成检查和错误边界，不能作为完整成功证据。截图覆盖 1024、1440、1920 桌面宽度，个人 Key 只拍掩码状态。导出检查排除私有管理 token、OIDC client secret 和测试账号密码。

Kubernetes 和 S3 仍使用仓库既有本地替身。模型供应商使用明确的本地测试配置；没有真实供应商凭据时，不以测试响应证明真实模型推理。飞书上游的真实授权需要独立的租户配置与验收，协议恢复测试不能冒充真实飞书登录。
