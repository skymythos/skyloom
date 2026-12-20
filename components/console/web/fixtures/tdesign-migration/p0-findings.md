# P0 组合验证结果（TDesign × Fusion × assistant-ui）

- 基线 commit：`236c1e026ac11fa5ecb1213fb32352d4d5098b46`
- 分支：`codex/tdesign-feasibility`
- 固定版本：`tdesign-react 1.18.5`、`@assistant-ui/react 0.15.31`、React `19.2.8`、TypeScript `7.0.2`、Vite `8.2.1`
- 探针入口：`fixtures/tdesign-migration/p0-probe.html`（production 构建，不是 dev 态）

## 复现命令

```bash
cd components/console/web
pnpm build                                                   # 必须先构建：探针注入这份 production CSS
node fixtures/tdesign-migration/build-probes.mjs             # 产出 <repo>/.fusion/local-verify/probes/
node fixtures/tdesign-migration/p0-probe-browser.mjs --out /tmp/tds-p0        # 16 组 viewport×主题×密度
node fixtures/tdesign-migration/p0-focus-probe.mjs  --out /tmp/tds-p0-focus   # 焦点与滚动锁专项
```

**探针样式来自 `dist/assets/index-*.css` 注入，不是探针自建样式。** 原因见下面「假阳性更正」：
`tdesign-react` 的部分组件模块以副作用 import 自己的 CSS，独立入口构建会把它们 emit 成**未分层**规则，
足以掩盖真实页面的层序问题。

`p0-probe-browser.mjs` / `p0-focus-probe.mjs` 使用仓库状态目录 `.fusion/local-verify/tools` 里的
`playwright-core`（由 `scripts/local-verify/browser.sh` 的 `ensure_playwright` 安装，不进仓库依赖），
并用本机 Chrome。它们只写 `--out` 目录。

## 已确认（可复现的正面结论）

| 项 | 证据 |
| --- | --- |
| CSS 层级顺序 | `src/layers.css` 显式声明 `@layer properties, theme, base, tdesign, components, utilities;` 并先于 `styles.css` 加载；production CSS 层块顺序为 properties → theme → base → tdesign → utilities，9524 条 `.t-` 规则**全部**在 `@layer tdesign` 内、未分层 0 条；实测 `input.t-input` 的 `display` 由 utility 覆盖为 `block`（TDesign 原值 `flex`），说明「preflight < TDesign < utilities」这一层序真正成立 |
| 官方样式单入口 | `styles.css` 只有一处 `@import "tdesign-react/dist/tdesign.css" layer(tdesign)`；`dist/tdesign.css` 无 reset 污染（81 个非 `.t-` 选择器全部是组件作用域，无 `html`/`body`/`*` 全局重置） |
| token 桥接生效 | 主按钮 `background-color: rgb(23, 23, 23)`（Fusion `--accent`），不是 TDesign 默认蓝 `#0052d9`；输入框边框 `rgb(209,209,209)` = `--border`；正文 `rgb(23,23,23)` = `--fg` |
| 深浅主题 | `light` 主按钮 `#171717`/白字；`dark` 主按钮 `#f5f5f5`/`#0f0f0f` 字；输入框底色 `#0f0f0f`、边框 `#52525b` |
| 密度联动 | compact：控件高 `32.39px`、正文 `13px`、圆角 `7px`；comfortable：`36px`、`14px`、`8px`。TDesign 尺寸跟随 `--spacing`/`--text-*`/`--radius-*`，没有第二个密度开关，没有 `zoom` |
| 主题单一来源 | 切换主题后 `data-theme` 与 `theme-mode` 同时变为 `dark`：`['light','light'] → ['dark','dark']`；首屏 `index.html` 也在绘制前同时写入两个属性 |
| 浮层链打开 | `Drawer → Dialog → Select` 三层可同时打开，Select 可展开并渲染 3 个候选项（`.t-select-option`） |
| 逐层关闭 | 第 1 次 Escape 只关最内层 Select 下拉（`dropdownVisible:false`，Dialog/Drawer 仍可见）；第 2 次 Escape 关 Dialog，Drawer 仍在 |
| 滚动锁释放 | 模态打开期间 `body overflow: auto hidden`；最后一个模态关闭后回到打开前的 `visible`（`scrollLockReleased: true`） |
| 桌面视口 | 1024/1440/1920/2300 四种宽度 × 深浅主题 × 两种密度共 16 组，`scrollWidth - clientWidth = 0`，无横向溢出，无 `pageerror` |

