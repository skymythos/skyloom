# 原生 MaaS 真实页面本地栈

本目录脚本运行 ai-gateway **原有生产控制台和真实 Go 后端**。没有重绘 MaaS 页面，没有在页面注入 Skymythos 登录按钮，也没有用请求拦截伪造保存成功。

## 启动与打开

在 Fusion 当前 worktree 根目录执行：

```bash
python3 -I components/console/web/fixtures/maas-real-pages/maas-stack.py up
python3 -I components/console/web/fixtures/maas-real-pages/maas-stack.py gateway
python3 -I components/console/web/fixtures/maas-real-pages/maas-stack.py status
```

命令输出当前实例 URL。本次原生控制台是 `http://127.0.0.1:65449`；可从 `/login` 登录，进入 `/workspace/providers`、`/workspace/supply-models`、`/workspace/members`、`/workspace/api-keys` 和 `/workspace/models` 操作。

仅本地演示账号：

| 身份 | 邮箱 | 演示密码 |
| --- | --- | --- |
| 管理员 | `admin@example.test` | `LocalDemoAdmin123!` |
| 普通成员 | `member@example.test` | `LocalDemoMember123!` |

首次空库运行浏览器脚本会在原生页面完成初始化和测试成员创建；后续重跑复用已有数据与浏览器会话。测试账号、cookie 和个人 Key 均限于此独立本地实例。不要填写真实供应商凭据。

## 隔离方式

- 从本地 `ai-gateway/control-plane` 工作目录复制当前源文件快照到 `.fusion/local-verify/maas-real-pages/source/control-plane`，前端和 Go 均在快照中构建；原 ai-gateway 源码不修改。
- 复用已有 `node_modules`，不自动安装 Node、Go 或依赖；前端 production build 经 Go embed 原样提供。
- 创建专属 `fusion-maas-pages-pg-*`（PostgreSQL 16）和 `fusion-maas-pages-redis-*`（Redis 7）容器，只发布随机 loopback 端口，不使用现存容器或 volume。
- 首次空库只执行 `001_schema.sql`，后续启动不重复执行。容器可写层保存数据，停止后保留容器和数据库。
- 控制面 JWT、加密 key、内部 token 随机生成，保存在状态目录权限为 600 的 manifest 中，不输出到交付说明。
- Rust Gateway 复用 ai-gateway 已有本机 `target/debug/tclaw-gateway` 二进制，复制到状态目录，连接本次独立 Redis 和控制面。该二进制构建于 2026-11-05；此处仅验证目录兼容，不代表它与当前源码完全一致。
- 自定义供应商只指向本机假上游，Key 为明确假值。供应商原生“充值”操作仅登记 100 USD 测试余额，不产生付款。登记余额是报价进入 Gateway 目录的真实前置条件。

## 真实浏览器验收

```bash
node components/console/web/fixtures/maas-real-pages/maas-browser.mjs
```

复用 Fusion `.fusion/local-verify/tools/node_modules/playwright-core` 和本机 Chrome；可通过 `FUSION_CHROME` 指定可执行文件。

已通过真实表单完成管理员初始化、密码登录、自定义供应商保存、登记余额、模型与报价创建、普通成员创建和编辑、管理员 Key 列表、普通成员密码登录、查看/隐藏自己的 Key，以及成员模型目录。`/v1/models` 使用管理员自己的模型 Key 真实返回 `local-demo-model`。

脚本可重复运行，保留测试数据。首次创建的表单截图不会因之后复用数据而删除。产品限制同一邮箱 15 分钟最多 5 次密码登录，脚本保存并续用真实 cookie，避免重复运行频繁登录；不修改产品限流规则。

输出均位于 `.fusion/local-verify/maas-real-pages/`：

- `screenshots/maas-*-{1024,1440,1920}.png`：原生生产页面与表单。
- `maas-browser-report.json`：最近一次真实浏览器的请求、页面错误和视口结果。
- `maas-server.log`：真实服务请求日志，包含首次初始化和创建动作的记录。
- `maas-build.log`：真实前端 typecheck/build 与 Go build 日志。
- `maas-gateway-models.json`：Gateway 模型目录响应。
- `maas-catalog-access.json`：只供本次本地联调读取的管理员个人模型 Key 和 Gateway 地址，不应当用作共享平台凭据。

## 停止与保留数据

```bash
python3 -I components/console/web/fixtures/maas-real-pages/maas-stack.py stop
```

脚本实现会终止 manifest 中命令路径属于本演示的进程，并校验容器 ownership label 后停止本次专属容器；不执行容器或数据库删除。重新运行 `up` 和 `gateway` 可启动已有容器。为保持当前联调页面在线，本次没有执行 `stop` → `up`，停止与重启后的数据保留尚未实测。

## 能力边界

真实后端支持当前密码登录和 MaaS 管理能力。本次未实现或冒充跨站 OIDC、Skymythos 自动开户/发钥、真实飞书授权、Engine 或真实上游推理。管理员不可通过现有接口读取其他成员个人 Key；跨系统托管仍需要后续公开接口合同。供应商和模型修改确实保存于本次 PostgreSQL，但这里没有线上部署。
