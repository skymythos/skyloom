import path from "node:path";
import { configDefaults, defineConfig } from "vitest/config";
import type { Plugin } from "vite";
import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";
import { tdesignStyleBoundary } from "./scripts/tdesign-style-boundary.ts";
import { localeCatalog } from "./scripts/locale-catalog.ts";
import { collectReferencedOperationNames } from "./scripts/operation-map-prune.ts";
import { precompressAssets } from "./scripts/precompress-assets.ts";
import { shikiLangSubset } from "./scripts/shiki-lang-subset.ts";

const isVitest = Boolean(process.env.VITEST);

const RUNTIME_CONFIG_PLACEHOLDER = "<!-- __FUSION_RUNTIME_CONFIG__ -->";

function runtimeConfigDevFallback(): Plugin {
  return {
    name: "fusion-runtime-config-dev",
    apply: "serve",
    transformIndexHtml(html) {
      return html.replace(RUNTIME_CONFIG_PLACEHOLDER, '<script src="/runtime-config.js"></script>');
    },
  };
}

function bootstrapModulePreload(): Plugin {
  return {
    name: "fusion-bootstrap-modulepreload",
    apply: "build",
    transformIndexHtml: {
      order: "post",
      handler(html, ctx) {
        const bundle = ctx.bundle;
        if (!bundle) return html;
        const bootstrapChunk = Object.values(bundle).find(
          (item) =>
            item.type === "chunk" &&
            (item.facadeModuleId?.replaceAll("\\", "/").endsWith("/src/bootstrap.tsx") ||
              /^assets\/bootstrap-.*\.js$/.test(item.fileName)),
        );
        if (!bootstrapChunk) return html;
        const tag = `    <link rel="modulepreload" crossorigin href="/${bootstrapChunk.fileName}">\n`;
        return html.includes(tag) ? html : html.replace("  </head>", `${tag}  </head>`);
      },
    },
  };
}

/** 仅在 Vite 生产构建内存中裁剪未被 src 引用的 operation-map 条目，磁盘源文件保持原样不动。 */
function pruneUnusedOperationMapPlugin(): Plugin {
  let cachedUsedOperations: Set<string> | null = null;
  return {
    name: "fusion-prune-unused-operation-map",
    apply: "build",
    buildStart() {
      cachedUsedOperations = null;
    },
    transform(code, id) {
      const normalized = id.replaceAll("\\", "/");
      if (!normalized.endsWith("/src/api/operation-map.ts")) return null;
      const srcRoot = path.resolve(path.dirname(id), "..");
      const used = (cachedUsedOperations ??= collectReferencedOperationNames(srcRoot));

      type EstreeProperty = {
        type: string;
        start: number;
        end: number;
        key?: { type: string; value?: unknown; name?: string };
      };
      type EstreeProgram = {
        body: Array<{
          type: string;
          declaration?: {
            type: string;
            declarations?: Array<{
              id?: { type: string; name?: string };
              init?: { type: string; start: number; end: number; properties?: EstreeProperty[] };
            }>;
          };
        }>;
      };

      const ast = this.parse(code) as unknown as EstreeProgram;
      for (const stmt of ast.body) {
        if (stmt.type !== "ExportNamedDeclaration" || stmt.declaration?.type !== "VariableDeclaration") continue;
        for (const decl of stmt.declaration.declarations ?? []) {
          if (decl.id?.name !== "operationMap" || decl.init?.type !== "ObjectExpression") continue;
          const properties = decl.init.properties ?? [];
          const kept = properties.filter((prop) => {
            if (prop.type !== "Property" || !prop.key) return true;
            const keyName = prop.key.type === "Literal"
              ? String(prop.key.value ?? "")
              : prop.key.type === "Identifier"
                ? prop.key.name ?? ""
                : "";
            return !keyName || used.has(keyName);
          });
          if (kept.length === properties.length) return null;
          const rebuiltObject = `{\n  ${kept.map((prop) => code.slice(prop.start, prop.end)).join(",\n  ")}\n}`;
          const nextCode = `${code.slice(0, decl.init.start)}${rebuiltObject}${code.slice(decl.init.end)}`;
          return { code: nextCode, map: null };
        }
      }
      return null;
    },
  };
}

/** 生产构建剥离 avatar-core 仅用于开发/单测校验静态 JSON 的 ajv/dist/2020 运行时（单测阶段保持原样校验）。 */
function stripAvatarRuntimeValidatorPlugin(): Plugin {
  const virtualId = "\0virtual:noop-ajv";
  const isAjvSchema2020 = (id: string) =>
    id === "ajv/dist/2020.js" || id.replaceAll("\\", "/").endsWith("/ajv/dist/2020.js");
  return {
    name: "fusion-strip-avatar-runtime-validator",
    enforce: "pre",
    apply: "build",
    resolveId(id) {
      if (isAjvSchema2020(id)) return virtualId;
      return null;
    },
    load(id) {
      if (id === virtualId || isAjvSchema2020(id)) {
        return "export default function Ajv() { return { compile() { const validate = () => true; validate.errors = null; return validate; } }; }\n";
      }
      return null;
    },
  };
}