## 假阳性更正（重要）

第一轮 P0 曾得出「token 桥接生效、TDesign 视觉正常」的结论，**该结论当时是假阳性**，已更正：

1. 第一轮把 `@layer tdesign;` 写在 `styles.css` 顶部。Vite/Rolldown 在真实应用入口下把
   `@import "tdesign-react/dist/tdesign.css" layer(tdesign)` 正确放进 tdesign 层，但层序是
   `tdesign → theme → base → …`，即 **tdesign 低于 Tailwind preflight**。
2. preflight 在 base 层声明 `*,:after,:before{border:0 solid}` 与
   `button,input,select,optgroup,textarea{background-color:#0000;border-radius:0;font:inherit;color:inherit}`。
   因为层优先级高于选择器特异度，TDesign 的边框、底色、圆角、字号被整层压掉，只剩 preflight 未声明的
   `height`（来自 `--td-comp-size-m`）等生效。真实页面上输入框与按钮退化为裸文本外观。
3. 第一轮的独立探针之所以「看起来正常」，是因为探针入口把同一份 TDesign CSS emit 成了**未分层**规则，
   未分层优先级高于所有 `@layer`，所以探针测到的是假象。同一份源码在两个入口下产出不同层形态，
   正好印证了方案 §6「CSS 顺序在真实 Vite production build 决定，不能只依赖 import 先后推断」。

**修正**：新增 `src/layers.css` 一次性声明层序，`main.tsx` 先加载它、再加载 `styles.css`；
`styles.css` 不再写 `@layer` 语句。探针改为注入 production CSS，并在注入后等待
TDesign 的 `transition: all .2s` 结束再测量（否则会读到 `border-radius 1.16px` 这类过渡中间值）。
`component-contract.test.ts` 增加断言：`layers.css` 必须只包含层序声明、必须声明
`properties, theme, base, tdesign, components, utilities` 这一顺序、必须早于 `styles.css` 加载。

## G0/G1 的浏览器证据（production CSS）

探针页现在同时覆盖对话 Part：真实 `<AssistantThread><AssistantMessages>` 传入一个带
`tool-call` Part 的消息，`parts` 声明 `hostCovers: ["text","data","generative-ui"]` +
`DEFAULT_TOOL_CARD_REGISTRY`；再渲染一个合法 Envelope 与一个非法 spec。

16 组视口×主题×密度实测（`p0-probe-browser.mjs` 的 `chatChecks`）：

| 断言 | 结果 |
| --- | --- |
| 工具卡数量 | 每组恒为 1（重复渲染会被去重） |
| 工具卡内容 | `assistant_page_resource` / 已完成 / kind=page / id=marketplace / 调用 ID |
| 生成式 UI artifact | 每组恒为 1，渲染 Summary + Metric + Status + KeyValue + Comparison（TDesign Card/Descriptions/Tag/Table） |
| 非法 spec | 每组恒为 1 个 fallback，诊断码 `unknown_component`，detail 指向 `spec.root[0]` |
| pageerror | 0 |

这是 production CSS 下的渲染证据，仍**不是**真实后端 E2E：工具结果来自探针构造的夹具。

## P2 浮层交互矩阵（TD-OVERLAY-01）

验证对象是**真实共享控件**（`components/ui` 的 `Dialog` / `Drawer` / `SelectControl`），
渲染在 production 构建产物上并注入 production CSS：

```bash
cd components/console/web
pnpm build && node fixtures/tdesign-migration/build-probes.mjs
PLAYWRIGHT_MODULE=<repo>/.fusion/local-verify/tools/node_modules/playwright-core \
FUSION_CHROME="/Applications/Google Chrome.app/Contents/MacOS/Google Chrome" \
node fixtures/tdesign-migration/overlay-matrix-browser.mjs --out /tmp/overlay-matrix
```

