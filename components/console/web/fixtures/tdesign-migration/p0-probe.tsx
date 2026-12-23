// P0 组合验证探针：在真实 production 构建里验证 TDesign 的 CSS 层级、token、主题、密度与浮层链。
// 用 `?theme=dark&density=comfortable` 切换状态；构建：node fixtures/tdesign-migration/build-p0-probe.mjs
// 本文件不在 src 下，不参与 tsc -b 与 i18n 检查，属于验收 fixture，不是产品页面。
import { StrictMode, useEffect, useState } from "react";
import { createRoot } from "react-dom/client";
import { Button, ConfigProvider, Dialog, Drawer, Input, Select, Tag } from "tdesign-react";
import { AssistantMessages, AssistantThread } from "../../src/components/assistant-ui/assistant-thread";
import { DEFAULT_TOOL_CARD_REGISTRY } from "../../src/components/assistant-ui/tool-cards";
import { FUSION_UI_CATALOG_VERSION, FUSION_UI_SCHEMA_VERSION, GenerativeUiArtifact } from "../../src/components/assistant-ui/generative-ui";
import enUS from "tdesign-react/es/locale/en_US";
import zhCN from "tdesign-react/es/locale/zh_CN";
// 刻意不导入 styles.css：探针由 p0-probe-browser.mjs / p0-focus-probe.mjs 注入
// production 构建产物 dist/assets/index-*.css，因此层序与真实页面完全一致。

const params = new URLSearchParams(window.location.search);
const initialTheme = params.get("theme") === "dark" ? "dark" : "light";
const initialDensity = params.get("density") === "comfortable" ? "comfortable" : "compact";
const initialLanguage = params.get("language") === "en" ? "en" : "zh-CN";

/** 与 src/components/console-preferences.tsx 同一次更新写入两个属性，这里复刻同样的根节点合同。 */
function applyRoot(theme: "light" | "dark", density: "compact" | "comfortable") {
  const root = document.documentElement;
  root.dataset.theme = theme;
  root.setAttribute("theme-mode", theme);
  root.dataset.density = density;
  root.lang = initialLanguage;
}

