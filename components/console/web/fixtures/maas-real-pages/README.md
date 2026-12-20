# Skymythos × ai-gateway 真实页面联调

本目录运行两个项目的正式前端与真实管理后台，浏览器不替换业务接口。MaaS 的登录、供应商、模型、成员、Key 页面来自 ai-gateway 自带的 Console；不重新实现它们。

## 当前范围

- Skymythos：当前 worktree 的 Console production build + 当前源码构建的 Control Plane + 独立 PostgreSQL。
- ai-gateway：本机 ai-gateway 源码的隔离快照，构建其原生 Console 和 Go 后台 + 独立 PostgreSQL/Redis；保留原仓库所有未提交改动。
- 两侧的管理员初始化、表单校验、配置保存、成员管理与登录会话使用真实 API 和数据库。
- Skymythos 的 S3、Kubernetes 使用仓库既有本地替身；因此不证明 Sandbox、文件存储或 Agent 实际执行。为查看普通管理页面，验收账号通过正式 onboarding API 预置完成状态；截图同时保留首次配置向导，不将预置当作完整系统初始化证据。
- 未实现 Skymythos OIDC Provider、ai-gateway OIDC RP、后台集成 token/权限合同与自动交付个人 Key。两个应用目前各自登录，没有把这些未来行为伪造成成功。
- 供应商仅使用本地测试地址和演示 Key，不调用真实供应商；不使用现存 maas-media/pole 集群和数据。

## 启动和打开

命令在本 worktree 根目录执行：

```bash
python3 -I components/console/web/fixtures/maas-real-pages/fusion-stack.py up
python3 -I components/console/web/fixtures/maas-real-pages/maas-stack.py up
python3 -I components/console/web/fixtures/maas-real-pages/maas-stack.py gateway
```

端口由系统动态分配，以上命令输出真实地址。当前状态保存在 `.fusion/local-verify/maas-real-pages/`。两个状态文件含本地运行信息，其中 MaaS 文件还含测试 Secret，不要发布。

运行 Fusion 需要 Docker、Go、pnpm、openssl 和已有的含 Python 且具有 RepoDigest 的 Fusion runtime 镜像。可用 `FUSION_REVIEW_RUNTIME_IMAGE` 指定本机已有镜像，不会自动部署到集群。

```bash
python3 -I components/console/web/fixtures/maas-real-pages/fusion-stack.py status
python3 -I components/console/web/fixtures/maas-real-pages/maas-stack.py status
```

本地验收管理员账号：`admin@example.test`，密码 `LocalDemoAdmin123!`。这是专用测试账号，不是任何存量环境的凭据。

Fusion 路径：

- `/login`：原生登录；全新测试库首次显示管理员初始化。
- `/w/<workspaceId>/onboarding`：原生首次服务配置向导。
- `/w/<workspaceId>/settings?section=platform-ai-gateway`：模型网关设置、添加/编辑连接、模型目录。
- `/w/<workspaceId>/settings?section=platform-members`：全局成员管理、创建账号。
- `/w/<workspaceId>/chat`：原生 SkyBot 页面；没有 Sandbox 时显示实际启用条件。
- `/account/profile`：个人资料和密码管理。

MaaS 路径：

- `/login`、`/setup`：原生登录和初始化。
- `/workspace/providers`：供应商列表、添加、编辑。
- `/workspace/supply-models`：模型与供应商映射。
- `/workspace/models`：成员可见模型目录。
- `/workspace/members`：成员管理。
- `/workspace/api-keys`：管理员 Key 管理；普通成员打开同一路径查看自己的个人 Key。
- `/workspace/overview`、`/workspace/logs`：原生概览与调用记录。没有真实模型调用时保留空状态。

## 验收与截图

```bash
node components/console/web/fixtures/maas-real-pages/fusion-browser.mjs
node components/console/web/fixtures/maas-real-pages/maas-browser.mjs
node components/console/web/fixtures/maas-real-pages/fusion-catalog-browser.mjs
node components/console/web/fixtures/maas-real-pages/export.mjs
```

使用 `.fusion/local-verify/tools/node_modules/playwright-core` 和本机 Chrome，可用 `FUSION_CHROME` 指定浏览器。浏览器对正式应用进行点击、输入与提交，不使用 `page.route`、假的会话或重画页面。截图与报告位于 `output/maas-real-pages/`。

首次初始化和新建成员表单的截图来自首次操作；已经持久保存的账号不会在重跑时被删除或重建。三档宽度为 1024、1440、1920。

`fusion-catalog-browser.mjs` 从私有 `maas-catalog-access.json` 读取本地管理员自己的模型 Key，将地址转换为容器可访问的 `host.docker.internal`，通过正式表单保存连接，从真实 Rust Gateway 读取 `local-demo-model`，手动填写 OpenAI Chat Completions 协议及 32768/4096 容量后保存，并刷新验证。容量是本地验收配置，不是上游模型能力实测；该凭据属于当前管理员，不下发给其他成员。

`export.mjs` 将两边截图、浏览器报告与说明汇总到 `output/maas-real-pages/`，生成 `index.html` 原生页面入口索引。MaaS 构建来源、Gateway 既有二进制与停止恢复限制见 [MaaS 运行说明](maas-README.md)。Fusion 的停止/恢复已在当前实例验证；MaaS 停止/恢复尚未实测。Fusion 最新专属 network 启动路径仅做语法检查，当前实例使用先前已运行验证的网络配置。

## 停止与恢复

```bash
python3 -I components/console/web/fixtures/maas-real-pages/fusion-stack.py stop
python3 -I components/console/web/fixtures/maas-real-pages/maas-stack.py stop
python3 -I components/console/web/fixtures/maas-real-pages/fusion-stack.py resume
python3 -I components/console/web/fixtures/maas-real-pages/maas-stack.py up
python3 -I components/console/web/fixtures/maas-real-pages/maas-stack.py gateway
```

停止脚本仅操作带本任务标识的自有进程/容器，保留数据库数据。不得对用户存量环境执行清库或空库初始化。