24 组 = 6 视口（1024×900、1440×900、1920×1080、2300×900、**1440×600**、**1440×400**）
× 4 主题/密度。全部通过，`pageerror` 为 0：

| 维度 | 实测 |
| --- | --- |
| 真实滚动 | 候选 `Viewport` 的 `scrollTop` 0 → 300 → 0；`window.scrollY` 全程不变（背景不被带动） |
| 页面内选择器键盘 | `ArrowDown` + `Enter` 选择后关闭，焦点回到 `role="combobox"` 触发器；`Escape` 同样回焦 |
| Dialog 初始焦点 | 面板正文以选择器开头时，焦点落在选择器触发器（此前落到关闭按钮，已修） |
| 层级 | Dialog positioner 111 < 选择器内容 120；Drawer 120 < 嵌套 Dialog positioner 130 < 嵌套选择器 140 |
| 滚动锁 | Dialog 打开期间 `body overflow` 非 visible；关闭后回到打开前的 `visible` |
| 逐层 Escape | 选择器 → Dialog 两层；Drawer→Dialog→选择器三层，每层只关自己，父层保留 |
| 回焦链 | 嵌套 Dialog 关闭 → 回 `#open-inner-dialog`（在 Drawer 内）；Drawer 关闭 → 回 `#open-drawer`；全部关闭后滚动锁释放 |
| 受控拒绝 | `closeDisabled` 时 Escape 与遮罩点击都不关闭，关闭按钮为 disabled |
| 桌面几何 | 面板四边都在视口内（含 1440×400 短窗口），`documentOverflow` 恒为 0 |
| 控件视觉一致 | 选择器触发器与 `input.t-input` 的圆角、高度一致（compact 7px/32.39px，comfortable 8px/36px） |

## P2 控件 token 收敛（自动化门禁）

`fixtures/tdesign-migration/control-gallery-browser.mjs` 把 19 类真实共享控件放在同一页，
在 production CSS 下测量 computed 圆角、高度与字体族，并按语义刻度断言：

```bash
cd components/console/web
pnpm build && node fixtures/tdesign-migration/build-probes.mjs
PLAYWRIGHT_MODULE=<repo>/.fusion/local-verify/tools/node_modules/playwright-core \
FUSION_CHROME="/Applications/Google Chrome.app/Contents/MacOS/Google Chrome" \
node fixtures/tdesign-migration/control-gallery-browser.mjs --out /tmp/control-gallery
```

4 组主题×密度全部通过。compact 实测：token 刻度 `control=7px / panel=10px / extra=14px`、
控件高度 `32.39px`；comfortable：`8 / 12 / 16px`、`36px`。逐个控件：

| 控件 | 圆角 | 高度 |
| --- | --- | --- |
| 按钮、链接按钮、输入框、单选触发器、搜索触发器 | 7px | 32.3906px = `--td-comp-size-m` |
| 文本域 | 7px | 79.19px（内容高，非控件档位） |
| 多选标签容器 | 7px | 41.58px |
| 单选选择项 / 提示框 / 提示条 | 7px | — |
| 分段页签 / 开关 / 单选圆点 / 滑杆拇指 / 徽标 | 胶囊 | — |
| 勾选框 | 4px | 18px |
| 折叠分区 | 10px = `--td-radius-large` | — |
| 表格容器 | 0（与 TDesign Table 一致） | — |

本轮据此修掉 3 处漂移：`Tooltip` 内容 `rounded-md → rounded-lg`、`MultiSelect` 容器与候选项
`rounded-md → rounded-lg`、`RadioGroupChoice` `rounded-md → rounded-lg`。

**注意**：该脚本第一版的高度断言其实是空断言（实测字段覆盖了期望字段），已修正为按
`--td-comp-size-m` 的真实像素值比较；这条记录保留，避免以后把「跑绿」当成「已验证」。

## G1 就绪：宿主详情槽（capability-preserving）

把 SessionTimeline 这类入口换成 TDesign 工具卡时，最容易被丢掉的是原「加载完整输出」分页能力。
因此给工具卡加了**只读详情槽**而不是整块替换：