export default defineConfig({
  plugins: [
    localeCatalog(),
    shikiLangSubset(),
    tdesignStyleBoundary(),
    ...(!isVitest ? [stripAvatarRuntimeValidatorPlugin(), pruneUnusedOperationMapPlugin(), runtimeConfigDevFallback()] : []),
    react(),
    ...(!isVitest ? [tailwindcss(), bootstrapModulePreload(), precompressAssets()] : []),
  ],
  build: {
    rolldownOptions: {
      output: {
        codeSplitting: {
          minSize: 16_000,
          groups: [
            {
              name: "locale-index",
              priority: 50,
              test: /virtual:console-i18n/,
            },
            {
              name: "vendor-react",
              priority: 40,
              test: /[\\/]node_modules[\\/](?:react|react-dom|scheduler|react-router|react-router-dom|@remix-run[\\/]router|@tanstack[\\/]react-query|@tanstack[\\/]query-core|clsx|tailwind-merge|class-variance-authority)[\\/]/,
            },
            {
              name: "vendor-icons",
              priority: 35,
              test: /[\\/]node_modules[\\/]lucide-react[\\/]/,
            },
            {
              name: "vendor-radix-slot",
              priority: 34,
              test: /[\\/]node_modules[\\/]@radix-ui[\\/]react-slot[\\/]/,
            },
            {
              name: "vendor-radix-tabs",
              priority: 33,
              test: /[\\/]node_modules[\\/]@radix-ui[\\/]react-(?:tabs|roving-focus|direction|primitive|compose-refs|id|presence|use-[^\\/]+)[\\/]/,
            },
            {
              name: "vendor-radix-dialog",
              priority: 32,
              test: /[\\/]node_modules[\\/]@radix-ui[\\/]react-(?:dialog|dismissable-layer|focus-guards|focus-scope|portal)[\\/]/,
            },
            {
              name: "vendor-radix",
              priority: 30,
              test: /[\\/]node_modules[\\/]@radix-ui[\\/]/,
            },
            {
              name: "console-ui-login",
              priority: 22,
              test: /[\\/]src[\\/]components[\\/]ui[\\/](?:button|input|textarea|alert|badge|tdesign-provider)\.tsx$/,
            },
            {
              name: "console-ui-workspace",
              priority: 19,
              test: /[\\/]src[\\/]components[\\/]ui[\\/](?:dialog|disclosure|dropdown-menu|empty-state|field|overlay-focus|popover|scroll-area|select|combobox|multi-select|separator|sheet|status-badge|switch|tooltip|drawer|alert-dialog|radio-group|file-upload|progress|skeleton|save-button|tabs|sonner)\.tsx$/,
            },
            {
              name: "console-core",
              priority: 18,
              test: /[\\/]src[\\/]lib[\\/](?:auth-api|browser-storage|console-preferences|console-version|execution-environment|http-error|i18n|i18n-errors|query-feedback|request-id|route-loading|utils|work-mode|chat-location|resource-scope)\.ts$/,
            },
            {
              name: "console-page-chrome",
              priority: 17,
              test: /[\\/]src[\\/](?:components[\\/](?:product[\\/]page|ui[\\/]sidebar-item|settings-scope-navigation|console-state-provider)|pages[\\/]resource-scope-boundary)\.tsx$/,
            },
            {
              name: "console-shell-shared",
              priority: 21,
              test: /[\\/]src[\\/](?:components[\\/](?:use-i18n\.ts|console-error-boundary\.tsx|console-preferences\.tsx|settings-draft-navigation\.tsx|brand-logo\.tsx|user-guide[\\/]user-guide-provider\.tsx)|lib[\\/]session-expiration\.tsx)$/,
            },
          ],
        },
      },
    },
  },
  test: {
    pool: "threads",
    exclude: [
      ...configDefaults.exclude,
      "scripts/check-i18n.test.mjs",
      "scripts/check-ui-lint.test.mjs",
    ],
    setupFiles: ["./src/test/setup.ts"],
    coverage: {
      provider: "v8",
      reporter: ["text-summary", "lcovonly"],
      reportsDirectory: "./coverage",
      include: ["src/**/*.{ts,tsx}"],
      exclude: [
        "src/**/*.test.{ts,tsx}",
        "src/**/*.d.ts",
        "src/test/**",
        "src/api/generated/**",
        "src/api/operation-map.ts",
      ],
    },
  },
  server: {
    proxy: {
      "/rpc": {
        target: "http://127.0.0.1:8080",
        ws: true,
      },
    },
  },
});