function Probe() {
  const [theme, setTheme] = useState<"light" | "dark">(initialTheme);
  const [density, setDensity] = useState<"compact" | "comfortable">(initialDensity);
  const [drawerOpen, setDrawerOpen] = useState(false);
  const [dialogOpen, setDialogOpen] = useState(false);
  const [value, setValue] = useState<string>("");
  const [selected, setSelected] = useState<string>("alpha");

  useEffect(() => {
    applyRoot(theme, density);
    window.__probe = {
      theme,
      density,
      openDrawer: () => setDrawerOpen(true),
      openDialog: () => setDialogOpen(true),
      dialogOpen,
      drawerOpen,
    };
  }, [theme, density, dialogOpen, drawerOpen]);

  return (
    <ConfigProvider globalConfig={{ classPrefix: "t", ...(initialLanguage === "en" ? enUS : zhCN) }}>
      <main className="min-h-dvh bg-background p-6 text-foreground" data-probe="p0">
        <h1 className="text-xl font-semibold" id="probe-title">
          P0 组合验证探针
        </h1>
        <p className="mt-1 text-xs text-muted-foreground" id="probe-root-state">
          {theme} / {density}
        </p>

        <section aria-label="token 探针" className="mt-6 flex flex-col gap-3">
          <div className="flex items-center gap-2">
            <Button id="probe-button-primary" theme="primary" variant="base">
              主要动作
            </Button>
            <Button id="probe-button-default" theme="default" variant="outline">
              次要动作
            </Button>
            <Button id="probe-button-disabled" theme="primary" variant="base" disabled>
              不可用
            </Button>
          </div>
          <Input id="probe-input" aria-label="探针输入" placeholder="输入内容" value={value} onChange={(next) => setValue(next)} />
          <div className="flex items-center gap-2">
            <Tag id="probe-tag-success" theme="success" variant="light">
              成功
            </Tag>
            <Tag id="probe-tag-warning" theme="warning" variant="light">
              警告
            </Tag>
            <Tag id="probe-tag-danger" theme="danger" variant="light">
              失败
            </Tag>
          </div>
          <p id="probe-body-text" className="text-sm">
            正文 13px 基线
          </p>
        </section>

        <section aria-label="对话 Part 探针" className="mt-6 flex flex-col gap-3" id="probe-chat">
          <h2 className="text-sm font-semibold">G0/G1：原生 Part 与 TDesign 工具卡</h2>
          <AssistantThread scope="probe-thread" items={PROBE_CHAT_ITEMS} getMessage={probeChatMessage}>
            <AssistantMessages<ProbeChatItem> parts={{ hostCovers: ["text", "data", "generative-ui"], tools: DEFAULT_TOOL_CARD_REGISTRY }}>
              {(item) => <p className="text-sm">{item.text}</p>}
            </AssistantMessages>
          </AssistantThread>
          <h2 className="text-sm font-semibold">生成式 UI 目录 V1：合法 spec 与非法 spec 降级</h2>
          <GenerativeUiArtifact
            mode="envelope"
            candidate={{ schemaVersion: FUSION_UI_SCHEMA_VERSION, catalogVersion: FUSION_UI_CATALOG_VERSION, summary: "资源比较", spec: PROBE_SPEC }}
            binding={{ artifactId: "probe-artifact", contentRevision: 1, source: { scopeKey: "probe", workspaceId: "probe-ws", messageId: "probe-msg" } }}
          />
          <GenerativeUiArtifact
            mode="envelope"
            candidate={{ schemaVersion: FUSION_UI_SCHEMA_VERSION, catalogVersion: FUSION_UI_CATALOG_VERSION, summary: "坏快照", spec: { root: [{ component: "NotInCatalog", key: "x" }] } }}
            binding={{ artifactId: "probe-artifact-bad", contentRevision: 1, source: { scopeKey: "probe", workspaceId: "probe-ws", messageId: "probe-msg" } }}
          />
        </section>

        <section aria-label="浮层链探针" className="mt-6 flex flex-col gap-2">
          <div className="flex items-center gap-2">
            <Button id="probe-drawer-trigger" onClick={() => setDrawerOpen(true)}>
              打开 Drawer
            </Button>
            <Button id="probe-dialog-trigger" variant="outline" onClick={() => setDialogOpen(true)}>
              单独打开 Dialog
            </Button>
          </div>
        </section>
      </main>

      <Drawer
        id="probe-drawer"
        visible={drawerOpen}
        onClose={() => setDrawerOpen(false)}
        header="外层 Drawer"
        size="480px"
        attach={() => document.body}
      >
        <div className="flex flex-col gap-3">
          <p className="text-sm">Drawer 内打开 Dialog，再在 Dialog 内放选择器。</p>
          <Button id="probe-dialog-in-drawer" onClick={() => setDialogOpen(true)}>
            在 Drawer 内打开 Dialog
          </Button>
        </div>
      </Drawer>

      <Dialog
        id="probe-dialog"
        visible={dialogOpen}
        onClose={() => setDialogOpen(false)}
        header="内层 Dialog"
        attach={() => document.body}
        footer={
          <div className="flex justify-end gap-2">
            <Button id="probe-dialog-cancel" variant="outline" onClick={() => setDialogOpen(false)}>
              取消
            </Button>
            <Button id="probe-dialog-confirm" theme="primary" onClick={() => setDialogOpen(false)}>
              确定
            </Button>
          </div>
        }
      >
        <div className="flex flex-col gap-3">
          <Select
            id="probe-select"
            aria-label="内层选择器"
            filterable
            value={selected}
            onChange={(next) => setSelected(String(next))}
            options={[
              { label: "选项 alpha", value: "alpha" },
              { label: "选项 beta", value: "beta" },
              { label: "选项 gamma", value: "gamma" },
            ]}
          />
          <Input id="probe-dialog-input" aria-label="Dialog 内输入" placeholder="Dialog 内输入" />
        </div>
      </Dialog>

      <div className="fixed bottom-3 left-3 flex gap-2">
        <Button id="probe-toggle-theme" size="small" variant="outline" onClick={() => setTheme(theme === "light" ? "dark" : "light")}>
          切换主题
        </Button>
        <Button
          id="probe-toggle-density"
          size="small"
          variant="outline"
          onClick={() => setDensity(density === "compact" ? "comfortable" : "compact")}
        >
          切换密度
        </Button>
      </div>
    </ConfigProvider>
  );
}


type ProbeChatItem = { id: string; role: "assistant"; text: string };
const PROBE_CHAT_ITEMS: ProbeChatItem[] = [{ id: "probe-tool-message", role: "assistant", text: "下面是只读工具结果。" }];

function probeChatMessage(item: ProbeChatItem) {
  return {
    id: item.id,
    role: item.role,
    content: [
      { type: "text" as const, text: item.text },
      {
        type: "tool-call" as const,
        toolCallId: "probe-tool-call-1",
        toolName: "assistant_page_resource",
        args: { page: "marketplace", reason: "共享控件迁移后的回归" },
        result: { ok: true, kind: "page", id: "marketplace", summary: "能力市场列表页" },
      },
    ],
  };
}

// 必须匹配 generative-ui/catalog.ts 的逐组件 props 合同：未知 prop、非稳定 key 都会整快照拒绝。
const PROBE_SPEC = {
  root: [
    { component: "Summary", key: "summary", props: { title: "执行摘要", text: "两个工作区设置的差异已归纳。" } },
    {
      component: "Row",
      key: "metrics",
      props: { gap: "medium" },
      children: [
        { component: "Metric", key: "m1", props: { label: "变更字段", value: 2, tone: "positive" } },
        { component: "Status", key: "s1", props: { label: "状态", tone: "success" } },
      ],
    },
    { component: "KeyValue", key: "kv", props: { items: [{ key: "workspaceName", label: "名称", value: "Fixture Workspace" }] } },
    {
      component: "Comparison",
      key: "cmp",
      props: {
        title: "版本比较",
        columns: [{ id: "field", title: "字段" }, { id: "before", title: "迁移前" }, { id: "after", title: "迁移后" }],
        rows: [{ id: "row-1", cells: ["按钮", "shadcn 配方", "TDesign 配方"] }],
      },
    },
  ],
};

declare global {
  interface Window {
    __probe?: Record<string, unknown>;
  }
}

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <Probe />
  </StrictMode>,
);