- `ToolCardProps.detail?: ReactNode`：卡片在结果区之后渲染宿主提供的只读详情，卡片本身不解析它、不注册任何动作；
- `AssistantPartsConfig.toolDetail?: (context) => ReactNode`：宿主按 `toolCallId/toolName/messageId/partIndex/args/result`
  构造详情，因此 `SessionTimeline` 可以把既有 `EventContentPager` 挂进 TDesign 卡而不丢能力；
- 测试覆盖：详情只渲染一次、卡片仍是 `.t-card`、`executeTool` 与 `fetch` 零调用、未提供详情时不渲染空槽。

这样五个入口的 G1 接线就退化成一行 `parts={{ hostCovers: [...], tools: DEFAULT_TOOL_CARD_REGISTRY, toolDetail }}`，
但**仍未接线**：接线会改变会话时间线的既有工具栏结构与十余条既有测试，且 Task 详情页没有浏览器夹具，
无法按规范给出真实页面证据。这一项留待有 Task 详情浏览器验收能力时再做。

## 反馈出口收口（P6 准备）

`lib/query-feedback.ts` 原先直接 `import { toast } from "sonner"`，绕过了共享 Toaster 原语。
现在改为从 `components/ui/sonner.tsx` 重新导出的 `toast` 取用，
并把 `feedback-boundary.test.ts` 的允许名单从「两个文件」收紧到**只有 `components/ui/sonner.tsx`**。
将来把反馈换成 TDesign Message/Notification 时只改这一个文件。

## 窄 Sidecar 场景（浮层矩阵补充）

浮层矩阵新增 `narrow=1` 场景：360px 内容列（模拟窄 Sidecar）× 深浅主题，验证
选择器面板在视口内、页面无横向溢出、候选可真实滚动、Escape 关闭并回焦、Dialog 面板在视口内且 Escape 回焦。
2 组全部通过。

## 控件画廊扩展

`control-gallery-browser.mjs` 的覆盖从 19 类扩到 **22 类**，新增上传区（`--td-radius-large`，实测 10px）、
空状态（无容器圆角，实测 0px）、表格容器（直角，实测 0px）。仍是 4 组主题×密度全绿。

## 未通过 / 必须在 P2 之前关闭的风险

这些是 P0 的退出条件，当前**未关闭**，不能包装成已实现能力。

1. **TDesign 1.18.5 没有 focus trap。** 打开 Dialog 后连按 Tab 14 次、打开 Drawer 后连按 Tab 10 次，
   焦点都会离开浮层（`focusEscaped: true`）。`es/` 内没有任何 `focus-trap`/`focusin` 实现。
   方案第 7 节假设“库负责自身 focus trap”对 TDesign 不成立。
2. **关闭后没有焦点回焦。** Dialog 与 Drawer 关闭后 `document.activeElement` 是 `body`，
   没有回到触发按钮（`activeAfterClose: body`）。方案第 5.2/7 节要求的“关闭有合法焦点归属”必须由 Fusion 适配层自己实现。
3. **Escape 默认不关闭浮层。** `dialogDefaultProps.closeOnEscKeydown` 与 `drawerDefaultProps.closeOnEscKeydown`
   都是 `undefined`，实现里回退到 `local.closeOnEscKeydown`（locale 对象上没有这个键），因此为假值。
   实测 Drawer 按 Escape 不关闭（`visibleAfterEscape: true`）。共享浮层适配必须显式传 `closeOnEscKeydown`
   与 `closeOnOverlayClick`，不能依赖默认值。
4. **父层 Escape 是否会误关父层，取决于焦点是否在父层内。** 因为焦点会逃出浮层（第 1 条），
   焦点落到 `body` 后父层收不到 keydown，表现为“Escape 关不掉最外层”。这两条是同一个根因，
   必须在共享浮层适配里用 Fusion 自己的焦点容器解决。

### 对方案的影响（需在 P2 前决策）

原方案第 7 节写“库负责自身 focus trap/滚动锁，Fusion 只适配上下文”。实测只对滚动锁成立。
因此 `components/ui/overlay-layer-context.tsx` 的适配层必须至少承担：

- 打开时把焦点移入浮层，并在 `Tab`/`Shift+Tab` 上做容器内循环；
- 关闭时按打开顺序把焦点还给触发元素（没有 trigger 的受控入口要有兜底）；
- 嵌套时只有最顶层响应 Escape，且关闭被调用方 `preventDefault()` 拒绝时保持父子一致；
- 最后一个模态关闭后确认滚动锁已释放。

这属于 P2「完整浮层子树」的前置改造，不影响已完成的 CSS/主题/token 结论。

## 补充审计：TDesign 的辅助技术（ARIA）能力

浮层能否整体换成 TDesign 组件，取决于它是否保留语义与键盘合同。对固定版本做了穷举审计：

```bash
cd components/console/web/node_modules/tdesign-react
grep -rho 'role: "[a-z]*"' es/ | sort | uniq -c        # 全构建仅 8 处：slider/img/button/switch/label
grep -rho '"aria-[a-z]*"' es/ | wc -l                  # 0 处
grep -rn "aria\|role" es/dialog/Dialog.js es/drawer/Drawer.js   # 无命中
```

实测 DOM 也印证：TDesign Dialog 面板只有 `.t-dialog` 与内联 `style`，**没有** `role="dialog"`、
`aria-modal`、`aria-labelledby`/`aria-describedby`；Select 只有 `.t-select` + 原生 `input`，
没有 `role="combobox"`/`listbox`/`option`。

对照现有实现：Radix Dialog 提供 `role="dialog"`、`aria-modal`、`aria-labelledby`/`aria-describedby`、
focus trap、关闭回焦、Escape 分层与滚动锁（`@radix-ui/react-dialog/dist/index.mjs`）。

**结论：交互型浮层与选择器不能用 TDesign 组件替换**，否则会同时丢掉对话框语义、组合框语义、
焦点陷阱与回焦，违反 [Console 前端规范](../../../../context-kg/technical/standards/console-frontend.md)
与质量门禁里“语义 role、键盘、焦点与受控状态”的要求。这也解释了为什么 Button/Input/Textarea
采用“原生元素 + TDesign 类名配方”是正确取舍：原生元素自带 role/键盘/ARIA，TDesign 只提供视觉。

由此 P2 的可行路线调整为：**交互与 ARIA 权威保留在现有原生 + Radix 共享控件，TDesign 承担视觉基线**
（token 已由 `styles.css` 从 Fusion 语义色/刻度单向桥接给 TDesign，因此两套外观天然同源）。
需要视觉差异收敛时改共享 recipe 或 token，不换组件实现。

理论上的替代方案（否决）：在 TDesign 组件外层再补 role/aria/focus 适配层。等价于重写 Radix 已提供的能力，
且要依赖 TDesign 私有 DOM 结构，违反“不依赖 `.t-*` 私有层级做补丁”的约束，收益为负。

### `overlay-focus.ts` 的定位

已实现 `components/console/web/src/components/ui/overlay-focus.ts`（焦点移入、Tab 循环、按序回焦、
最顶层独占 Escape、尊重 `closeDisabled`），用于**自建浮层**或将来确需 TDesign 浮层的场景；
它不是为了让 TDesign 浮层达标而必须启用的替代品。现有 Radix 浮层不依赖它。

## 真实页面验收（补证）

| 页面 | 方式 | 结果 |
| --- | --- | --- |
| Workspace Chat | `fixtures/workspace-chat-browser.mjs`（production 预览 + `/api/v1/**` 网络夹具，114 个请求全隔离） | **exit 0**：`pageErrors` 0、`failures` 0、`rejectedWrites` 0、`mockedSends` 0；1024/1440/1920/2300×900 加 1440×600、1440×400 共 6 组布局；24 次逐字符输入与 3 次 IME 检查焦点身份稳定 |
| 能力市场列表、工作区设置 | `fixtures/tdesign-migration/page-slices-browser.mjs` | 本轮新增，结果见该脚本的 report.json |

## 仍未验证（不得声称通过）

- 没有启动真实控制面与数据库，**没有**跑真实认证、真实持久化、真实模型输出与真实断线回放 E2E。
- 浏览器证据来自 production 构建 + 网络夹具：真实页面结构与真实 CSS 可信，**后台行为不可信**。
- 鼠标滚轮在候选列表内的真实滚动位移未记录（只用了键盘与点击）。
- 窄 Sidecar 容器下的浮层与选择器未单独验收。
